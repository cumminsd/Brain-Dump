package recorder

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/darin/braindump/internal/ports"
)

type activeRecording struct {
	session    CaptureSession
	assetPath  string
	eventPath  string
	startedAt  time.Time
	sampleRate int
}

// Service coordinates dual-channel audio recording, WAV persistence, Event
// frontmatter linking, and active-path protection against orphan pruning.
type Service struct {
	lifecycleMu sync.Mutex
	mu          sync.RWMutex
	fs          ports.MindFS
	driver      AudioCaptureDriver
	clock       ports.Clock
	bus         ports.WindowEventBus
	sampleRate  int
	processing  ProcessingOptions
	logger      *slog.Logger
	active      *activeRecording
}

// NewService constructs a recorder Service, failing fast on nil dependencies.
func NewService(deps Deps) (*Service, error) {
	if deps.MindFS == nil {
		return nil, ErrNilMindFS
	}
	if deps.CaptureDriver == nil {
		return nil, ErrNilCaptureDriver
	}
	if deps.Clock == nil {
		return nil, ErrNilClock
	}
	if deps.EventBus == nil {
		return nil, ErrNilEventBus
	}
	sampleRate := deps.SampleRate
	if sampleRate <= 0 {
		sampleRate = DefaultSampleRate
	}
	procOpts := DefaultProcessingOptions()
	if deps.Processing != nil {
		procOpts = *deps.Processing
	}
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		fs:         deps.MindFS,
		driver:     deps.CaptureDriver,
		clock:      deps.Clock,
		bus:        deps.EventBus,
		sampleRate: sampleRate,
		processing: procOpts,
		logger:     logger,
	}, nil
}

// SetProcessingOptions updates the audio post-processing preferences used when finalizing recordings.
func (s *Service) SetProcessingOptions(opts ProcessingOptions) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.processing = opts
}

// ProcessingOptions returns a snapshot of the active audio post-processing preferences.
func (s *Service) ProcessingOptions() ProcessingOptions {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.processing
}

// StartRecording begins a dual-channel capture session, reserves a timestamped
// WAV path under assets/audio/, and emits a recorder:status event.
func (s *Service) StartRecording(ctx context.Context, eventRelPath string) (RecordingStatus, error) {
	cleanEventPath, err := normalizeOptionalEventPath(eventRelPath)
	if err != nil {
		return RecordingStatus{}, err
	}

	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	s.mu.RLock()
	alreadyActive := s.active != nil
	s.mu.RUnlock()
	if alreadyActive {
		return RecordingStatus{}, ErrRecordingActive
	}

	startedAt := s.clock.Now()
	assetPath, err := s.nextAvailableAudioPath(ctx, startedAt)
	if err != nil {
		return RecordingStatus{}, err
	}

	session, err := s.driver.StartCapture(ctx, s.sampleRate)
	if err != nil {
		s.logger.Error("recorder: start capture failed", "assetPath", assetPath, "eventPath", cleanEventPath, "sampleRate", s.sampleRate, "error", err)
		return RecordingStatus{}, err
	}
	s.logger.Info("recorder: capture started", "assetPath", assetPath, "eventPath", cleanEventPath, "sampleRate", s.sampleRate)

	status := RecordingStatus{
		Active:     true,
		AssetPath:  assetPath,
		EventPath:  cleanEventPath,
		StartedAt:  startedAt,
		SampleRate: s.sampleRate,
	}

	s.mu.Lock()
	s.active = &activeRecording{
		session:    session,
		assetPath:  assetPath,
		eventPath:  cleanEventPath,
		startedAt:  startedAt,
		sampleRate: s.sampleRate,
	}
	s.mu.Unlock()

	s.bus.Emit(TopicRecorderStatus, status)
	return status, nil
}

// StopRecording stops the active capture, encodes a dual-channel WAV file,
// writes it atomically to MindFS, optionally links it in the Event frontmatter,
// and emits an inactive recorder:status event.
func (s *Service) StopRecording(ctx context.Context) (RecordingResult, error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	s.mu.RLock()
	active := s.active
	procOpts := s.processing
	s.mu.RUnlock()
	if active == nil {
		return RecordingResult{}, ErrNotRecording
	}

	defer func() {
		s.mu.Lock()
		s.active = nil
		s.mu.Unlock()
		s.bus.Emit(TopicRecorderStatus, RecordingStatus{Active: false})
	}()

	var (
		sampleCount int
		wavBytes    []byte
	)
	if sc, ok := active.session.(StreamingCaptureSession); ok {
		tmpWav, err := os.CreateTemp("", "braindump-wav-*.wav")
		if err != nil {
			return RecordingResult{}, fmt.Errorf("recorder: create temp wav: %w", err)
		}
		tmpName := tmpWav.Name()
		defer func() {
			_ = tmpWav.Close()
			_ = os.Remove(tmpName)
		}()
		sampleCount, _, err = sc.StopToWAV(tmpWav, active.sampleRate)
		if err != nil {
			s.logger.Error("recorder: stop streaming capture failed", "assetPath", active.assetPath, "error", err)
			return RecordingResult{}, fmt.Errorf("recorder: stop streaming capture: %w", err)
		}
		if _, err := tmpWav.Seek(0, io.SeekStart); err != nil {
			return RecordingResult{}, fmt.Errorf("recorder: rewind temp wav: %w", err)
		}
		wavBytes, err = io.ReadAll(tmpWav)
		if err != nil {
			return RecordingResult{}, fmt.Errorf("recorder: read temp wav: %w", err)
		}
	} else {
		mic, speaker, err := active.session.Stop()
		if err != nil {
			s.logger.Error("recorder: stop capture failed", "assetPath", active.assetPath, "error", err)
			return RecordingResult{}, fmt.Errorf("recorder: stop capture: %w", err)
		}
		wavBytes, err = EncodeDualChannelWAV(mic, speaker, active.sampleRate)
		if err != nil {
			return RecordingResult{}, fmt.Errorf("recorder: encode wav: %w", err)
		}
		sampleCount = max(len(mic), len(speaker))
	}

	wavBytes, procErr := ProcessDualChannelWAV(wavBytes, procOpts)
	if procErr != nil {
		s.logger.Error("recorder: post-process wav failed", "assetPath", active.assetPath, "error", procErr)
		return RecordingResult{}, fmt.Errorf("recorder: post-process wav: %w", procErr)
	}

	if err := s.fs.WriteFileAtomic(ctx, active.assetPath, wavBytes, ports.WriteScopeUser); err != nil {
		s.logger.Error("recorder: write wav failed", "assetPath", active.assetPath, "error", err)
		return RecordingResult{}, fmt.Errorf("recorder: write %s: %w", active.assetPath, err)
	}

	if active.eventPath != "" {
		if err := s.linkAudioInEvent(ctx, active.eventPath, active.assetPath); err != nil {
			s.logger.Error("recorder: link audio in event failed", "assetPath", active.assetPath, "eventPath", active.eventPath, "error", err)
			return RecordingResult{}, fmt.Errorf("recorder: link audio in %s: %w", active.eventPath, err)
		}
	}

	stoppedAt := s.clock.Now()
	s.logger.Info("recorder: capture saved",
		"assetPath", active.assetPath,
		"eventPath", active.eventPath,
		"durationMs", stoppedAt.Sub(active.startedAt).Milliseconds(),
		"sampleCount", sampleCount,
		"sizeBytes", len(wavBytes),
		"echoCancellation", procOpts.EchoCancellation,
		"residualSuppression", procOpts.ResidualEchoSuppression,
	)

	return RecordingResult{
		AssetPath:   active.assetPath,
		EventPath:   active.eventPath,
		StartedAt:   active.startedAt,
		StoppedAt:   stoppedAt,
		Duration:    stoppedAt.Sub(active.startedAt),
		SampleRate:  active.sampleRate,
		SampleCount: sampleCount,
		SizeBytes:   len(wavBytes),
	}, nil
}

// ActiveRecordingPaths implements assets.ActiveRecordingProvider so the orphan
// pruner never deletes in-progress recordings.
func (s *Service) ActiveRecordingPaths(_ context.Context) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.active == nil {
		return nil, nil
	}
	return []string{s.active.assetPath}, nil
}

// Status returns a snapshot of the current recording state.
func (s *Service) Status() RecordingStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.active == nil {
		return RecordingStatus{Active: false}
	}
	return RecordingStatus{
		Active:     true,
		AssetPath:  s.active.assetPath,
		EventPath:  s.active.eventPath,
		StartedAt:  s.active.startedAt,
		SampleRate: s.active.sampleRate,
	}
}

func (s *Service) nextAvailableAudioPath(ctx context.Context, startedAt time.Time) (string, error) {
	stamp := startedAt.Format("2006-01-02T15-04-05")
	candidate := fmt.Sprintf("assets/audio/%s.wav", stamp)
	for suffix := 2; suffix <= 100; suffix++ {
		rc, err := s.fs.OpenReader(ctx, candidate)
		if err != nil {
			if errors.Is(err, ports.ErrFileNotFound) {
				return candidate, nil
			}
			return "", fmt.Errorf("recorder: check audio path %s: %w", candidate, err)
		}
		_ = rc.Close()
		candidate = fmt.Sprintf("assets/audio/%s-%d.wav", stamp, suffix)
	}
	return "", fmt.Errorf("recorder: exhausted unique audio filenames for %s", stamp)
}

func normalizeOptionalEventPath(eventRelPath string) (string, error) {
	trimmed := strings.TrimSpace(eventRelPath)
	if trimmed == "" {
		return "", nil
	}
	clean, err := ports.NormalizeEventPath(trimmed)
	if err != nil {
		if errors.Is(err, ports.ErrProtectedEventsDir) {
			return "", ErrInvalidEventPath
		}
		return "", err
	}
	return clean, nil
}

func (s *Service) linkAudioInEvent(ctx context.Context, eventPath, assetPath string) error {
	raw, err := s.fs.ReadFile(ctx, eventPath)
	if err != nil {
		return err
	}
	updated := upsertAudioFrontmatter(string(raw), assetPath)
	return s.fs.WriteFileAtomic(ctx, eventPath, []byte(updated), ports.WriteScopeEventEngine)
}

func upsertAudioFrontmatter(raw, assetPath string) string {
	audioItem := fmt.Sprintf(`"[[%s]]"`, assetPath)
	audioLine := fmt.Sprintf(`audio: %s`, audioItem)
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(norm, "---\n") {
		return "---\n" + audioLine + "\n---\n\n" + strings.TrimPrefix(norm, "\n")
	}

	rest := norm[4:]
	lines := strings.Split(rest, "\n")
	endIdx := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" || trimmed == "..." {
			endIdx = i
			break
		}
	}
	if endIdx < 0 {
		return "---\n" + audioLine + "\n---\n\n" + strings.TrimPrefix(norm, "\n")
	}

	fmLines := append([]string(nil), lines[:endIdx]...)
	audioIdx := -1
	for i, line := range fmLines {
		if strings.HasPrefix(strings.TrimSpace(line), "audio:") {
			audioIdx = i
			break
		}
	}

	if audioIdx < 0 {
		fmLines = append(fmLines, audioLine)
	} else {
		existingRest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(fmLines[audioIdx]), "audio:"))
		var items []string
		insertEnd := audioIdx + 1
		if existingRest != "" {
			items = append(items, existingRest)
		} else {
			for j := audioIdx + 1; j < len(fmLines); j++ {
				t := strings.TrimSpace(fmLines[j])
				if strings.HasPrefix(t, "- ") {
					items = append(items, strings.TrimSpace(strings.TrimPrefix(t, "- ")))
					insertEnd = j + 1
				} else if t == "" {
					insertEnd = j + 1
				} else {
					break
				}
			}
		}

		alreadyPresent := false
		for _, it := range items {
			unquoted := strings.Trim(it, `"'`)
			if unquoted == fmt.Sprintf("[[%s]]", assetPath) || unquoted == assetPath {
				alreadyPresent = true
				break
			}
		}
		if !alreadyPresent {
			items = append(items, audioItem)
		}

		var replacement []string
		if len(items) == 1 {
			replacement = []string{fmt.Sprintf("audio: %s", items[0])}
		} else {
			replacement = make([]string, 0, 1+len(items))
			replacement = append(replacement, "audio:")
			for _, it := range items {
				if !strings.HasPrefix(it, `"`) && !strings.HasPrefix(it, `'`) {
					it = fmt.Sprintf(`"%s"`, it)
				}
				replacement = append(replacement, "  - "+it)
			}
		}

		updated := make([]string, 0, len(fmLines)-insertEnd+audioIdx+len(replacement))
		updated = append(updated, fmLines[:audioIdx]...)
		updated = append(updated, replacement...)
		updated = append(updated, fmLines[insertEnd:]...)
		fmLines = updated
	}

	var b strings.Builder
	b.WriteString("---\n")
	for _, line := range fmLines {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteString(strings.Join(lines[endIdx:], "\n"))
	return b.String()
}

// RemoveAudioFromFrontmatter removes assetPath from an Event's YAML `audio:`
// scalar or list field, collapsing a remaining 1-item list back to scalar form.
func RemoveAudioFromFrontmatter(raw, assetPath string) string {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(norm, "---\n") {
		return raw
	}
	rest := norm[4:]
	lines := strings.Split(rest, "\n")
	endIdx := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" || trimmed == "..." {
			endIdx = i
			break
		}
	}
	if endIdx < 0 {
		return raw
	}

	fmLines := append([]string(nil), lines[:endIdx]...)
	audioIdx := -1
	for i, line := range fmLines {
		if strings.HasPrefix(strings.TrimSpace(line), "audio:") {
			audioIdx = i
			break
		}
	}
	if audioIdx < 0 {
		return raw
	}

	existingRest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(fmLines[audioIdx]), "audio:"))
	var items []string
	insertEnd := audioIdx + 1
	if existingRest != "" {
		items = append(items, existingRest)
	} else {
		for j := audioIdx + 1; j < len(fmLines); j++ {
			t := strings.TrimSpace(fmLines[j])
			if strings.HasPrefix(t, "- ") {
				items = append(items, strings.TrimSpace(strings.TrimPrefix(t, "- ")))
				insertEnd = j + 1
			} else if t == "" {
				insertEnd = j + 1
			} else {
				break
			}
		}
	}

	targetWiki := fmt.Sprintf("[[%s]]", assetPath)
	kept := make([]string, 0, len(items))
	for _, it := range items {
		unquoted := strings.Trim(it, `"'`)
		if unquoted == targetWiki || unquoted == assetPath {
			continue
		}
		kept = append(kept, it)
	}

	var replacement []string
	switch len(kept) {
	case 0:
		replacement = nil
	case 1:
		it := kept[0]
		if !strings.HasPrefix(it, `"`) && !strings.HasPrefix(it, `'`) {
			it = fmt.Sprintf(`"%s"`, it)
		}
		replacement = []string{"audio: " + it}
	default:
		replacement = make([]string, 0, 1+len(kept))
		replacement = append(replacement, "audio:")
		for _, it := range kept {
			if !strings.HasPrefix(it, `"`) && !strings.HasPrefix(it, `'`) {
				it = fmt.Sprintf(`"%s"`, it)
			}
			replacement = append(replacement, "  - "+it)
		}
	}

	updated := make([]string, 0, len(fmLines)-(insertEnd-audioIdx)+len(replacement))
	updated = append(updated, fmLines[:audioIdx]...)
	updated = append(updated, replacement...)
	updated = append(updated, fmLines[insertEnd:]...)

	var b strings.Builder
	b.WriteString("---\n")
	for _, line := range updated {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteString(strings.Join(lines[endIdx:], "\n"))
	return b.String()
}
