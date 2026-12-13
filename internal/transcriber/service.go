package transcriber

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
	logger      *slog.Logger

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
		logger:      slog.Default(),
		fileLocks:   make(map[string]*sync.Mutex),
	}, nil
}

// SetLogger overrides the logger used for transcription diagnostics.
func (s *Service) SetLogger(logger *slog.Logger) {
	if logger == nil {
		logger = slog.Default()
	}
	s.logger = logger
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

	result, err := s.transcribeAudioWithDiarization(ctx, path.Base(cleanAudio), audioBytes)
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
			if seg.Speaker != "" {
				b.WriteString(fmt.Sprintf("- **[%s] %s:** %s\n", formatMMSS(seg.StartSec), seg.Speaker, text))
			} else {
				b.WriteString(fmt.Sprintf("- **[%s]** %s\n", formatMMSS(seg.StartSec), text))
			}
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

func (s *Service) transcribeAudioWithDiarization(ctx context.Context, filename string, audioBytes []byte) (TranscriptResult, error) {
	split := splitDualChannelWAV(audioBytes)
	if !split.isStereo || (!split.micActive && !split.spkActive) {
		return s.transcriber.Transcribe(ctx, filename, audioBytes)
	}

	var micSegs, spkSegs []Segment
	var textParts []string
	var provider, model string

	if split.micActive {
		res, err := s.transcriber.Transcribe(ctx, "mic-"+filename, split.micWAV)
		if err != nil {
			return TranscriptResult{}, err
		}
		provider, model = res.Provider, res.Model
		if len(res.Segments) > 0 {
			for _, seg := range res.Segments {
				if strings.TrimSpace(seg.Text) == "" {
					continue
				}
				seg.Speaker = "Me"
				micSegs = append(micSegs, seg)
				textParts = append(textParts, strings.TrimSpace(seg.Text))
			}
		} else if t := strings.TrimSpace(res.Text); t != "" {
			micSegs = append(micSegs, Segment{StartSec: 0, Text: t, Speaker: "Me"})
			textParts = append(textParts, t)
		}
	}

	if split.spkActive {
		res, err := s.transcriber.Transcribe(ctx, "speaker-"+filename, split.speakerWAV)
		if err != nil {
			return TranscriptResult{}, err
		}
		if provider == "" {
			provider, model = res.Provider, res.Model
		}
		if len(res.Segments) > 0 {
			spkSegs = diarizeSpeakerSegments(res.Segments, split.speakerPCM, split.sampleRate)
			for _, seg := range spkSegs {
				if t := strings.TrimSpace(seg.Text); t != "" {
					textParts = append(textParts, t)
				}
			}
		} else if t := strings.TrimSpace(res.Text); t != "" {
			spkSegs = []Segment{{StartSec: 0, Text: t, Speaker: "Speaker 1"}}
			textParts = append(textParts, t)
		}
	}

	return TranscriptResult{
		Text:     strings.Join(textParts, " "),
		Segments: mergeTranscriptSegments(micSegs, spkSegs),
		Provider: provider,
		Model:    model,
	}, nil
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
