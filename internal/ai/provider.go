package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/darin/braindump/internal/ports"
)

const (
	defaultOpenAIEndpoint    = "https://api.openai.com/v1"
	defaultOllamaEndpoint    = "http://127.0.0.1:11434/v1"
	defaultAnthropicEndpoint = "https://api.anthropic.com"
	defaultGeminiEndpoint    = "https://generativelanguage.googleapis.com"

	anthropicAPIVersion     = "2023-06-01"
	defaultAnthropicMaxToks = 4096
	maxResponseBodyBytes    = 4 << 20
)

var defaultEndpoints = map[string]string{
	ProviderOpenAI:    defaultOpenAIEndpoint,
	ProviderOllama:    defaultOllamaEndpoint,
	ProviderAnthropic: defaultAnthropicEndpoint,
	ProviderGemini:    defaultGeminiEndpoint,
}

// HTTPProvider implements AIProvider over HTTP for OpenAI-compatible/Ollama, Anthropic, and Gemini APIs.
type HTTPProvider struct {
	kind     string
	endpoint string
	model    string
	apiKey   string
	client   HTTPDoer
}

// NewHTTPProvider validates configuration, resolves required credentials from SecretStore, and returns a ready HTTPProvider.
func NewHTTPProvider(ctx context.Context, cfg ProviderConfig, httpClient HTTPDoer, secrets ports.SecretStore) (*HTTPProvider, error) {
	if httpClient == nil {
		return nil, ErrNilHTTPClient
	}

	kind := strings.ToLower(strings.TrimSpace(cfg.Kind))
	defaultEndpoint, supported := defaultEndpoints[kind]
	if !supported {
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedProvider, cfg.Kind)
	}

	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		return nil, ErrMissingModel
	}

	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint == "" {
		endpoint = defaultEndpoint
	} else if kind == ProviderOllama {
		canonical, err := ports.CanonicalExternalURL(endpoint)
		if err != nil {
			return nil, err
		}
		endpoint = canonical
	} else {
		canonical, err := ports.ValidatePublicExternalURL(endpoint)
		if err != nil {
			return nil, err
		}
		if !strings.HasPrefix(strings.ToLower(canonical), "https://") {
			return nil, fmt.Errorf("%w: cloud AI provider %q endpoint must use https", ErrUnsupportedProvider, kind)
		}
		endpoint = canonical
	}
	endpoint = strings.TrimRight(endpoint, "/")

	apiKey, err := resolveAPIKey(ctx, kind, strings.TrimSpace(cfg.SecretKey), secrets)
	if err != nil {
		return nil, err
	}

	return &HTTPProvider{
		kind:     kind,
		endpoint: endpoint,
		model:    model,
		apiKey:   apiKey,
		client:   httpClient,
	}, nil
}

func resolveAPIKey(ctx context.Context, kind, secretKey string, secrets ports.SecretStore) (string, error) {
	if kind == ProviderOllama && secretKey == "" {
		return "", nil
	}
	if secretKey == "" {
		return "", ErrMissingSecretKey
	}
	if secrets == nil {
		return "", ErrNilSecretStore
	}
	val, err := secrets.GetSecret(ctx, secretKey)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(val) == "" {
		return "", ports.ErrSecretNotFound
	}
	return val, nil
}

// Complete executes a completion request against the configured LLM backend.
func (p *HTTPProvider) Complete(ctx context.Context, req CompletionRequest) (CompletionResponse, error) {
	if strings.TrimSpace(req.UserPrompt) == "" {
		return CompletionResponse{}, ErrEmptyInput
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = p.model
	}

	switch p.kind {
	case ProviderOpenAI, ProviderOllama:
		return p.completeOpenAICompat(ctx, model, req)
	case ProviderAnthropic:
		return p.completeAnthropic(ctx, model, req)
	case ProviderGemini:
		return p.completeGemini(ctx, model, req)
	default:
		return CompletionResponse{}, fmt.Errorf("%w: %q", ErrUnsupportedProvider, p.kind)
	}
}

func (p *HTTPProvider) completeOpenAICompat(ctx context.Context, model string, req CompletionRequest) (CompletionResponse, error) {
	type message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	msgs := make([]message, 0, 2)
	if strings.TrimSpace(req.SystemPrompt) != "" {
		msgs = append(msgs, message{Role: "system", Content: req.SystemPrompt})
	}
	msgs = append(msgs, message{Role: "user", Content: req.UserPrompt})

	payload := struct {
		Model       string    `json:"model"`
		Messages    []message `json:"messages"`
		Temperature float64   `json:"temperature,omitempty"`
		MaxTokens   int       `json:"max_tokens,omitempty"`
	}{
		Model:       model,
		Messages:    msgs,
		Temperature: req.Temperature,
		MaxTokens:   req.MaxTokens,
	}

	headers := map[string]string{}
	if p.apiKey != "" {
		headers["Authorization"] = "Bearer " + p.apiKey
	}

	raw, err := p.doJSON(ctx, p.endpoint+"/chat/completions", headers, payload)
	if err != nil {
		return CompletionResponse{}, err
	}

	var decoded struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return CompletionResponse{}, fmt.Errorf("ai: decode %s response: %w", p.kind, err)
	}
	if len(decoded.Choices) == 0 || strings.TrimSpace(decoded.Choices[0].Message.Content) == "" {
		return CompletionResponse{}, ErrEmptyResponse
	}

	respModel := decoded.Model
	if respModel == "" {
		respModel = model
	}
	return CompletionResponse{
		Text:         decoded.Choices[0].Message.Content,
		Model:        respModel,
		InputTokens:  decoded.Usage.PromptTokens,
		OutputTokens: decoded.Usage.CompletionTokens,
	}, nil
}

func (p *HTTPProvider) completeAnthropic(ctx context.Context, model string, req CompletionRequest) (CompletionResponse, error) {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = defaultAnthropicMaxToks
	}

	type message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	payload := struct {
		Model       string    `json:"model"`
		System      string    `json:"system,omitempty"`
		Messages    []message `json:"messages"`
		MaxTokens   int       `json:"max_tokens"`
		Temperature float64   `json:"temperature,omitempty"`
	}{
		Model:       model,
		System:      req.SystemPrompt,
		Messages:    []message{{Role: "user", Content: req.UserPrompt}},
		MaxTokens:   maxTokens,
		Temperature: req.Temperature,
	}

	headers := map[string]string{
		"x-api-key":         p.apiKey,
		"anthropic-version": anthropicAPIVersion,
	}

	raw, err := p.doJSON(ctx, p.endpoint+"/v1/messages", headers, payload)
	if err != nil {
		return CompletionResponse{}, err
	}

	var decoded struct {
		Model   string `json:"model"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return CompletionResponse{}, fmt.Errorf("ai: decode anthropic response: %w", err)
	}

	var parts []string
	for _, c := range decoded.Content {
		if c.Type == "text" && c.Text != "" {
			parts = append(parts, c.Text)
		}
	}
	text := strings.Join(parts, "")
	if strings.TrimSpace(text) == "" {
		return CompletionResponse{}, ErrEmptyResponse
	}

	respModel := decoded.Model
	if respModel == "" {
		respModel = model
	}
	return CompletionResponse{
		Text:         text,
		Model:        respModel,
		InputTokens:  decoded.Usage.InputTokens,
		OutputTokens: decoded.Usage.OutputTokens,
	}, nil
}

func (p *HTTPProvider) completeGemini(ctx context.Context, model string, req CompletionRequest) (CompletionResponse, error) {
	type part struct {
		Text string `json:"text"`
	}
	type content struct {
		Role  string `json:"role,omitempty"`
		Parts []part `json:"parts"`
	}
	type genConfig struct {
		Temperature     float64 `json:"temperature,omitempty"`
		MaxOutputTokens int     `json:"maxOutputTokens,omitempty"`
	}

	payload := struct {
		SystemInstruction *content   `json:"systemInstruction,omitempty"`
		Contents          []content  `json:"contents"`
		GenerationConfig  *genConfig `json:"generationConfig,omitempty"`
	}{
		Contents: []content{{Role: "user", Parts: []part{{Text: req.UserPrompt}}}},
	}
	if strings.TrimSpace(req.SystemPrompt) != "" {
		payload.SystemInstruction = &content{Parts: []part{{Text: req.SystemPrompt}}}
	}
	if req.Temperature > 0 || req.MaxTokens > 0 {
		payload.GenerationConfig = &genConfig{
			Temperature:     req.Temperature,
			MaxOutputTokens: req.MaxTokens,
		}
	}

	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent", p.endpoint, url.PathEscape(model))
	headers := map[string]string{
		"x-goog-api-key": p.apiKey,
	}

	raw, err := p.doJSON(ctx, endpoint, headers, payload)
	if err != nil {
		return CompletionResponse{}, err
	}

	var decoded struct {
		Candidates []struct {
			Content struct {
				Parts []part `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		UsageMetadata struct {
			PromptTokenCount     int `json:"promptTokenCount"`
			CandidatesTokenCount int `json:"candidatesTokenCount"`
		} `json:"usageMetadata"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return CompletionResponse{}, fmt.Errorf("ai: decode gemini response: %w", err)
	}
	if len(decoded.Candidates) == 0 {
		return CompletionResponse{}, ErrEmptyResponse
	}

	var parts []string
	for _, p := range decoded.Candidates[0].Content.Parts {
		if p.Text != "" {
			parts = append(parts, p.Text)
		}
	}
	text := strings.Join(parts, "")
	if strings.TrimSpace(text) == "" {
		return CompletionResponse{}, ErrEmptyResponse
	}

	return CompletionResponse{
		Text:         text,
		Model:        model,
		InputTokens:  decoded.UsageMetadata.PromptTokenCount,
		OutputTokens: decoded.UsageMetadata.CandidatesTokenCount,
	}, nil
}

func (p *HTTPProvider) doJSON(ctx context.Context, targetURL string, headers map[string]string, payload any) ([]byte, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("ai: marshal request: %w", err)
	}

	const maxHTTPRetries = 2
	for attempt := 0; attempt <= maxHTTPRetries; attempt++ {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, fmt.Errorf("ai: build request: %w", err)
		}
		httpReq.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			httpReq.Header.Set(k, v)
		}

		resp, err := p.client.Do(httpReq)
		if err != nil {
			return nil, fmt.Errorf("ai: HTTP request failed: %w", err)
		}

		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("ai: read response body: %w", readErr)
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return raw, nil
		}
		if attempt < maxHTTPRetries && (resp.StatusCode == http.StatusTooManyRequests ||
			resp.StatusCode == http.StatusBadGateway ||
			resp.StatusCode == http.StatusServiceUnavailable ||
			resp.StatusCode == http.StatusGatewayTimeout) {
			slog.Warn("ai: transient provider HTTP error, retrying",
				"provider", p.kind,
				"model", p.model,
				"status", resp.StatusCode,
				"attempt", attempt+1,
			)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt+1) * 100 * time.Millisecond):
			}
			continue
		}

		msg := strings.TrimSpace(string(raw))
		if len(msg) > 256 {
			msg = msg[:256] + "..."
		}
		return nil, fmt.Errorf("%w: status %d: %s", ErrProviderHTTP, resp.StatusCode, msg)
	}
	return nil, ErrProviderHTTP
}
