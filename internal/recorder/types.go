// Package recorder implements Brain Dump's cross-platform dual-channel
// (microphone + system speaker loopback) audio capture service and WAV encoder.
package recorder

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/darin/braindump/internal/ports"
)

const (
	// TopicRecorderStatus is emitted on WindowEventBus when recording state changes.
	TopicRecorderStatus = "recorder:status"

	// DefaultSampleRate is the default PCM sample rate (16 kHz) when Deps.SampleRate is unset.
	DefaultSampleRate = 16000
)

var (
	// ErrNilMindFS indicates a missing MindFS dependency at construction.
	ErrNilMindFS = errors.New("recorder: MindFS dependency is required")
	// ErrNilCaptureDriver indicates a missing AudioCaptureDriver dependency at construction.
	ErrNilCaptureDriver = errors.New("recorder: AudioCaptureDriver dependency is required")
	// ErrNilClock indicates a missing Clock dependency at construction.
	ErrNilClock = errors.New("recorder: Clock dependency is required")
	// ErrNilEventBus indicates a missing WindowEventBus dependency at construction.
	ErrNilEventBus = errors.New("recorder: WindowEventBus dependency is required")
	// ErrRecordingActive indicates StartRecording was called while a recording is already running.
	ErrRecordingActive = errors.New("recorder: recording is already active")
	// ErrNotRecording indicates StopRecording was called when no recording is active.
	ErrNotRecording = errors.New("recorder: no active recording")
	// ErrInvalidSampleRate indicates a non-positive sample rate was supplied.
	ErrInvalidSampleRate = errors.New("recorder: sample rate must be positive")
	// ErrInvalidEventPath indicates a supplied event path is not a markdown file inside events/.
	ErrInvalidEventPath = errors.New("recorder: event path must be a markdown file inside events/")
	// ErrCaptureUnavailable indicates OS audio capture tools are unavailable on this host.
	ErrCaptureUnavailable = errors.New("recorder: audio capture unavailable")
)

// CaptureSession represents an active dual-channel audio capture stream.
type CaptureSession interface {
	Stop() (mic []int16, speaker []int16, err error)
}

// StreamingCaptureSession is an optional CaptureSession capability that
// stream-interleaves dual-channel PCM directly into a WAV WriteSeeker without
// buffering full raw streams in RAM.
type StreamingCaptureSession interface {
	StopToWAV(dst io.WriteSeeker, sampleRate int) (sampleCount int, sizeBytes int, err error)
}

// AudioCaptureDriver starts OS-level dual-channel audio capture sessions.
type AudioCaptureDriver interface {
	StartCapture(ctx context.Context, sampleRate int) (CaptureSession, error)
}

// Deps holds all explicit dependencies required by Service.
type Deps struct {
	MindFS        ports.MindFS
	CaptureDriver AudioCaptureDriver
	Clock         ports.Clock
	EventBus      ports.WindowEventBus
	SampleRate    int
	Processing    *ProcessingOptions
	Logger        *slog.Logger
}

// ProcessingOptions controls optional post-capture audio processing such as
// acoustic echo cancellation and residual echo suppression.
type ProcessingOptions struct {
	EchoCancellation        bool `json:"echoCancellation"`
	ResidualEchoSuppression bool `json:"residualEchoSuppression"`
}

// DefaultProcessingOptions returns default audio processing preferences with
// both acoustic echo cancellation and residual echo suppression enabled.
func DefaultProcessingOptions() ProcessingOptions {
	return ProcessingOptions{
		EchoCancellation:        true,
		ResidualEchoSuppression: true,
	}
}

// RecordingStatus describes the current state of the recorder service.
type RecordingStatus struct {
	Active     bool      `json:"active"`
	AssetPath  string    `json:"assetPath,omitempty"`
	EventPath  string    `json:"eventPath,omitempty"`
	StartedAt  time.Time `json:"startedAt,omitempty"`
	SampleRate int       `json:"sampleRate,omitempty"`
}

// RecordingResult summarizes a completed recording persisted to the Mind.
type RecordingResult struct {
	AssetPath   string        `json:"assetPath"`
	EventPath   string        `json:"eventPath,omitempty"`
	StartedAt   time.Time     `json:"startedAt"`
	StoppedAt   time.Time     `json:"stoppedAt"`
	Duration    time.Duration `json:"duration"`
	SampleRate  int           `json:"sampleRate"`
	SampleCount int           `json:"sampleCount"`
	SizeBytes   int           `json:"sizeBytes"`
}
