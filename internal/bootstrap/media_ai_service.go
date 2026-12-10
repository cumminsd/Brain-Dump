package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/darin/braindump/internal/ai"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/recorder"
	"github.com/darin/braindump/internal/transcriber"
	"github.com/darin/braindump/internal/weblinks"
)

const (
	aiSettingsFile          = ".braindump/ai-settings.json"
	defaultMediaHTTPTimeout = 120 * time.Second
)

var allowedMindWhisperBins = map[string]bool{
	"":            true,
	"whisper-cli": true,
	"whisper-cpp": true,
	"main":        true,
}

// TranscriberFactory constructs a Transcriber for the active Mind.
type TranscriberFactory func(ctx context.Context, secrets ports.SecretStore) (transcriber.Transcriber, error)

// AIProviderFactory constructs an AIProvider from non-secret settings and SecretStore.
type AIProviderFactory func(ctx context.Context, cfg AISettingsDTO, secrets ports.SecretStore) (ai.AIProvider, error)

// AISettingsDTO stores non-secret AI/STT configuration for a Mind.
type AISettingsDTO struct {
	Provider       string `json:"provider"`
	Endpoint       string `json:"endpoint"`
	Model          string `json:"model"`
	STTProvider    string `json:"sttProvider"`
	WhisperBin     string `json:"whisperBin"`
	WhisperModel   string `json:"whisperModel"`
	HasSavedAPIKey bool   `json:"hasSavedApiKey"`
}

func aiAPIKeySecretKey(mindID, provider string) string {
	return "braindump/mind/" + mindID + "/ai/" + strings.ToLower(strings.TrimSpace(provider)) + "/api_key"
}

// SetCaptureDriver overrides the audio capture driver (for DI tests).
//
//wails:ignore
func (s *WorkspaceService) SetCaptureDriver(d recorder.AudioCaptureDriver) {
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()
	s.captureDriver = d
}

// SetTranscriberFactory overrides the transcriber factory (for DI tests).
//
//wails:ignore
func (s *WorkspaceService) SetTranscriberFactory(f TranscriberFactory) {
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()
	s.transcriberFactory = f
}

// SetAIProviderFactory overrides the AI provider factory (for DI tests).
//
//wails:ignore
func (s *WorkspaceService) SetAIProviderFactory(f AIProviderFactory) {
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()
	s.aiProviderFactory = f
}

// Close stops any active recording, closes plugin and index runtimes, and then runs
// best-effort bounded remote sync on shutdown so slow network sync never starves local teardown.
func (s *WorkspaceService) Close(ctx context.Context) error {
	var errs []error
	localStart := s.clock.Now()
	s.stopAssetPruner()
	s.search.stopAllBackgroundEmbeddingSyncs()

	s.mediaMu.Lock()
	recSvc := s.activeRecorder
	s.mediaMu.Unlock()
	if recSvc != nil && recSvc.Status().Active {
		res, err := recSvc.StopRecording(ctx)
		if err != nil {
			s.logger.Warn("failed stopping active recording on shutdown", "error", err)
			errs = append(errs, err)
		} else {
			s.logger.Info("stopped active recording on shutdown", "audioPath", res.AssetPath, "sizeBytes", res.SizeBytes)
		}
	}

	errs = append(errs, s.plugins.closeAll(ctx)...)

	if err := s.search.closeAll(); err != nil {
		errs = append(errs, err)
	}
	if err := s.closeAllHistoryServices(); err != nil {
		errs = append(errs, err)
	}

	s.logger.Info("workspace local teardown completed", "durationMs", s.clock.Now().Sub(localStart).Milliseconds())

	syncStart := s.clock.Now()
	bgDone := make(chan struct{})
	go func() {
		s.bgSyncWg.Wait()
		close(bgDone)
	}()
	select {
	case <-bgDone:
		if ctx.Err() == nil {
			s.syncActiveMindWithTimeout(ctx, shutdownSyncTimeout)
		}
	case <-ctx.Done():
		s.logger.Warn("timed out waiting for background sync during shutdown", "error", ctx.Err())
	}
	s.clearMindSyncLocks()
	s.logger.Info("workspace shutdown sync phase completed", "durationMs", s.clock.Now().Sub(syncStart).Milliseconds())

	return errors.Join(errs...)
}

// ActiveRecordingPaths implements assets.ActiveRecordingProvider so the orphan pruner
// never deletes an in-progress audio recording.
func (s *WorkspaceService) ActiveRecordingPaths(ctx context.Context) ([]string, error) {
	s.mediaMu.Lock()
	recSvc := s.activeRecorder
	s.mediaMu.Unlock()
	if recSvc == nil {
		return nil, nil
	}
	return recSvc.ActiveRecordingPaths(ctx)
}

// StartRecording starts dual-channel Mic+Speaker capture into assets/audio/.
func (s *WorkspaceService) StartRecording(ctx context.Context, eventRelPath string) (recorder.RecordingStatus, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return recorder.RecordingStatus{}, err
	}

	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()

	if s.activeRecorder != nil && s.activeRecorderMind != active.Manifest.MindID {
		if st := s.activeRecorder.Status(); st.Active {
			return recorder.RecordingStatus{}, recorder.ErrRecordingActive
		}
		s.activeRecorder = nil
	}
	if s.activeRecorder == nil {
		drv := s.captureDriver
		if drv == nil {
			drv = recorder.NewOSCaptureDriver()
		}
		svc, newErr := recorder.NewService(recorder.Deps{
			MindFS:        active.FS,
			CaptureDriver: drv,
			Clock:         s.clock,
			EventBus:      s.bus,
		})
		if newErr != nil {
			return recorder.RecordingStatus{}, newErr
		}
		s.activeRecorder = svc
		s.activeRecorderMind = active.Manifest.MindID
	}

	st, err := s.activeRecorder.StartRecording(ctx, eventRelPath)
	if err != nil {
		s.logger.Error("start recording failed", "mindId", active.Manifest.MindID, "err", err)
		return recorder.RecordingStatus{}, err
	}
	s.logger.Info("recording started", "mindId", active.Manifest.MindID, "assetPath", st.AssetPath, "eventPath", st.EventPath)
	return st, nil
}

// StopRecording stops the active recording and writes the WAV file into assets/audio/.
func (s *WorkspaceService) StopRecording(ctx context.Context) (recorder.RecordingResult, error) {
	s.mediaMu.Lock()
	recSvc := s.activeRecorder
	s.mediaMu.Unlock()
	if recSvc == nil {
		return recorder.RecordingResult{}, recorder.ErrNotRecording
	}
	res, err := recSvc.StopRecording(ctx)
	if err != nil {
		s.logger.Error("stop recording failed", "err", err)
		return recorder.RecordingResult{}, err
	}
	s.logger.Info("recording stopped",
		"audioPath", res.AssetPath,
		"durationSec", res.Duration.Seconds(),
		"sizeBytes", res.SizeBytes,
		"sampleCount", res.SampleCount,
	)
	return res, nil
}

// GetRecordingStatus returns the current audio recorder status.
func (s *WorkspaceService) GetRecordingStatus(_ context.Context) recorder.RecordingStatus {
	s.mediaMu.Lock()
	recSvc := s.activeRecorder
	s.mediaMu.Unlock()
	if recSvc == nil {
		return recorder.RecordingStatus{}
	}
	return recSvc.Status()
}

// TranscribeRecording transcribes audioRelPath and appends ## Transcript into eventRelPath.
func (s *WorkspaceService) TranscribeRecording(ctx context.Context, audioRelPath, eventRelPath string) (transcriber.TranscriptResult, error) {
	started := s.clock.Now()
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return transcriber.TranscriptResult{}, err
	}

	svc, err := s.transcriberServiceForMind(ctx, active)
	if err != nil {
		s.logger.Error("transcription setup failed", "mindId", active.Manifest.MindID, "audioPath", audioRelPath, "err", err)
		return transcriber.TranscriptResult{}, err
	}

	res, err := svc.TranscribeAndAppend(ctx, audioRelPath, eventRelPath)
	if err != nil {
		s.logger.Error("transcription failed",
			"mindId", active.Manifest.MindID,
			"audioPath", audioRelPath,
			"eventPath", eventRelPath,
			"durationMs", s.clock.Now().Sub(started).Milliseconds(),
			"err", err,
		)
		return transcriber.TranscriptResult{}, err
	}
	s.logger.Info("transcription completed",
		"mindId", active.Manifest.MindID,
		"audioPath", audioRelPath,
		"eventPath", eventRelPath,
		"provider", res.Provider,
		"model", res.Model,
		"segments", len(res.Segments),
		"durationMs", s.clock.Now().Sub(started).Milliseconds(),
	)
	return res, nil
}

func (s *WorkspaceService) transcriberServiceForMind(ctx context.Context, active *mind.Mind) (*transcriber.Service, error) {
	s.mediaMu.Lock()
	factory := s.transcriberFactory
	cached := s.transcriberServices[active.Manifest.MindID]
	s.mediaMu.Unlock()

	if factory != nil {
		tr, err := factory(ctx, s.secrets)
		if err != nil {
			return nil, err
		}
		return transcriber.NewService(active.FS, tr, s.clock, s.bus)
	}
	if cached != nil {
		return cached, nil
	}

	cfg, err := s.loadAISettingsForMind(ctx, active.FS, active.Manifest.MindID, false, true)
	if err != nil {
		return nil, err
	}
	tr, err := s.defaultTranscriber(ctx, active.Manifest.MindID, cfg)
	if err != nil {
		return nil, err
	}
	svc, err := transcriber.NewService(active.FS, tr, s.clock, s.bus)
	if err != nil {
		return nil, err
	}

	s.mediaMu.Lock()
	if s.transcriberServices == nil {
		s.transcriberServices = make(map[string]*transcriber.Service)
	}
	s.transcriberServices[active.Manifest.MindID] = svc
	s.mediaMu.Unlock()
	return svc, nil
}

func (s *WorkspaceService) defaultTranscriber(_ context.Context, mindID string, cfg AISettingsDTO) (transcriber.Transcriber, error) {
	stt := strings.ToLower(strings.TrimSpace(cfg.STTProvider))
	switch stt {
	case "", transcriber.ProviderLocalWhisper, "whisper.cpp", "local":
		bin, err := validateMindWhisperBin(cfg.WhisperBin)
		if err != nil {
			return nil, err
		}
		runner := s.commandRunner
		if runner == nil {
			runner = transcriber.ExecCommandRunner{}
		}
		return transcriber.NewLocalWhisperAdapter(transcriber.LocalWhisperConfig{
			BinaryPath: bin,
			ModelPath:  cfg.WhisperModel,
		}, runner)
	default:
		return transcriber.NewCloudSTTAdapter(transcriber.CloudSTTConfig{
			Provider:  stt,
			SecretKey: aiAPIKeySecretKey(mindID, stt),
		}, s.secrets, s.httpClient)
	}
}

func validateMindWhisperBin(raw string) (string, error) {
	bin := strings.TrimSpace(raw)
	if bin == "" {
		return "", fmt.Errorf("%w: whisperBin is required", transcriber.ErrInvalidConfig)
	}
	// Mind-scoped ai-settings.json must only reference bare allowlisted binary names,
	// never arbitrary paths (e.g. /bin/sh or scripts inside a shared Mind).
	if strings.ContainsAny(bin, `/\`) {
		return "", fmt.Errorf("%w: mind ai-settings whisperBin %q must be a bare binary name", transcriber.ErrInvalidConfig, bin)
	}
	base := strings.ToLower(filepath.Base(bin))
	if !allowedMindWhisperBins[base] {
		return "", fmt.Errorf("%w: unsupported whisper binary %q", transcriber.ErrInvalidConfig, bin)
	}
	return bin, nil
}

// GetAISettings returns non-secret AI/STT settings for the active Mind.
func (s *WorkspaceService) GetAISettings(ctx context.Context) (AISettingsDTO, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return AISettingsDTO{}, err
	}
	return s.loadAISettingsForMind(ctx, active.FS, active.Manifest.MindID, true, true)
}

// SaveAISettings saves non-secret AI/STT config and stores any provided API key in SecretStore.
func (s *WorkspaceService) SaveAISettings(ctx context.Context, cfg AISettingsDTO, apiKey string) error {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return err
	}
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if provider == "" {
		provider = ai.ProviderOllama
	}
	switch provider {
	case ai.ProviderOllama, ai.ProviderOpenAI, ai.ProviderAnthropic, ai.ProviderGemini:
	default:
		return fmt.Errorf("%w: %q", ai.ErrUnsupportedProvider, cfg.Provider)
	}
	cfg.Provider = provider

	if endpoint, urlErr := validateAIEndpoint(provider, cfg.Endpoint); urlErr != nil {
		return urlErr
	} else {
		cfg.Endpoint = endpoint
	}

	if strings.TrimSpace(cfg.WhisperBin) != "" {
		if _, binErr := validateMindWhisperBin(cfg.WhisperBin); binErr != nil {
			return binErr
		}
	}

	if strings.TrimSpace(apiKey) != "" {
		if err := s.secrets.SetSecret(ctx, aiAPIKeySecretKey(active.Manifest.MindID, provider), strings.TrimSpace(apiKey)); err != nil {
			s.logger.Error("save AI API key failed", "mindId", active.Manifest.MindID, "provider", provider, "err", err)
			return err
		}
	}
	cfg.HasSavedAPIKey = false
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if err := active.FS.WriteFileAtomic(ctx, aiSettingsFile, raw, ports.WriteScopeSystem); err != nil {
		s.logger.Error("save AI settings failed", "mindId", active.Manifest.MindID, "err", err)
		return err
	}

	// Invalidate cached transcriber service for this Mind so updated STT settings take effect.
	s.mediaMu.Lock()
	delete(s.transcriberServices, active.Manifest.MindID)
	s.mediaMu.Unlock()

	s.logger.Info("saved mind AI settings",
		"mindId", active.Manifest.MindID,
		"provider", cfg.Provider,
		"endpoint", cfg.Endpoint,
		"model", cfg.Model,
		"sttProvider", cfg.STTProvider,
		"apiKeyUpdated", strings.TrimSpace(apiKey) != "",
	)
	return nil
}

func (s *WorkspaceService) loadAISettingsForMind(
	ctx context.Context,
	fs ports.MindFS,
	mindID string,
	probeAPIKey bool,
	allowDefaults bool,
) (AISettingsDTO, error) {
	raw, err := fs.ReadFile(ctx, aiSettingsFile)
	if err != nil {
		if errors.Is(err, ports.ErrFileNotFound) {
			if !allowDefaults {
				return AISettingsDTO{}, fmt.Errorf("%w: AI settings not configured for Mind %s", ports.ErrFileNotFound, mindID)
			}
			return AISettingsDTO{
				Provider: ai.ProviderOllama,
				Endpoint: "http://127.0.0.1:11434/v1",
				Model:    "llama3.2",
			}, nil
		}
		return AISettingsDTO{}, err
	}
	var cfg AISettingsDTO
	if uErr := json.Unmarshal(raw, &cfg); uErr != nil {
		return AISettingsDTO{}, fmt.Errorf("decode %s: %w", aiSettingsFile, uErr)
	}
	if probeAPIKey && cfg.Provider != "" {
		_, secErr := s.secrets.GetSecret(ctx, aiAPIKeySecretKey(mindID, cfg.Provider))
		if secErr == nil {
			cfg.HasSavedAPIKey = true
		} else if !errors.Is(secErr, ports.ErrSecretNotFound) {
			s.logger.Warn("failed checking saved AI API key", "mindId", mindID, "provider", cfg.Provider, "err", secErr)
			return AISettingsDTO{}, secErr
		}
	}
	return cfg, nil
}

type workspaceAISearcher struct {
	ws *WorkspaceService
}

func (w workspaceAISearcher) SearchFTS(ctx context.Context, query string, limit int) ([]ai.SearchHit, error) {
	hits, err := w.ws.SearchNotes(ctx, query)
	if err != nil {
		return nil, err
	}
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]ai.SearchHit, 0, len(hits))
	for _, h := range hits {
		out = append(out, ai.SearchHit{
			Path:    h.Path,
			Title:   h.Title,
			Snippet: h.Snippet,
		})
	}
	return out, nil
}

type workspaceAIWebFetcher struct {
	fetcher weblinks.PageFetcher
}

func (w workspaceAIWebFetcher) Fetch(ctx context.Context, rawURL string) (string, error) {
	page, err := w.fetcher.Fetch(ctx, rawURL)
	if err != nil {
		return "", err
	}
	return string(page.HTML), nil
}

func validateAIEndpoint(provider, rawEndpoint string) (string, error) {
	endpoint := strings.TrimSpace(rawEndpoint)
	if endpoint == "" {
		return "", nil
	}
	var (
		canonical string
		urlErr    error
	)
	if strings.EqualFold(strings.TrimSpace(provider), ai.ProviderOllama) {
		canonical, urlErr = ports.CanonicalExternalURL(endpoint)
	} else {
		canonical, urlErr = ports.ValidatePublicExternalURL(endpoint)
	}
	if urlErr != nil {
		return "", urlErr
	}
	if !strings.EqualFold(strings.TrimSpace(provider), ai.ProviderOllama) && !strings.HasPrefix(strings.ToLower(canonical), "https://") {
		return "", fmt.Errorf("%w: cloud AI provider %q endpoint must use https", ai.ErrUnsupportedProvider, provider)
	}
	return strings.TrimRight(canonical, "/"), nil
}

func (s *WorkspaceService) buildAIService(ctx context.Context) (*ai.Service, string, AISettingsDTO, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return nil, "", AISettingsDTO{}, err
	}
	cfg, err := s.loadAISettingsForMind(ctx, active.FS, active.Manifest.MindID, false, false)
	if err != nil {
		return nil, active.Manifest.MindID, AISettingsDTO{}, err
	}
	if validatedEndpoint, vErr := validateAIEndpoint(cfg.Provider, cfg.Endpoint); vErr != nil {
		return nil, active.Manifest.MindID, cfg, vErr
	} else {
		cfg.Endpoint = validatedEndpoint
	}

	s.mediaMu.Lock()
	factory := s.aiProviderFactory
	httpClient := s.httpClient
	fetcher := s.webFetcher
	s.mediaMu.Unlock()

	var provider ai.AIProvider
	if factory != nil {
		provider, err = factory(ctx, cfg, s.secrets)
	} else {
		provider, err = ai.NewHTTPProvider(ctx, ai.ProviderConfig{
			Kind:      cfg.Provider,
			Endpoint:  cfg.Endpoint,
			Model:     cfg.Model,
			SecretKey: aiAPIKeySecretKey(active.Manifest.MindID, cfg.Provider),
		}, httpClient, s.secrets)
	}
	if err != nil {
		return nil, active.Manifest.MindID, cfg, err
	}

	var aiFetcher ai.WebFetcher
	if fetcher != nil {
		aiFetcher = workspaceAIWebFetcher{fetcher: fetcher}
	}

	svc, err := ai.NewService(ai.Deps{
		Provider:   provider,
		MindFS:     active.FS,
		Clock:      s.clock,
		Searcher:   workspaceAISearcher{ws: s},
		WebFetcher: aiFetcher,
	})
	return svc, active.Manifest.MindID, cfg, err
}

// AIRewrite returns a non-destructive rewrite + line diff preview.
func (s *WorkspaceService) AIRewrite(ctx context.Context, text, instruction string) (ai.RewriteResult, error) {
	started := s.clock.Now()
	svc, mindID, cfg, err := s.buildAIService(ctx)
	if err != nil {
		s.logger.Error("AI rewrite setup failed", "mindId", mindID, "provider", cfg.Provider, "err", err)
		return ai.RewriteResult{}, err
	}
	res, err := svc.Rewrite(ctx, ai.RewriteRequest{Text: text, Instruction: instruction})
	if err != nil {
		s.logger.Error("AI rewrite failed", "mindId", mindID, "provider", cfg.Provider, "durationMs", s.clock.Now().Sub(started).Milliseconds(), "err", err)
		return ai.RewriteResult{}, err
	}
	s.logger.Info("AI rewrite completed",
		"mindId", mindID,
		"provider", cfg.Provider,
		"model", res.Model,
		"inputTokens", res.InputTokens,
		"outputTokens", res.OutputTokens,
		"durationMs", s.clock.Now().Sub(started).Milliseconds(),
	)
	return res, nil
}

// AISummarize generates a bullet summary and optional suggested - [ ] todos.
func (s *WorkspaceService) AISummarize(ctx context.Context, text string, extractTodos bool) (ai.SummaryResult, error) {
	started := s.clock.Now()
	svc, mindID, cfg, err := s.buildAIService(ctx)
	if err != nil {
		s.logger.Error("AI summarize setup failed", "mindId", mindID, "provider", cfg.Provider, "err", err)
		return ai.SummaryResult{}, err
	}
	res, err := svc.Summarize(ctx, ai.SummarizeRequest{Text: text, ExtractTodos: extractTodos})
	if err != nil {
		s.logger.Error("AI summarize failed", "mindId", mindID, "provider", cfg.Provider, "durationMs", s.clock.Now().Sub(started).Milliseconds(), "err", err)
		return ai.SummaryResult{}, err
	}
	s.logger.Info("AI summarize completed",
		"mindId", mindID,
		"provider", cfg.Provider,
		"model", res.Model,
		"inputTokens", res.InputTokens,
		"outputTokens", res.OutputTokens,
		"todos", len(res.SuggestedTodos),
		"durationMs", s.clock.Now().Sub(started).Milliseconds(),
	)
	return res, nil
}

// AIResearch synthesizes cited research into targetNotePath.
func (s *WorkspaceService) AIResearch(ctx context.Context, prompt, targetNotePath string, webURLs []string) (ai.ResearchResult, error) {
	started := s.clock.Now()
	svc, mindID, cfg, err := s.buildAIService(ctx)
	if err != nil {
		s.logger.Error("AI research setup failed", "mindId", mindID, "provider", cfg.Provider, "err", err)
		return ai.ResearchResult{}, err
	}
	res, err := svc.Research(ctx, ai.ResearchRequest{
		Prompt:         prompt,
		TargetNotePath: targetNotePath,
		WebURLs:        webURLs,
	})
	if err != nil {
		s.logger.Error("AI research failed", "mindId", mindID, "provider", cfg.Provider, "targetNotePath", targetNotePath, "durationMs", s.clock.Now().Sub(started).Milliseconds(), "err", err)
		return ai.ResearchResult{}, err
	}
	s.logger.Info("AI research completed",
		"mindId", mindID,
		"provider", cfg.Provider,
		"model", res.Model,
		"targetNotePath", res.TargetNotePath,
		"localSources", len(res.LocalSources),
		"webSources", len(res.WebSources),
		"inputTokens", res.InputTokens,
		"outputTokens", res.OutputTokens,
		"durationMs", s.clock.Now().Sub(started).Milliseconds(),
	)
	return res, nil
}
