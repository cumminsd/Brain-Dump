package recorder

import (
	"context"
	"errors"
	"fmt"
	"io"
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
	return &Service{
		fs:         deps.MindFS,
		driver:     deps.CaptureDriver,
		clock:      deps.Clock,
		bus:        deps.EventBus,
		sampleRate: sampleRate,
	}, nil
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

	startedAt := s.clock.Now().UTC()
	assetPath := s.nextAvailableAudioPath(ctx, startedAt)

	session, err := s.driver.StartCapture(ctx, s.sampleRate)
	if err != nil {
		return RecordingStatus{}, err
	}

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
			return RecordingResult{}, err
		}
		tmpName := tmpWav.Name()
		defer func() {
			_ = tmpWav.Close()
			_ = os.Remove(tmpName)
		}()
		sampleCount, _, err = sc.StopToWAV(tmpWav, active.sampleRate)
		if err != nil {
			return RecordingResult{}, err
		}
		if _, err := tmpWav.Seek(0, io.SeekStart); err != nil {
			return RecordingResult{}, err
		}
		wavBytes, err = io.ReadAll(tmpWav)
		if err != nil {
			return RecordingResult{}, err
		}
	} else {
		mic, speaker, err := active.session.Stop()
		if err != nil {
			return RecordingResult{}, err
		}
		wavBytes, err = EncodeDualChannelWAV(mic, speaker, active.sampleRate)
		if err != nil {
			return RecordingResult{}, err
		}
		sampleCount = max(len(mic), len(speaker))
	}

	if err := s.fs.WriteFileAtomic(ctx, active.assetPath, wavBytes, ports.WriteScopeUser); err != nil {
		return RecordingResult{}, err
	}

	if active.eventPath != "" {
		if err := s.linkAudioInEvent(ctx, active.eventPath, active.assetPath); err != nil {
			return RecordingResult{}, err
		}
	}

	stoppedAt := s.clock.Now().UTC()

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

func (s *Service) nextAvailableAudioPath(ctx context.Context, startedAt time.Time) string {
	stamp := startedAt.Format("2006-01-02T15-04-05")
	candidate := fmt.Sprintf("assets/audio/%s.wav", stamp)
	for suffix := 2; suffix <= 100; suffix++ {
		rc, err := s.fs.OpenReader(ctx, candidate)
		if err != nil {
			return candidate
		}
		_ = rc.Close()
		candidate = fmt.Sprintf("assets/audio/%s-%d.wav", stamp, suffix)
	}
	return candidate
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
	audioLine := fmt.Sprintf(`audio: "[[%s]]"`, assetPath)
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

	fmLines := lines[:endIdx:endIdx]
	replaced := false
	for i, line := range fmLines {
		if strings.HasPrefix(strings.TrimSpace(line), "audio:") {
			fmLines[i] = audioLine
			replaced = true
			break
		}
	}
	if !replaced {
		fmLines = append(fmLines, audioLine)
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
