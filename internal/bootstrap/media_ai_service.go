package bootstrap

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/darin/braindump/internal/ai"
	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/fsutil"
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

// AISettingsDTO stores non-secret AI/STT/audio configuration for a Mind.
type AISettingsDTO struct {
	AIProfileID             string `json:"aiProfileId,omitempty"`
	Provider                string `json:"provider"`
	Endpoint                string `json:"endpoint"`
	Model                   string `json:"model"`
	STTProvider             string `json:"sttProvider"`
	STTModel                string `json:"sttModel,omitempty"`
	WhisperBin              string `json:"whisperBin"`
	WhisperModel            string `json:"whisperModel"`
	HasSavedAPIKey          bool   `json:"hasSavedApiKey"`
	EchoCancellation        *bool  `json:"echoCancellation,omitempty"`
	ResidualEchoSuppression *bool  `json:"residualEchoSuppression,omitempty"`
	SilenceTimeoutMinutes   *int   `json:"silenceTimeoutMinutes,omitempty"`
	MaxDurationMinutes      *int   `json:"maxDurationMinutes,omitempty"`
}

func aiAPIKeySecretKey(mindID, provider string) string {
	return "braindump/mind/" + mindID + "/ai/" + strings.ToLower(strings.TrimSpace(provider)) + "/api_key"
}

func aiProfileAPIKeySecretKey(profileID string) string {
	return "braindump/ai/profile/" + strings.TrimSpace(profileID) + "/api_key"
}

func newAIProfileID() string {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return "ai-" + hex.EncodeToString(buf[:])
	}
	return fmt.Sprintf("ai-%d", time.Now().UnixNano())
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
	stopSearchCtx, stopSearchCancel := context.WithTimeout(ctx, 1*time.Second)
	defer stopSearchCancel()
	s.search.stopAllBackgroundEmbeddingSyncsContext(stopSearchCtx)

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

	if err := s.search.closeAllContext(stopSearchCtx); err != nil {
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

	procOpts := s.loadAudioProcessingOptions(ctx, active.FS, active.Manifest.MindID)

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
		rootDir := active.RootDir
		svc, newErr := recorder.NewService(recorder.Deps{
			MindFS:        active.FS,
			CaptureDriver: drv,
			Clock:         s.clock,
			EventBus:      s.bus,
			Processing:    &procOpts,
			DiskSpaceChecker: func(context.Context) (uint64, error) {
				if strings.TrimSpace(rootDir) == "" {
					return 0, errors.New("mind root dir is empty")
				}
				return fsutil.AvailableDiskSpace(rootDir)
			},
			SleepObserver: recorder.NewOSSleepObserver(),
			Logger:        s.logger,
		})
		if newErr != nil {
			return recorder.RecordingStatus{}, newErr
		}
		s.activeRecorder = svc
		s.activeRecorderMind = active.Manifest.MindID
	} else {
		s.activeRecorder.SetProcessingOptions(procOpts)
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
	if active := s.mindSvc.ActiveMind(); active != nil {
		if res.AssetPath != "" {
			s.search.indexFiles(ctx, active, res.AssetPath)
		}
		s.bus.Emit(TopicFilesChanged, map[string]any{"mindId": active.Manifest.MindID})
	}
	return res, nil
}

// KeepRecording acknowledges a silence prompt and keeps the active recording running.
func (s *WorkspaceService) KeepRecording(_ context.Context) error {
	s.mediaMu.Lock()
	recSvc := s.activeRecorder
	s.mediaMu.Unlock()
	if recSvc == nil {
		return recorder.ErrNotRecording
	}
	recSvc.KeepRecording()
	return nil
}

// PauseRecording temporarily pauses the active recording without finalizing the file.
func (s *WorkspaceService) PauseRecording(ctx context.Context) (recorder.RecordingStatus, error) {
	s.mediaMu.Lock()
	recSvc := s.activeRecorder
	s.mediaMu.Unlock()
	if recSvc == nil {
		return recorder.RecordingStatus{}, recorder.ErrNotRecording
	}
	return recSvc.PauseRecording(ctx)
}

// ResumeRecording resumes a paused recording.
func (s *WorkspaceService) ResumeRecording(ctx context.Context) (recorder.RecordingStatus, error) {
	s.mediaMu.Lock()
	recSvc := s.activeRecorder
	s.mediaMu.Unlock()
	if recSvc == nil {
		return recorder.RecordingStatus{}, recorder.ErrNotRecording
	}
	return recSvc.ResumeRecording(ctx)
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
	s.search.indexFiles(ctx, active, eventRelPath)
	s.bus.Emit(TopicFilesChanged, map[string]any{"mindId": active.Manifest.MindID})
	return res, nil
}

// DeleteEventRecording removes an audio recording link from an Event's frontmatter
// and permanently deletes the audio file from assets/audio/.
func (s *WorkspaceService) DeleteEventRecording(ctx context.Context, audioRelPath, eventRelPath string) error {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return err
	}
	cleanAudio, err := ports.NormalizeMindPath(audioRelPath, ports.WriteScopeUser, false)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(cleanAudio, "assets/audio/") {
		return fmt.Errorf("invalid audio recording path: %q", audioRelPath)
	}
	cleanEvent, err := ports.NormalizeEventPath(eventRelPath)
	if err != nil {
		return err
	}

	raw, err := active.FS.ReadFile(ctx, cleanEvent)
	if err != nil {
		return err
	}
	updated := recorder.RemoveAudioFromFrontmatter(string(raw), cleanAudio)
	if updated != string(raw) {
		if err := active.FS.WriteFileAtomic(ctx, cleanEvent, []byte(updated), ports.WriteScopeEventEngine); err != nil {
			return err
		}
	}

	if err := active.FS.Remove(ctx, cleanAudio, ports.WriteScopeUser); err != nil && !errors.Is(err, ports.ErrFileNotFound) {
		return err
	}

	s.search.removeFiles(ctx, active, cleanAudio)
	s.search.indexFiles(ctx, active, cleanEvent)
	s.recordPendingDeletes(ctx, active, cleanAudio)
	s.bus.Emit(TopicFilesChanged, map[string]any{"mindId": active.Manifest.MindID})
	return nil
}

// GetAudioExportFormats returns audio export formats available on this host
// ("wav" always; "mp3", "ogg", "m4a" when ffmpeg is installed).
func (s *WorkspaceService) GetAudioExportFormats(_ context.Context) []string {
	return recorder.AvailableExportFormats(exec.LookPath)
}

// ExportAudio converts an audio recording inside assets/audio/ to targetFormat
// and writes it atomically to destPath.
func (s *WorkspaceService) ExportAudio(ctx context.Context, audioRelPath, destPath, targetFormat string) error {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return err
	}
	cleanAudio, err := ports.NormalizeMindPath(audioRelPath, ports.WriteScopeUser, false)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(cleanAudio, "assets/audio/") {
		return fmt.Errorf("invalid audio recording path: %q", audioRelPath)
	}
	srcBytes, err := active.FS.ReadFile(ctx, cleanAudio)
	if err != nil {
		return err
	}
	return recorder.ExportAudioBytesToFile(srcBytes, filepath.Ext(cleanAudio), destPath, targetFormat, exec.LookPath)
}

// WhisperModelStatus describes an available or installed GGML Whisper model.
type WhisperModelStatus struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Filename    string `json:"filename"`
	Installed   bool   `json:"installed"`
	Active      bool   `json:"active"`
}

// STTStatus describes the Speech-to-Text provider and local Whisper model state.
type STTStatus struct {
	STTProvider        string               `json:"sttProvider"`
	STTModel           string               `json:"sttModel"`
	DefaultSTTModel    string               `json:"defaultSttModel"`
	EmbeddedWhisper    bool                 `json:"embeddedWhisper"`
	WhisperBin         string               `json:"whisperBin"`
	WhisperBinDetected string               `json:"whisperBinDetected"`
	WhisperModel       string               `json:"whisperModel"`
	ModelsDir          string               `json:"modelsDir"`
	HasSavedAPIKey     bool                 `json:"hasSavedApiKey"`
	Models             []WhisperModelStatus `json:"models"`
}

func (s *WorkspaceService) whisperModelsDir() string {
	if s.search == nil {
		return ""
	}
	return transcriber.WhisperModelsDir(s.search.modelsDir)
}

func (s *WorkspaceService) activeWhisperModelPath() string {
	if s.search == nil || strings.TrimSpace(s.search.modelsDir) == "" {
		return ""
	}
	var activeID string
	if store := s.ensureAppSettingsStore(); store != nil {
		if cfg, err := store.MigrateLegacyActiveModels(s.search.modelsDir); err == nil {
			activeID = strings.TrimSpace(cfg.WhisperModelID)
		}
	}
	if activeID == "" {
		return ""
	}
	for _, spec := range transcriber.DefaultWhisperModels() {
		if spec.ID == activeID && transcriber.IsWhisperModelInstalled(s.search.modelsDir, spec) {
			return transcriber.WhisperModelPath(s.search.modelsDir, spec)
		}
	}
	return ""
}

// GetAudioSettings returns the active Mind's audio recording post-processing preferences.
func (s *WorkspaceService) GetAudioSettings(ctx context.Context) (recorder.ProcessingOptions, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return recorder.ProcessingOptions{}, err
	}
	return s.loadAudioProcessingOptions(ctx, active.FS, active.Manifest.MindID), nil
}

// SaveAudioSettings updates the active Mind's audio recording post-processing preferences
// and applies them to any active recorder session.
func (s *WorkspaceService) SaveAudioSettings(ctx context.Context, opts recorder.ProcessingOptions) (recorder.ProcessingOptions, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return recorder.ProcessingOptions{}, err
	}
	cfg, err := s.loadAISettingsForMind(ctx, active.FS, active.Manifest.MindID, false, true)
	if err != nil {
		return recorder.ProcessingOptions{}, err
	}
	ec := opts.EchoCancellation
	res := opts.ResidualEchoSuppression
	silenceMins := max(0, opts.SilenceTimeoutMinutes)
	maxMins := max(0, opts.MaxDurationMinutes)
	opts.SilenceTimeoutMinutes = silenceMins
	opts.MaxDurationMinutes = maxMins
	cfg.EchoCancellation = &ec
	cfg.ResidualEchoSuppression = &res
	cfg.SilenceTimeoutMinutes = &silenceMins
	cfg.MaxDurationMinutes = &maxMins
	if err := s.SaveAISettings(ctx, cfg, ""); err != nil {
		return recorder.ProcessingOptions{}, err
	}

	s.mediaMu.Lock()
	if s.activeRecorder != nil && s.activeRecorderMind == active.Manifest.MindID {
		s.activeRecorder.SetProcessingOptions(opts)
	}
	s.mediaMu.Unlock()

	return opts, nil
}

func (s *WorkspaceService) loadAudioProcessingOptions(ctx context.Context, fs ports.MindFS, mindID string) recorder.ProcessingOptions {
	opts := recorder.DefaultProcessingOptions()
	cfg, err := s.loadAISettingsForMind(ctx, fs, mindID, false, true)
	if err != nil {
		return opts
	}
	if cfg.EchoCancellation != nil {
		opts.EchoCancellation = *cfg.EchoCancellation
	}
	if cfg.ResidualEchoSuppression != nil {
		opts.ResidualEchoSuppression = *cfg.ResidualEchoSuppression
	}
	if cfg.SilenceTimeoutMinutes != nil {
		opts.SilenceTimeoutMinutes = max(0, *cfg.SilenceTimeoutMinutes)
	}
	if cfg.MaxDurationMinutes != nil {
		opts.MaxDurationMinutes = max(0, *cfg.MaxDurationMinutes)
	}
	return opts
}

// GetSTTStatus returns the active Mind's Speech-to-Text configuration and installed Whisper models.
func (s *WorkspaceService) GetSTTStatus(ctx context.Context) (STTStatus, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return STTStatus{}, err
	}
	cfg, err := s.loadAISettingsForMind(ctx, active.FS, active.Manifest.MindID, false, true)
	if err != nil {
		return STTStatus{}, err
	}
	stt := strings.ToLower(strings.TrimSpace(cfg.STTProvider))
	if stt == "" {
		stt = transcriber.ProviderLocalWhisper
	}

	hasKey := false
	if stt != transcriber.ProviderLocalWhisper && s.secrets != nil {
		if v, secErr := s.secrets.GetSecret(ctx, aiAPIKeySecretKey(active.Manifest.MindID, stt)); secErr == nil && strings.TrimSpace(v) != "" {
			hasKey = true
		}
	}

	sharedModelsDir := ""
	if s.search != nil {
		sharedModelsDir = s.search.modelsDir
	}
	activeModel := s.activeWhisperModelPath()
	if activeModel == "" {
		activeModel = strings.TrimSpace(cfg.WhisperModel)
	}

	catalog := transcriber.DefaultWhisperModels()
	models := make([]WhisperModelStatus, 0, len(catalog))
	for _, spec := range catalog {
		installed := transcriber.IsWhisperModelInstalled(sharedModelsDir, spec)
		specPath := transcriber.WhisperModelPath(sharedModelsDir, spec)
		models = append(models, WhisperModelStatus{
			ID:          spec.ID,
			Name:        spec.Name,
			Description: spec.Description,
			Filename:    spec.Filename,
			Installed:   installed,
			Active:      installed && specPath != "" && activeModel == specPath,
		})
	}

	return STTStatus{
		STTProvider:        stt,
		STTModel:           strings.TrimSpace(cfg.STTModel),
		DefaultSTTModel:    transcriber.DefaultCloudSTTModel(stt),
		EmbeddedWhisper:    transcriber.EmbeddedWhisperAvailable(),
		WhisperBin:         strings.TrimSpace(cfg.WhisperBin),
		WhisperBinDetected: transcriber.DetectWhisperBinary(exec.LookPath),
		WhisperModel:       activeModel,
		ModelsDir:          s.whisperModelsDir(),
		HasSavedAPIKey:     hasKey,
		Models:             models,
	}, nil
}

// SaveSTTSettings updates the Speech-to-Text provider, optional cloud API key, and optional cloud model.
func (s *WorkspaceService) SaveSTTSettings(ctx context.Context, sttProvider, apiKey, sttModel string) (STTStatus, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return STTStatus{}, err
	}
	stt := strings.ToLower(strings.TrimSpace(sttProvider))
	if stt == "" {
		stt = transcriber.ProviderLocalWhisper
	}
	switch stt {
	case transcriber.ProviderLocalWhisper, transcriber.ProviderOpenAI, transcriber.ProviderDeepgram, transcriber.ProviderGemini:
	default:
		return STTStatus{}, fmt.Errorf("%w: %q", transcriber.ErrUnsupportedProvider, sttProvider)
	}

	cfg, err := s.loadAISettingsForMind(ctx, active.FS, active.Manifest.MindID, false, true)
	if err != nil {
		return STTStatus{}, err
	}
	prevProvider := strings.ToLower(strings.TrimSpace(cfg.STTProvider))
	cfg.STTProvider = stt
	trimmedModel := strings.TrimSpace(sttModel)
	if stt != prevProvider && trimmedModel == "" {
		cfg.STTModel = ""
	} else {
		cfg.STTModel = trimmedModel
	}
	if stt == transcriber.ProviderLocalWhisper && strings.TrimSpace(cfg.WhisperBin) == "" {
		cfg.WhisperBin = transcriber.DetectWhisperBinary(exec.LookPath)
	}
	if strings.TrimSpace(apiKey) != "" && stt != transcriber.ProviderLocalWhisper {
		if err := s.secrets.SetSecret(ctx, aiAPIKeySecretKey(active.Manifest.MindID, stt), strings.TrimSpace(apiKey)); err != nil {
			return STTStatus{}, err
		}
	}
	if err := s.writeMindAISettings(ctx, active, cfg, ""); err != nil {
		return STTStatus{}, err
	}
	return s.GetSTTStatus(ctx)
}

// InstallWhisperModel downloads a curated GGML Whisper model into modelsDir/whisper/ and activates it.
func (s *WorkspaceService) InstallWhisperModel(ctx context.Context, modelID string) (STTStatus, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return STTStatus{}, err
	}
	if s.search == nil || strings.TrimSpace(s.search.modelsDir) == "" {
		return STTStatus{}, errors.New("models directory is not configured")
	}
	var found *transcriber.WhisperModelSpec
	for _, spec := range transcriber.DefaultWhisperModels() {
		if spec.ID == strings.TrimSpace(modelID) {
			cp := spec
			found = &cp
			break
		}
	}
	if found == nil {
		return STTStatus{}, fmt.Errorf("unknown whisper model %q", modelID)
	}
	client := s.search.modelHTTPClient
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	if _, err := transcriber.DownloadWhisperModel(ctx, client, s.search.modelsDir, *found); err != nil {
		return STTStatus{}, err
	}
	if store := s.ensureAppSettingsStore(); store != nil {
		if _, err := store.Update(func(st *config.AppSettings) {
			st.WhisperModelID = found.ID
		}); err != nil {
			return STTStatus{}, fmt.Errorf("persist active whisper model: %w", err)
		}
	}
	_ = os.Remove(filepath.Join(s.whisperModelsDir(), "active.txt"))

	cfg, err := s.loadAISettingsForMind(ctx, active.FS, active.Manifest.MindID, false, true)
	if err != nil {
		return STTStatus{}, err
	}
	cfg.STTProvider = transcriber.ProviderLocalWhisper
	if strings.TrimSpace(cfg.WhisperBin) == "" {
		cfg.WhisperBin = transcriber.DetectWhisperBinary(exec.LookPath)
	}
	// Keep per-Mind ai-settings.json portable (no host-specific absolute model paths).
	cfg.WhisperModel = ""
	if err := s.writeMindAISettings(ctx, active, cfg, ""); err != nil {
		return STTStatus{}, err
	}
	return s.GetSTTStatus(ctx)
}

// SelectWhisperModel activates an installed curated Whisper model in <AppDataDir>/settings.json.
func (s *WorkspaceService) SelectWhisperModel(ctx context.Context, modelID string) (STTStatus, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return STTStatus{}, err
	}
	if s.search == nil || strings.TrimSpace(s.search.modelsDir) == "" {
		return STTStatus{}, errors.New("models directory is not configured")
	}
	cfg, err := s.loadAISettingsForMind(ctx, active.FS, active.Manifest.MindID, false, true)
	if err != nil {
		return STTStatus{}, err
	}

	trimmed := strings.TrimSpace(modelID)
	if trimmed == "" {
		if store := s.ensureAppSettingsStore(); store != nil {
			if _, err := store.Update(func(st *config.AppSettings) {
				st.WhisperModelID = ""
			}); err != nil {
				return STTStatus{}, fmt.Errorf("clear active whisper model: %w", err)
			}
		}
		_ = os.Remove(filepath.Join(s.whisperModelsDir(), "active.txt"))
		cfg.WhisperModel = ""
	} else {
		var found *transcriber.WhisperModelSpec
		for _, spec := range transcriber.DefaultWhisperModels() {
			if spec.ID == trimmed {
				cp := spec
				found = &cp
				break
			}
		}
		if found == nil || !transcriber.IsWhisperModelInstalled(s.search.modelsDir, *found) {
			return STTStatus{}, fmt.Errorf("whisper model %q is not installed", trimmed)
		}
		if store := s.ensureAppSettingsStore(); store != nil {
			if _, err := store.Update(func(st *config.AppSettings) {
				st.WhisperModelID = found.ID
			}); err != nil {
				return STTStatus{}, fmt.Errorf("persist active whisper model: %w", err)
			}
		}
		_ = os.Remove(filepath.Join(s.whisperModelsDir(), "active.txt"))
		cfg.STTProvider = transcriber.ProviderLocalWhisper
		if strings.TrimSpace(cfg.WhisperBin) == "" {
			cfg.WhisperBin = transcriber.DetectWhisperBinary(exec.LookPath)
		}
		cfg.WhisperModel = ""
	}
	if err := s.writeMindAISettings(ctx, active, cfg, ""); err != nil {
		return STTStatus{}, err
	}
	return s.GetSTTStatus(ctx)
}

// RemoveWhisperModel deletes an installed curated Whisper model from disk.
func (s *WorkspaceService) RemoveWhisperModel(ctx context.Context, modelID string) (STTStatus, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return STTStatus{}, err
	}
	if s.search == nil || strings.TrimSpace(s.search.modelsDir) == "" {
		return STTStatus{}, errors.New("models directory is not configured")
	}
	var found *transcriber.WhisperModelSpec
	for _, spec := range transcriber.DefaultWhisperModels() {
		if spec.ID == strings.TrimSpace(modelID) {
			cp := spec
			found = &cp
			break
		}
	}
	if found == nil {
		return STTStatus{}, fmt.Errorf("unknown whisper model %q", modelID)
	}
	removedPath := transcriber.WhisperModelPath(s.search.modelsDir, *found)
	if err := transcriber.RemoveWhisperModel(s.search.modelsDir, *found); err != nil {
		return STTStatus{}, err
	}
	if store := s.ensureAppSettingsStore(); store != nil {
		if st, loadErr := store.Load(); loadErr == nil && st.WhisperModelID == found.ID {
			if _, upErr := store.Update(func(next *config.AppSettings) {
				next.WhisperModelID = ""
			}); upErr != nil {
				return STTStatus{}, fmt.Errorf("clear active whisper model: %w", upErr)
			}
		}
	}
	_ = os.Remove(filepath.Join(s.whisperModelsDir(), "active.txt"))
	cfg, err := s.loadAISettingsForMind(ctx, active.FS, active.Manifest.MindID, false, true)
	if err != nil {
		return STTStatus{}, err
	}
	if cfg.WhisperModel == removedPath {
		cfg.WhisperModel = ""
		if err := s.writeMindAISettings(ctx, active, cfg, ""); err != nil {
			return STTStatus{}, err
		}
	}
	return s.GetSTTStatus(ctx)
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
		svc, fErr := transcriber.NewService(active.FS, tr, s.clock, s.bus)
		if fErr == nil {
			svc.SetLogger(s.logger)
		}
		return svc, fErr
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
	svc.SetLogger(s.logger)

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
		modelPath := strings.TrimSpace(cfg.WhisperModel)
		if modelPath == "" {
			modelPath = s.activeWhisperModelPath()
		}
		if transcriber.EmbeddedWhisperAvailable() && strings.TrimSpace(cfg.WhisperBin) == "" {
			return transcriber.NewEmbeddedWhisperAdapter(modelPath)
		}
		binRaw := strings.TrimSpace(cfg.WhisperBin)
		if binRaw == "" {
			binRaw = transcriber.DetectWhisperBinary(exec.LookPath)
		}
		if binRaw == "" {
			return nil, fmt.Errorf("%w: whisper.cpp binary (whisper-cli or whisper-cpp) not found in PATH — install whisper.cpp or select a cloud STT provider in Preferences", transcriber.ErrInvalidConfig)
		}
		bin, err := validateMindWhisperBin(binRaw)
		if err != nil {
			return nil, err
		}
		runner := s.commandRunner
		if runner == nil {
			runner = transcriber.ExecCommandRunner{}
		}
		return transcriber.NewLocalWhisperAdapter(transcriber.LocalWhisperConfig{
			BinaryPath: bin,
			ModelPath:  modelPath,
		}, runner)
	default:
		return transcriber.NewCloudSTTAdapter(transcriber.CloudSTTConfig{
			Provider:  stt,
			Model:     strings.TrimSpace(cfg.STTModel),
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

func (s *WorkspaceService) migrateActiveMindLegacyAIConfig(ctx context.Context) error {
	store := s.ensureAppSettingsStore()
	if store == nil {
		return nil
	}
	active := s.mindSvc.ActiveMind()
	if active == nil {
		return nil
	}
	cfg, err := s.loadAISettingsForMind(ctx, active.FS, active.Manifest.MindID, false, false)
	if err != nil {
		if errors.Is(err, ports.ErrFileNotFound) {
			return nil
		}
		return err
	}
	if strings.TrimSpace(cfg.AIProfileID) != "" || strings.TrimSpace(cfg.Provider) == "" {
		return nil
	}
	var legacyKey string
	if s.secrets != nil {
		if val, secErr := s.secrets.GetSecret(ctx, aiAPIKeySecretKey(active.Manifest.MindID, cfg.Provider)); secErr == nil {
			legacyKey = strings.TrimSpace(val)
		} else if !errors.Is(secErr, ports.ErrSecretNotFound) {
			return secErr
		}
	}
	// Skip Minds that only persisted STT/audio settings without configuring an AI Assistant.
	if strings.TrimSpace(cfg.Model) == "" && strings.TrimSpace(cfg.Endpoint) == "" && legacyKey == "" {
		return nil
	}

	appCfg, err := store.Load()
	if err != nil {
		return err
	}
	var matchedID string
	for _, p := range appCfg.AIProfiles {
		if !strings.EqualFold(p.Provider, cfg.Provider) ||
			strings.TrimSpace(p.Endpoint) != strings.TrimSpace(cfg.Endpoint) ||
			strings.TrimSpace(p.Model) != strings.TrimSpace(cfg.Model) {
			continue
		}
		if legacyKey == "" {
			matchedID = p.ID
			break
		}
		if s.secrets != nil {
			if existingKey, secErr := s.secrets.GetSecret(ctx, aiProfileAPIKeySecretKey(p.ID)); secErr == nil && strings.TrimSpace(existingKey) == legacyKey {
				matchedID = p.ID
				break
			}
		}
	}
	if matchedID == "" {
		profileName := strings.TrimSpace(active.Manifest.Name)
		if profileName != "" {
			profileName = fmt.Sprintf("%s (%s)", profileName, cfg.Provider)
		} else {
			profileName = cfg.Provider
		}
		saved, saveErr := s.SaveAIProfile(ctx, config.AIProfile{
			Name:     profileName,
			Provider: cfg.Provider,
			Endpoint: cfg.Endpoint,
			Model:    cfg.Model,
		}, legacyKey)
		if saveErr != nil {
			return saveErr
		}
		matchedID = saved.ID
	}
	cfg.AIProfileID = matchedID
	return s.writeMindAISettings(ctx, active, cfg, "")
}

// ListAIProfiles returns all global AI provider configurations with HasSavedAPIKey populated.
func (s *WorkspaceService) ListAIProfiles(ctx context.Context) ([]config.AIProfile, error) {
	store := s.ensureAppSettingsStore()
	if store == nil {
		return []config.AIProfile{}, nil
	}
	if err := s.migrateActiveMindLegacyAIConfig(ctx); err != nil {
		return nil, err
	}
	appCfg, err := store.Load()
	if err != nil {
		return nil, err
	}
	out := make([]config.AIProfile, 0, len(appCfg.AIProfiles))
	for _, p := range appCfg.AIProfiles {
		p.HasSavedAPIKey = false
		if s.secrets != nil && strings.TrimSpace(p.ID) != "" {
			if val, secErr := s.secrets.GetSecret(ctx, aiProfileAPIKeySecretKey(p.ID)); secErr == nil && strings.TrimSpace(val) != "" {
				p.HasSavedAPIKey = true
			} else if secErr != nil && !errors.Is(secErr, ports.ErrSecretNotFound) {
				return nil, secErr
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// SaveAIProfile creates or updates a global AI provider configuration and stores any provided API key in SecretStore.
func (s *WorkspaceService) SaveAIProfile(ctx context.Context, profile config.AIProfile, apiKey string) (config.AIProfile, error) {
	store := s.ensureAppSettingsStore()
	if store == nil {
		return config.AIProfile{}, errors.New("app settings store is not configured")
	}
	name := strings.TrimSpace(profile.Name)
	if name == "" {
		return config.AIProfile{}, errors.New("AI profile name is required")
	}
	provider := strings.ToLower(strings.TrimSpace(profile.Provider))
	if provider == "" {
		provider = ai.ProviderOllama
	}
	switch provider {
	case ai.ProviderOllama, ai.ProviderOpenAI, ai.ProviderAnthropic, ai.ProviderGemini:
	default:
		return config.AIProfile{}, fmt.Errorf("%w: %q", ai.ErrUnsupportedProvider, profile.Provider)
	}
	endpoint, urlErr := validateAIEndpoint(provider, profile.Endpoint)
	if urlErr != nil {
		return config.AIProfile{}, urlErr
	}
	id := strings.TrimSpace(profile.ID)
	if id == "" {
		id = newAIProfileID()
	}
	cleaned := config.AIProfile{
		ID:       id,
		Name:     name,
		Provider: provider,
		Endpoint: endpoint,
		Model:    strings.TrimSpace(profile.Model),
	}
	if strings.TrimSpace(apiKey) != "" {
		if err := s.secrets.SetSecret(ctx, aiProfileAPIKeySecretKey(id), strings.TrimSpace(apiKey)); err != nil {
			return config.AIProfile{}, err
		}
	}
	if _, err := store.Update(func(cfg *config.AppSettings) {
		replaced := false
		for i := range cfg.AIProfiles {
			if cfg.AIProfiles[i].ID == id {
				cfg.AIProfiles[i] = cleaned
				replaced = true
				break
			}
		}
		if !replaced {
			cfg.AIProfiles = append(cfg.AIProfiles, cleaned)
		}
	}); err != nil {
		return config.AIProfile{}, err
	}
	if s.secrets != nil {
		if val, secErr := s.secrets.GetSecret(ctx, aiProfileAPIKeySecretKey(id)); secErr == nil && strings.TrimSpace(val) != "" {
			cleaned.HasSavedAPIKey = true
		}
	}
	return cleaned, nil
}

// DeleteAIProfile removes a global AI provider configuration and its stored API key.
func (s *WorkspaceService) DeleteAIProfile(ctx context.Context, profileID string) error {
	id := strings.TrimSpace(profileID)
	if id == "" {
		return errors.New("profileId is required")
	}
	store := s.ensureAppSettingsStore()
	if store == nil {
		return errors.New("app settings store is not configured")
	}
	if _, err := store.Update(func(cfg *config.AppSettings) {
		filtered := make([]config.AIProfile, 0, len(cfg.AIProfiles))
		for _, p := range cfg.AIProfiles {
			if p.ID != id {
				filtered = append(filtered, p)
			}
		}
		cfg.AIProfiles = filtered
	}); err != nil {
		return err
	}
	if s.secrets != nil {
		if err := s.secrets.DeleteSecret(ctx, aiProfileAPIKeySecretKey(id)); err != nil && !errors.Is(err, ports.ErrSecretNotFound) {
			return err
		}
	}
	return nil
}

// SelectMindAIProfile binds the active Mind to a global AI profile ID (or clears it when empty).
func (s *WorkspaceService) SelectMindAIProfile(ctx context.Context, profileID string) error {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return err
	}
	id := strings.TrimSpace(profileID)
	var chosen *config.AIProfile
	if id != "" {
		profiles, listErr := s.ListAIProfiles(ctx)
		if listErr != nil {
			return listErr
		}
		for i := range profiles {
			if profiles[i].ID == id {
				chosen = &profiles[i]
				break
			}
		}
		if chosen == nil {
			return fmt.Errorf("AI profile %q not found", id)
		}
	}
	cfg, err := s.loadAISettingsForMind(ctx, active.FS, active.Manifest.MindID, false, true)
	if err != nil {
		return err
	}
	cfg.AIProfileID = id
	if chosen != nil {
		cfg.Provider = chosen.Provider
		cfg.Endpoint = chosen.Endpoint
		cfg.Model = chosen.Model
	}
	return s.writeMindAISettings(ctx, active, cfg, "")
}

// GetAISettings returns non-secret AI/STT settings for the active Mind.
func (s *WorkspaceService) GetAISettings(ctx context.Context) (AISettingsDTO, error) {
	if err := s.migrateActiveMindLegacyAIConfig(ctx); err != nil {
		return AISettingsDTO{}, err
	}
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
	if existing, loadErr := s.loadAISettingsForMind(ctx, active.FS, active.Manifest.MindID, false, true); loadErr == nil {
		if strings.TrimSpace(cfg.STTProvider) == "" {
			cfg.STTProvider = existing.STTProvider
		}
		if strings.TrimSpace(cfg.STTModel) == "" {
			cfg.STTModel = existing.STTModel
		}
		if strings.TrimSpace(cfg.WhisperBin) == "" {
			cfg.WhisperBin = existing.WhisperBin
		}
		if strings.TrimSpace(cfg.WhisperModel) == "" {
			cfg.WhisperModel = existing.WhisperModel
		}
		if cfg.EchoCancellation == nil {
			cfg.EchoCancellation = existing.EchoCancellation
		}
		if cfg.AIProfileID == "" {
			cfg.AIProfileID = existing.AIProfileID
		}
		if cfg.ResidualEchoSuppression == nil {
			cfg.ResidualEchoSuppression = existing.ResidualEchoSuppression
		}
		if cfg.SilenceTimeoutMinutes == nil {
			cfg.SilenceTimeoutMinutes = existing.SilenceTimeoutMinutes
		}
		if cfg.MaxDurationMinutes == nil {
			cfg.MaxDurationMinutes = existing.MaxDurationMinutes
		}
	}
	return s.writeMindAISettings(ctx, active, cfg, apiKey)
}

func (s *WorkspaceService) resolveAIProfile(profileID string) (config.AIProfile, bool, error) {
	id := strings.TrimSpace(profileID)
	if id == "" {
		return config.AIProfile{}, false, nil
	}
	store := s.ensureAppSettingsStore()
	if store == nil {
		return config.AIProfile{}, false, errors.New("app settings store is not configured")
	}
	appCfg, err := store.Load()
	if err != nil {
		return config.AIProfile{}, false, err
	}
	for _, p := range appCfg.AIProfiles {
		if p.ID == id {
			return p, true, nil
		}
	}
	return config.AIProfile{}, false, nil
}

func (s *WorkspaceService) writeMindAISettings(ctx context.Context, active *mind.Mind, cfg AISettingsDTO, apiKey string) error {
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
	if allowDefaults {
		if strings.TrimSpace(cfg.Provider) == "" {
			cfg.Provider = ai.ProviderOllama
		}
		if strings.TrimSpace(cfg.Provider) == ai.ProviderOllama && strings.TrimSpace(cfg.Endpoint) == "" {
			cfg.Endpoint = "http://127.0.0.1:11434/v1"
		}
		if strings.TrimSpace(cfg.Provider) == ai.ProviderOllama && strings.TrimSpace(cfg.Model) == "" {
			cfg.Model = "llama3.2"
		}
	}
	if probeAPIKey {
		secretKey := ""
		if strings.TrimSpace(cfg.AIProfileID) != "" {
			if prof, ok, profErr := s.resolveAIProfile(cfg.AIProfileID); profErr == nil && ok {
				cfg.Provider = prof.Provider
				cfg.Endpoint = prof.Endpoint
				cfg.Model = prof.Model
				secretKey = aiProfileAPIKeySecretKey(prof.ID)
			}
		} else if cfg.Provider != "" {
			secretKey = aiAPIKeySecretKey(mindID, cfg.Provider)
		}
		if secretKey != "" {
			_, secErr := s.secrets.GetSecret(ctx, secretKey)
			if secErr == nil {
				cfg.HasSavedAPIKey = true
			} else if !errors.Is(secErr, ports.ErrSecretNotFound) {
				s.logger.Warn("failed checking saved AI API key", "mindId", mindID, "provider", cfg.Provider, "err", secErr)
				return AISettingsDTO{}, secErr
			}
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
	secretKey := aiAPIKeySecretKey(active.Manifest.MindID, cfg.Provider)
	if strings.TrimSpace(cfg.AIProfileID) != "" {
		prof, ok, profErr := s.resolveAIProfile(cfg.AIProfileID)
		if profErr != nil {
			return nil, active.Manifest.MindID, cfg, profErr
		}
		if !ok {
			return nil, active.Manifest.MindID, cfg, fmt.Errorf("configured AI profile %q not found", cfg.AIProfileID)
		}
		cfg.Provider = prof.Provider
		cfg.Endpoint = prof.Endpoint
		cfg.Model = prof.Model
		secretKey = aiProfileAPIKeySecretKey(prof.ID)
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
		if strings.EqualFold(strings.TrimSpace(cfg.Provider), ai.ProviderOllama) {
			if _, isStdClient := httpClient.(*http.Client); httpClient == nil || isStdClient {
				httpClient = &http.Client{Timeout: defaultMediaHTTPTimeout}
			}
		}
		if strings.EqualFold(strings.TrimSpace(cfg.Provider), ai.ProviderOllama) {
			if val, secErr := s.secrets.GetSecret(ctx, secretKey); secErr != nil || strings.TrimSpace(val) == "" {
				secretKey = ""
			}
		}
		provider, err = ai.NewHTTPProvider(ctx, ai.ProviderConfig{
			Kind:      cfg.Provider,
			Endpoint:  cfg.Endpoint,
			Model:     cfg.Model,
			SecretKey: secretKey,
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
		Logger:     s.logger,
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
