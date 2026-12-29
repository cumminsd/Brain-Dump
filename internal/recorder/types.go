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
	// TopicRecorderSilencePrompt is emitted when sustained silence triggers or clears a confirmation countdown.
	TopicRecorderSilencePrompt = "recorder:silence_prompt"
	// TopicRecorderAutoStopped is emitted when the watchdog automatically stops a recording.
	TopicRecorderAutoStopped = "recorder:auto_stopped"

	// DefaultSampleRate is the default PCM sample rate (16 kHz) when Deps.SampleRate is unset.
	DefaultSampleRate = 16000
	// DefaultSilenceTimeoutMinutes is the default silence duration before prompting the user.
	DefaultSilenceTimeoutMinutes = 5
	// DefaultMaxDurationMinutes is the default maximum recording duration safety cap (4 hours).
	DefaultMaxDurationMinutes = 240
	// DefaultWatchdogInterval is how frequently the recording watchdog checks health & silence.
	DefaultWatchdogInterval = 5 * time.Second
	// DefaultSilencePromptDuration is how long the "Still recording?" countdown waits before stopping.
	DefaultSilencePromptDuration = 60 * time.Second
	// SilenceAmplitudeThreshold is the 16-bit PCM peak amplitude (~ -40.8 dBFS) below which audio is treated as silence.
	SilenceAmplitudeThreshold int16 = 300
	// MinFreeDiskBytes is the minimum free disk space (250 MiB) required to keep recording.
	MinFreeDiskBytes uint64 = 250 * 1024 * 1024
)

// AutoStopReason identifies why a recording was automatically stopped.
type AutoStopReason string

const (
	AutoStopReasonSilence      AutoStopReason = "silence"
	AutoStopReasonMaxDuration  AutoStopReason = "max_duration"
	AutoStopReasonLowDiskSpace AutoStopReason = "low_disk_space"
	AutoStopReasonSleep        AutoStopReason = "system_sleep"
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

// ActivityMonitor is an optional CaptureSession capability that reports peak
// 16-bit PCM amplitude (0..32767) observed since the previous check.
type ActivityMonitor interface {
	PeakAmplitudeSinceLastCheck() int16
}

// PausableCaptureSession is an optional CaptureSession capability that discards
// incoming PCM frames while paused without tearing down the OS audio streams.
type PausableCaptureSession interface {
	SetPaused(paused bool)
}

// SleepObserver notifies subscribers when the OS is about to enter sleep/suspend.
type SleepObserver interface {
	SubscribeSleep(handler func()) (unsubscribe func())
}

// DiskSpaceChecker returns available free bytes on the Mind's storage volume.
type DiskSpaceChecker func(ctx context.Context) (uint64, error)

// Deps holds all explicit dependencies required by Service.
type Deps struct {
	MindFS                ports.MindFS
	CaptureDriver         AudioCaptureDriver
	Clock                 ports.Clock
	EventBus              ports.WindowEventBus
	SampleRate            int
	Processing            *ProcessingOptions
	DiskSpaceChecker      DiskSpaceChecker
	SleepObserver         SleepObserver
	WatchdogInterval      time.Duration
	SilencePromptDuration time.Duration
	Logger                *slog.Logger
}

// ProcessingOptions controls audio recording preferences including post-capture
// processing and automatic stop safeguards.
type ProcessingOptions struct {
	EchoCancellation        bool `json:"echoCancellation"`
	ResidualEchoSuppression bool `json:"residualEchoSuppression"`
	SilenceTimeoutMinutes   int  `json:"silenceTimeoutMinutes"`
	MaxDurationMinutes      int  `json:"maxDurationMinutes"`
}

// DefaultProcessingOptions returns default audio preferences with echo
// cancellation, residual suppression, 5-minute silence prompt, and 4-hour cap.
func DefaultProcessingOptions() ProcessingOptions {
	return ProcessingOptions{
		EchoCancellation:        true,
		ResidualEchoSuppression: true,
		SilenceTimeoutMinutes:   DefaultSilenceTimeoutMinutes,
		MaxDurationMinutes:      DefaultMaxDurationMinutes,
	}
}

// SilencePromptEvent is emitted on TopicRecorderSilencePrompt while a silence
// confirmation countdown is active or cleared.
type SilencePromptEvent struct {
	Active           bool `json:"active"`
	RemainingSeconds int  `json:"remainingSeconds,omitempty"`
	SilenceMinutes   int  `json:"silenceMinutes,omitempty"`
}

// AutoStopEvent is emitted on TopicRecorderAutoStopped when a recording is
// stopped automatically by a safeguard.
type AutoStopEvent struct {
	Reason  AutoStopReason  `json:"reason"`
	Message string          `json:"message"`
	Result  RecordingResult `json:"result"`
}

// RecordingStatus describes the current state of the recorder service.
type RecordingStatus struct {
	Active     bool      `json:"active"`
	Paused     bool      `json:"paused,omitempty"`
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
