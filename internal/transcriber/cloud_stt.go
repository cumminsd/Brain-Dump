package transcriber

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/darin/braindump/internal/ports"
)

const (
	maxSTTErrorBodyBytes    = 256
	maxSTTResponseBodyBytes = 8 << 20 // 8 MiB
	maxSTTRetries           = 2
)

type providerSpec struct {
	defaultModel     string
	defaultBaseURL   string
	defaultSecretKey string
}

var cloudProviderSpecs = map[string]providerSpec{
	ProviderOpenAI: {
		defaultModel:     "whisper-1",
		defaultBaseURL:   "https://api.openai.com",
		defaultSecretKey: "stt.openai.api_key",
	},
	ProviderDeepgram: {
		defaultModel:     "nova-2",
		defaultBaseURL:   "https://api.deepgram.com",
		defaultSecretKey: "stt.deepgram.api_key",
	},
	ProviderGemini: {
		defaultModel:     "gemini-3.5-flash-lite",
		defaultBaseURL:   "https://generativelanguage.googleapis.com",
		defaultSecretKey: "stt.gemini.api_key",
	},
}

// DefaultCloudSTTModel returns the built-in default model ID for a cloud STT provider.
func DefaultCloudSTTModel(provider string) string {
	spec, ok := cloudProviderSpecs[strings.ToLower(strings.TrimSpace(provider))]
	if !ok {
		return ""
	}
	return spec.defaultModel
}

// CloudSTTConfig configures a cloud speech-to-text adapter.
type CloudSTTConfig struct {
	Provider  string
	Model     string
	SecretKey string
	BaseURL   string
	Language  string
}

// CloudSTTAdapter transcribes audio using OpenAI Whisper, Deepgram, or Gemini STT APIs.
type CloudSTTAdapter struct {
	provider  string
	model     string
	secretKey string
	baseURL   string
	language  string
	secrets   ports.SecretStore
	client    HTTPDoer
}

// NewCloudSTTAdapter validates provider and dependencies (fail-fast) and returns a CloudSTTAdapter.
func NewCloudSTTAdapter(cfg CloudSTTConfig, secrets ports.SecretStore, client HTTPDoer) (*CloudSTTAdapter, error) {
	if secrets == nil {
		return nil, ErrNilSecretStore
	}
	if client == nil {
		return nil, ErrNilHTTPDoer
	}

	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	spec, ok := cloudProviderSpecs[provider]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedProvider, cfg.Provider)
	}

	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = spec.defaultModel
	}
	secretKey := strings.TrimSpace(cfg.SecretKey)
	if secretKey == "" {
		secretKey = spec.defaultSecretKey
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = spec.defaultBaseURL
	} else {
		canonical, err := ports.ValidatePublicExternalURL(baseURL)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid baseURL %q: %w", ErrInvalidConfig, cfg.BaseURL, err)
		}
		if !strings.HasPrefix(strings.ToLower(canonical), "https://") {
			return nil, fmt.Errorf("%w: cloud STT baseURL must use https", ErrInvalidConfig)
		}
		baseURL = strings.TrimRight(canonical, "/")
	}

	return &CloudSTTAdapter{
		provider:  provider,
		model:     model,
		secretKey: secretKey,
		baseURL:   baseURL,
		language:  strings.TrimSpace(cfg.Language),
		secrets:   secrets,
		client:    client,
	}, nil
}

// Transcribe fetches the provider API key from SecretStore and sends the audio to the configured cloud STT API.
func (a *CloudSTTAdapter) Transcribe(ctx context.Context, filename string, audioBytes []byte) (TranscriptResult, error) {
	if len(audioBytes) == 0 {
		return TranscriptResult{}, ErrEmptyAudio
	}
	if err := ctx.Err(); err != nil {
		return TranscriptResult{}, err
	}

	apiKey, err := a.secrets.GetSecret(ctx, a.secretKey)
	if err != nil {
		return TranscriptResult{}, err
	}
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return TranscriptResult{}, ports.ErrSecretNotFound
	}

	if strings.TrimSpace(filename) == "" {
		filename = "audio.wav"
	}

	var resp *http.Response
	for attempt := 0; attempt <= maxSTTRetries; attempt++ {
		req, err := a.buildRequest(ctx, apiKey, filename, audioBytes)
		if err != nil {
			return TranscriptResult{}, fmt.Errorf("%w: build request: %v", ErrTranscriptionFailed, err)
		}

		resp, err = a.client.Do(req)
		if err != nil {
			return TranscriptResult{}, fmt.Errorf("%w: http request: %v", ErrTranscriptionFailed, err)
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			break
		}
		if attempt < maxSTTRetries && isTransientSTTStatus(resp.StatusCode) {
			_ = resp.Body.Close()
			slog.Warn("transcriber: transient cloud STT error, retrying",
				"provider", a.provider,
				"model", a.model,
				"status", resp.StatusCode,
				"attempt", attempt+1,
			)
			select {
			case <-ctx.Done():
				return TranscriptResult{}, ctx.Err()
			case <-time.After(time.Duration(attempt+1) * 100 * time.Millisecond):
			}
			continue
		}
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxSTTErrorBodyBytes))
		_ = resp.Body.Close()
		return TranscriptResult{}, fmt.Errorf("%w: %s returned status %d: %s", ErrTranscriptionFailed, a.provider, resp.StatusCode, strings.TrimSpace(string(errBody)))
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSTTResponseBodyBytes))
	if err != nil {
		return TranscriptResult{}, fmt.Errorf("%w: read response: %v", ErrTranscriptionFailed, err)
	}

	res, err := a.parseResponse(body)
	if err != nil {
		return TranscriptResult{}, fmt.Errorf("%w: parse %s response: %v", ErrTranscriptionFailed, a.provider, err)
	}
	res.Provider = a.provider
	res.Model = a.model
	return res, nil
}

func isTransientSTTStatus(code int) bool {
	return code == http.StatusTooManyRequests ||
		code == http.StatusBadGateway ||
		code == http.StatusServiceUnavailable ||
		code == http.StatusGatewayTimeout
}

func (a *CloudSTTAdapter) buildRequest(ctx context.Context, apiKey, filename string, audioBytes []byte) (*http.Request, error) {
	switch a.provider {
	case ProviderOpenAI:
		return a.buildOpenAIRequest(ctx, apiKey, filename, audioBytes)
	case ProviderDeepgram:
		return a.buildDeepgramRequest(ctx, apiKey, filename, audioBytes)
	case ProviderGemini:
		return a.buildGeminiRequest(ctx, apiKey, filename, audioBytes)
	default:
		return nil, ErrUnsupportedProvider
	}
}

func (a *CloudSTTAdapter) buildOpenAIRequest(ctx context.Context, apiKey, filename string, audioBytes []byte) (*http.Request, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)

	fw, err := mw.CreateFormFile("file", filepath.Base(filename))
	if err != nil {
		return nil, err
	}
	if _, err := fw.Write(audioBytes); err != nil {
		return nil, err
	}
	if err := mw.WriteField("model", a.model); err != nil {
		return nil, err
	}
	if err := mw.WriteField("response_format", "verbose_json"); err != nil {
		return nil, err
	}
	if a.language != "" {
		if err := mw.WriteField("language", a.language); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/v1/audio/transcriptions", &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req, nil
}

func (a *CloudSTTAdapter) buildDeepgramRequest(ctx context.Context, apiKey, filename string, audioBytes []byte) (*http.Request, error) {
	q := url.Values{}
	q.Set("model", a.model)
	q.Set("smart_format", "true")
	q.Set("utterances", "true")
	q.Set("diarize", "true")
	if a.language != "" {
		q.Set("language", a.language)
	}

	endpoint := a.baseURL + "/v1/listen?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(audioBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Token "+apiKey)
	req.Header.Set("Content-Type", audioMIMEType(filename))
	return req, nil
}

func (a *CloudSTTAdapter) buildGeminiRequest(ctx context.Context, apiKey, filename string, audioBytes []byte) (*http.Request, error) {
	payload := map[string]any{
		"contents": []map[string]any{
			{
				"parts": []map[string]any{
					{"text": "Transcribe the following audio accurately with speaker diarization. Return JSON {\"segments\":[{\"speaker\":\"Speaker 1\",\"startSec\":0,\"endSec\":5,\"text\":\"...\"}]} or plain text."},
					{
						"inlineData": map[string]string{
							"mimeType": audioMIMEType(filename),
							"data":     base64.StdEncoding.EncodeToString(audioBytes),
						},
					},
				},
			},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent", a.baseURL, url.PathEscape(a.model))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-goog-api-key", apiKey)
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}

func (a *CloudSTTAdapter) parseResponse(body []byte) (TranscriptResult, error) {
	switch a.provider {
	case ProviderOpenAI:
		var resp struct {
			Text     string `json:"text"`
			Segments []struct {
				Start float64 `json:"start"`
				End   float64 `json:"end"`
				Text  string  `json:"text"`
			} `json:"segments"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return TranscriptResult{}, err
		}
		segs := make([]Segment, 0, len(resp.Segments))
		for _, s := range resp.Segments {
			text := strings.TrimSpace(s.Text)
			if text == "" {
				continue
			}
			segs = append(segs, Segment{StartSec: s.Start, EndSec: s.End, Text: text})
		}
		return TranscriptResult{
			Text:     strings.TrimSpace(resp.Text),
			Segments: segs,
		}, nil

	case ProviderDeepgram:
		var resp struct {
			Results struct {
				Channels []struct {
					Alternatives []struct {
						Transcript string `json:"transcript"`
					} `json:"alternatives"`
				} `json:"channels"`
				Utterances []struct {
					Start      float64 `json:"start"`
					End        float64 `json:"end"`
					Transcript string  `json:"transcript"`
					Speaker    *int    `json:"speaker"`
				} `json:"utterances"`
			} `json:"results"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return TranscriptResult{}, err
		}
		var text string
		if len(resp.Results.Channels) > 0 && len(resp.Results.Channels[0].Alternatives) > 0 {
			text = strings.TrimSpace(resp.Results.Channels[0].Alternatives[0].Transcript)
		}
		segs := make([]Segment, 0, len(resp.Results.Utterances))
		var parts []string
		for _, u := range resp.Results.Utterances {
			t := strings.TrimSpace(u.Transcript)
			if t == "" {
				continue
			}
			var spk string
			if u.Speaker != nil && *u.Speaker >= 0 {
				spk = fmt.Sprintf("Speaker %d", *u.Speaker+1)
			}
			segs = append(segs, Segment{StartSec: u.Start, EndSec: u.End, Text: t, Speaker: spk})
			parts = append(parts, t)
		}
		if text == "" {
			text = strings.Join(parts, " ")
		}
		return TranscriptResult{
			Text:     text,
			Segments: segs,
		}, nil

	case ProviderGemini:
		var resp struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return TranscriptResult{}, err
		}
		var parts []string
		if len(resp.Candidates) > 0 {
			for _, p := range resp.Candidates[0].Content.Parts {
				if t := strings.TrimSpace(p.Text); t != "" {
					parts = append(parts, t)
				}
			}
		}
		rawText := strings.Join(parts, "\n")
		trimmedJSON := strings.TrimSpace(rawText)
		trimmedJSON = strings.TrimPrefix(trimmedJSON, "```json")
		trimmedJSON = strings.TrimPrefix(trimmedJSON, "```")
		trimmedJSON = strings.TrimSuffix(trimmedJSON, "```")
		trimmedJSON = strings.TrimSpace(trimmedJSON)
		if strings.HasPrefix(trimmedJSON, "{") {
			var diarized struct {
				Segments []Segment `json:"segments"`
			}
			if err := json.Unmarshal([]byte(trimmedJSON), &diarized); err == nil && len(diarized.Segments) > 0 {
				var textParts []string
				for _, seg := range diarized.Segments {
					if t := strings.TrimSpace(seg.Text); t != "" {
						textParts = append(textParts, t)
					}
				}
				return TranscriptResult{
					Text:     strings.Join(textParts, " "),
					Segments: diarized.Segments,
				}, nil
			}
		}
		return TranscriptResult{
			Text: rawText,
		}, nil

	default:
		return TranscriptResult{}, ErrUnsupportedProvider
	}
}

func audioMIMEType(filename string) string {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".wav":
		return "audio/wav"
	case ".mp3":
		return "audio/mpeg"
	case ".m4a":
		return "audio/mp4"
	case ".ogg":
		return "audio/ogg"
	case ".flac":
		return "audio/flac"
	case ".webm":
		return "audio/webm"
	default:
		return "application/octet-stream"
	}
}
