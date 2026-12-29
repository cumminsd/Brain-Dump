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
	session          CaptureSession
	assetPath        string
	eventPath        string
	startedAt        time.Time
	sampleRate       int
	paused           bool
	pausedAt         time.Time
	accumulatedPause time.Duration
	lastAudioAt      time.Time
	promptActive     bool
	promptDeadline   time.Time
	watchdogCancel   context.CancelFunc
	watchdogDone     chan struct{}
	unsubSleep       func()
}

// Service coordinates dual-channel audio recording, WAV persistence, Event
// frontmatter linking, and active-path protection against orphan pruning.
type Service struct {
	lifecycleMu           sync.Mutex
	mu                    sync.RWMutex
	fs                    ports.MindFS
	driver                AudioCaptureDriver
	clock                 ports.Clock
	bus                   ports.WindowEventBus
	sampleRate            int
	processing            ProcessingOptions
	diskSpaceChecker      DiskSpaceChecker
	sleepObserver         SleepObserver
	watchdogInterval      time.Duration
	silencePromptDuration time.Duration
	logger                *slog.Logger
	active                *activeRecording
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
	watchdogInterval := deps.WatchdogInterval
	if watchdogInterval <= 0 {
		watchdogInterval = DefaultWatchdogInterval
	}
	silencePromptDuration := deps.SilencePromptDuration
	if silencePromptDuration <= 0 {
		silencePromptDuration = DefaultSilencePromptDuration
	}
	return &Service{
		fs:                    deps.MindFS,
		driver:                deps.CaptureDriver,
		clock:                 deps.Clock,
		bus:                   deps.EventBus,
		sampleRate:            sampleRate,
		processing:            procOpts,
		diskSpaceChecker:      deps.DiskSpaceChecker,
		sleepObserver:         deps.SleepObserver,
		watchdogInterval:      watchdogInterval,
		silencePromptDuration: silencePromptDuration,
		logger:                logger,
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

	watchdogCtx, watchdogCancel := context.WithCancel(context.Background())
	watchdogDone := make(chan struct{})
	var unsubSleep func()
	if s.sleepObserver != nil {
		unsubSleep = s.sleepObserver.SubscribeSleep(func() {
			go s.autoStop(AutoStopReasonSleep, "Recording stopped automatically before system sleep.")
		})
	}

	rec := &activeRecording{
		session:        session,
		assetPath:      assetPath,
		eventPath:      cleanEventPath,
		startedAt:      startedAt,
		sampleRate:     s.sampleRate,
		lastAudioAt:    startedAt,
		watchdogCancel: watchdogCancel,
		watchdogDone:   watchdogDone,
		unsubSleep:     unsubSleep,
	}

	s.mu.Lock()
	s.active = rec
	s.mu.Unlock()

	go s.runWatchdog(watchdogCtx, rec)

	s.bus.Emit(TopicRecorderStatus, status)
	return status, nil
}

// PauseRecording temporarily pauses capture, suspending silence and max-duration
// countdowns without finalizing the WAV file.
func (s *Service) PauseRecording(_ context.Context) (RecordingStatus, error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	now := s.clock.Now()
	s.mu.Lock()
	rec := s.active
	if rec == nil {
		s.mu.Unlock()
		return RecordingStatus{}, ErrNotRecording
	}
	var wasPrompting bool
	if !rec.paused {
		rec.paused = true
		rec.pausedAt = now
		wasPrompting = rec.promptActive
		rec.promptActive = false
		rec.promptDeadline = time.Time{}
	}
	st := RecordingStatus{
		Active:     true,
		Paused:     true,
		AssetPath:  rec.assetPath,
		EventPath:  rec.eventPath,
		StartedAt:  rec.startedAt,
		SampleRate: rec.sampleRate,
	}
	s.mu.Unlock()

	if ps, ok := rec.session.(PausableCaptureSession); ok {
		ps.SetPaused(true)
	}
	if wasPrompting {
		s.bus.Emit(TopicRecorderSilencePrompt, SilencePromptEvent{Active: false})
	}
	s.bus.Emit(TopicRecorderStatus, st)
	return st, nil
}

// ResumeRecording resumes a paused capture and resets the silence timer.
func (s *Service) ResumeRecording(_ context.Context) (RecordingStatus, error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	now := s.clock.Now()
	s.mu.Lock()
	rec := s.active
	if rec == nil {
		s.mu.Unlock()
		return RecordingStatus{}, ErrNotRecording
	}
	if rec.paused {
		if !rec.pausedAt.IsZero() && now.After(rec.pausedAt) {
			rec.accumulatedPause += now.Sub(rec.pausedAt)
		}
		rec.paused = false
		rec.pausedAt = time.Time{}
		rec.lastAudioAt = now
	}
	st := RecordingStatus{
		Active:     true,
		Paused:     false,
		AssetPath:  rec.assetPath,
		EventPath:  rec.eventPath,
		StartedAt:  rec.startedAt,
		SampleRate: rec.sampleRate,
	}
	s.mu.Unlock()

	if ps, ok := rec.session.(PausableCaptureSession); ok {
		ps.SetPaused(false)
	}
	s.bus.Emit(TopicRecorderStatus, st)
	return st, nil
}

// KeepRecording acknowledges a silence prompt, resets the silence timer, and
// dismisses any active silence countdown banner.
func (s *Service) KeepRecording() {
	now := s.clock.Now()
	s.mu.Lock()
	if s.active == nil {
		s.mu.Unlock()
		return
	}
	wasPrompting := s.active.promptActive
	s.active.lastAudioAt = now
	s.active.promptActive = false
	s.active.promptDeadline = time.Time{}
	s.mu.Unlock()

	if wasPrompting {
		s.bus.Emit(TopicRecorderSilencePrompt, SilencePromptEvent{Active: false})
	}
}

func (s *Service) runWatchdog(ctx context.Context, rec *activeRecording) {
	defer close(rec.watchdogDone)
	ticker := time.NewTicker(s.watchdogInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if reason, msg, stop := s.checkWatchdogTick(ctx, rec); stop {
				go s.autoStop(reason, msg)
				return
			}
		}
	}
}

func (s *Service) checkWatchdogTick(ctx context.Context, rec *activeRecording) (AutoStopReason, string, bool) {
	now := s.clock.Now()

	if s.diskSpaceChecker != nil {
		if freeBytes, err := s.diskSpaceChecker(ctx); err == nil && freeBytes < MinFreeDiskBytes {
			return AutoStopReasonLowDiskSpace, "Recording stopped automatically because available disk space is below 250 MB.", true
		}
	}

	s.mu.Lock()
	if s.active != rec {
		s.mu.Unlock()
		return "", "", false
	}
	if rec.paused {
		s.mu.Unlock()
		return "", "", false
	}
	opts := s.processing
	startedAt := rec.startedAt
	accumulatedPause := rec.accumulatedPause
	lastAudioAt := rec.lastAudioAt
	promptActive := rec.promptActive
	promptDeadline := rec.promptDeadline
	s.mu.Unlock()

	if opts.MaxDurationMinutes > 0 {
		maxDur := time.Duration(opts.MaxDurationMinutes) * time.Minute
		activeElapsed := now.Sub(startedAt) - accumulatedPause
		if activeElapsed >= maxDur {
			return AutoStopReasonMaxDuration, fmt.Sprintf("Recording stopped automatically after reaching the %d-minute maximum duration.", opts.MaxDurationMinutes), true
		}
	}

	if opts.SilenceTimeoutMinutes > 0 {
		if am, ok := rec.session.(ActivityMonitor); ok {
			peak := am.PeakAmplitudeSinceLastCheck()
			if peak >= SilenceAmplitudeThreshold {
				s.mu.Lock()
				if s.active == rec {
					rec.lastAudioAt = now
					wasPrompting := rec.promptActive
					rec.promptActive = false
					rec.promptDeadline = time.Time{}
					s.mu.Unlock()
					if wasPrompting {
						s.bus.Emit(TopicRecorderSilencePrompt, SilencePromptEvent{Active: false})
					}
				} else {
					s.mu.Unlock()
				}
				return "", "", false
			}

			silenceTimeout := time.Duration(opts.SilenceTimeoutMinutes) * time.Minute
			if !promptActive && now.Sub(lastAudioAt) >= silenceTimeout {
				deadline := now.Add(s.silencePromptDuration)
				s.mu.Lock()
				if s.active == rec {
					rec.promptActive = true
					rec.promptDeadline = deadline
				}
				s.mu.Unlock()
				s.bus.Emit(TopicRecorderSilencePrompt, SilencePromptEvent{
					Active:           true,
					RemainingSeconds: int(s.silencePromptDuration.Seconds()),
					SilenceMinutes:   opts.SilenceTimeoutMinutes,
				})
				return "", "", false
			}

			if promptActive {
				if !now.Before(promptDeadline) {
					return AutoStopReasonSilence, fmt.Sprintf("Recording stopped automatically after %d minutes of silence with no response.", opts.SilenceTimeoutMinutes), true
				}
				remaining := int(promptDeadline.Sub(now).Seconds())
				if remaining < 1 {
					remaining = 1
				}
				s.bus.Emit(TopicRecorderSilencePrompt, SilencePromptEvent{
					Active:           true,
					RemainingSeconds: remaining,
					SilenceMinutes:   opts.SilenceTimeoutMinutes,
				})
			}
		}
	}

	return "", "", false
}

func (s *Service) autoStop(reason AutoStopReason, message string) {
	res, err := s.StopRecording(context.Background())
	if err != nil {
		if !errors.Is(err, ErrNotRecording) {
			s.logger.Error("recorder: auto-stop failed", "reason", reason, "error", err)
		}
		return
	}
	s.logger.Info("recorder: auto-stopped", "reason", reason, "assetPath", res.AssetPath)
	s.bus.Emit(TopicRecorderAutoStopped, AutoStopEvent{
		Reason:  reason,
		Message: message,
		Result:  res,
	})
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

	wasPrompting := active.promptActive
	if active.unsubSleep != nil {
		active.unsubSleep()
	}
	if active.watchdogCancel != nil {
		active.watchdogCancel()
	}
	if active.watchdogDone != nil {
		<-active.watchdogDone
	}

	defer func() {
		s.mu.Lock()
		s.active = nil
		s.mu.Unlock()
		if wasPrompting {
			s.bus.Emit(TopicRecorderSilencePrompt, SilencePromptEvent{Active: false})
		}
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

	outBytes, encErr := EncodeWAVToFLAC(wavBytes)
	if encErr != nil {
		s.logger.Error("recorder: encode flac failed", "assetPath", active.assetPath, "error", encErr)
		return RecordingResult{}, fmt.Errorf("recorder: encode flac: %w", encErr)
	}

	if err := s.fs.WriteFileAtomic(ctx, active.assetPath, outBytes, ports.WriteScopeUser); err != nil {
		s.logger.Error("recorder: write audio failed", "assetPath", active.assetPath, "error", err)
		return RecordingResult{}, fmt.Errorf("recorder: write %s: %w", active.assetPath, err)
	}

	if active.eventPath != "" {
		if err := s.linkAudioInEvent(ctx, active.eventPath, active.assetPath); err != nil {
			s.logger.Error("recorder: link audio in event failed", "assetPath", active.assetPath, "eventPath", active.eventPath, "error", err)
			return RecordingResult{}, fmt.Errorf("recorder: link audio in %s: %w", active.eventPath, err)
		}
	}

	stoppedAt := s.clock.Now()
	totalPaused := active.accumulatedPause
	if active.paused && !active.pausedAt.IsZero() && stoppedAt.After(active.pausedAt) {
		totalPaused += stoppedAt.Sub(active.pausedAt)
	}
	activeDuration := max(0, stoppedAt.Sub(active.startedAt)-totalPaused)
	s.logger.Info("recorder: capture saved",
		"assetPath", active.assetPath,
		"eventPath", active.eventPath,
		"durationMs", activeDuration.Milliseconds(),
		"sampleCount", sampleCount,
		"sizeBytes", len(outBytes),
		"echoCancellation", procOpts.EchoCancellation,
		"residualSuppression", procOpts.ResidualEchoSuppression,
	)

	return RecordingResult{
		AssetPath:   active.assetPath,
		EventPath:   active.eventPath,
		StartedAt:   active.startedAt,
		StoppedAt:   stoppedAt,
		Duration:    activeDuration,
		SampleRate:  active.sampleRate,
		SampleCount: sampleCount,
		SizeBytes:   len(outBytes),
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
		Paused:     s.active.paused,
		AssetPath:  s.active.assetPath,
		EventPath:  s.active.eventPath,
		StartedAt:  s.active.startedAt,
		SampleRate: s.active.sampleRate,
	}
}

func (s *Service) nextAvailableAudioPath(ctx context.Context, startedAt time.Time) (string, error) {
	stamp := startedAt.Format("2006-01-02T15-04-05")
	candidate := fmt.Sprintf("assets/audio/%s.flac", stamp)
	for suffix := 2; suffix <= 100; suffix++ {
		rc, err := s.fs.OpenReader(ctx, candidate)
		if err != nil {
			if errors.Is(err, ports.ErrFileNotFound) {
				return candidate, nil
			}
			return "", fmt.Errorf("recorder: check audio path %s: %w", candidate, err)
		}
		_ = rc.Close()
		candidate = fmt.Sprintf("assets/audio/%s-%d.flac", stamp, suffix)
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
