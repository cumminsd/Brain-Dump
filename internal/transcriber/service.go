package transcriber

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path"
	"strings"
	"sync"

	"github.com/darin/braindump/internal/ports"
)

// Service orchestrates audio transcription and atomic appending into guarded Event files.
type Service struct {
	fs          ports.MindFS
	transcriber Transcriber
	clock       ports.Clock
	bus         ports.WindowEventBus

	mu        sync.Mutex
	fileLocks map[string]*sync.Mutex
}

// NewService constructs a Transcriber Service with required dependencies (fail-fast).
func NewService(fs ports.MindFS, t Transcriber, clock ports.Clock, bus ports.WindowEventBus) (*Service, error) {
	if fs == nil {
		return nil, ErrNilMindFS
	}
	if t == nil {
		return nil, ErrNilTranscriber
	}
	if clock == nil {
		return nil, ErrNilClock
	}
	if bus == nil {
		return nil, ErrNilEventBus
	}
	return &Service{
		fs:          fs,
		transcriber: t,
		clock:       clock,
		bus:         bus,
		fileLocks:   make(map[string]*sync.Mutex),
	}, nil
}

func (s *Service) lockForPath(cleanPath string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.fileLocks[cleanPath]
	if !ok {
		m = &sync.Mutex{}
		s.fileLocks[cleanPath] = m
	}
	return m
}

// TranscribeAndAppend reads audioRelPath from MindFS, transcribes it, formats a ## Transcript
// section with [MM:SS] timestamps, and atomically appends it to eventRelPath.
func (s *Service) TranscribeAndAppend(ctx context.Context, audioRelPath, eventRelPath string) (TranscriptResult, error) {
	cleanAudio, err := ports.NormalizeMindPath(audioRelPath, ports.WriteScopeUser, false)
	if err != nil {
		return TranscriptResult{}, err
	}
	cleanEvent, err := ports.NormalizeEventPath(eventRelPath)
	if err != nil {
		if errors.Is(err, ports.ErrProtectedEventsDir) {
			return TranscriptResult{}, fmt.Errorf("%w: %q", ErrInvalidEventPath, eventRelPath)
		}
		return TranscriptResult{}, err
	}

	s.bus.Emit(TopicTranscriptStarted, TranscriptEvent{
		AudioRelPath: cleanAudio,
		EventRelPath: cleanEvent,
	})

	audioBytes, err := s.fs.ReadFile(ctx, cleanAudio)
	if err != nil {
		s.emitFailure(cleanAudio, cleanEvent, err)
		return TranscriptResult{}, err
	}

	result, err := s.transcriber.Transcribe(ctx, path.Base(cleanAudio), audioBytes)
	if err != nil {
		s.emitFailure(cleanAudio, cleanEvent, err)
		return TranscriptResult{}, err
	}

	section := formatTranscriptSection(result)

	lock := s.lockForPath(cleanEvent)
	lock.Lock()
	defer lock.Unlock()

	existing, err := s.fs.ReadFile(ctx, cleanEvent)
	if err != nil {
		s.emitFailure(cleanAudio, cleanEvent, err)
		return TranscriptResult{}, err
	}

	updated := appendSection(string(existing), section)
	if err := s.fs.WriteFileAtomic(ctx, cleanEvent, []byte(updated), ports.WriteScopeEventEngine); err != nil {
		s.emitFailure(cleanAudio, cleanEvent, err)
		return TranscriptResult{}, err
	}

	s.bus.Emit(TopicTranscriptCompleted, TranscriptEvent{
		AudioRelPath: cleanAudio,
		EventRelPath: cleanEvent,
		Provider:     result.Provider,
		Model:        result.Model,
		SegmentCount: len(result.Segments),
	})

	return result, nil
}

func (s *Service) emitFailure(audioRelPath, eventRelPath string, err error) {
	s.bus.Emit(TopicTranscriptFailed, TranscriptEvent{
		AudioRelPath: audioRelPath,
		EventRelPath: eventRelPath,
		Error:        err.Error(),
	})
}

func formatTranscriptSection(result TranscriptResult) string {
	var b strings.Builder
	b.WriteString("## Transcript\n\n")

	if len(result.Segments) > 0 {
		for _, seg := range result.Segments {
			text := strings.TrimSpace(seg.Text)
			if text == "" {
				continue
			}
			b.WriteString(fmt.Sprintf("- **[%s]** %s\n", formatMMSS(seg.StartSec), text))
		}
		return b.String()
	}

	text := strings.TrimSpace(result.Text)
	if text != "" {
		b.WriteString(text)
		b.WriteByte('\n')
	}
	return b.String()
}

func formatMMSS(sec float64) string {
	if sec < 0 || math.IsNaN(sec) || math.IsInf(sec, 0) {
		sec = 0
	}
	total := int(math.Floor(sec))
	mins := total / 60
	secs := total % 60
	return fmt.Sprintf("%02d:%02d", mins, secs)
}

func appendSection(existing, section string) string {
	trimmed := strings.TrimRight(existing, " \t\r\n")
	if trimmed == "" {
		return section
	}
	return trimmed + "\n\n" + section
}
