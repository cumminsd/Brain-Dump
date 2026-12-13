package transcriber

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

const (
	// TopicTranscriptStarted is emitted on ports.WindowEventBus when transcription begins.
	TopicTranscriptStarted = "transcriber.started"
	// TopicTranscriptCompleted is emitted on ports.WindowEventBus after a transcript is appended.
	TopicTranscriptCompleted = "transcriber.completed"
	// TopicTranscriptFailed is emitted on ports.WindowEventBus when transcription or persistence fails.
	TopicTranscriptFailed = "transcriber.failed"

	// ProviderLocalWhisper identifies the offline whisper.cpp / whisper-cli adapter.
	ProviderLocalWhisper = "local-whisper"
	// ProviderOpenAI identifies the OpenAI Whisper STT API provider.
	ProviderOpenAI = "openai"
	// ProviderDeepgram identifies the Deepgram STT API provider.
	ProviderDeepgram = "deepgram"
	// ProviderGemini identifies the Google Gemini STT API provider.
	ProviderGemini = "gemini"
)

var (
	ErrNilMindFS           = errors.New("transcriber: MindFS dependency is required")
	ErrNilTranscriber      = errors.New("transcriber: Transcriber dependency is required")
	ErrNilClock            = errors.New("transcriber: Clock dependency is required")
	ErrNilEventBus         = errors.New("transcriber: WindowEventBus dependency is required")
	ErrNilCommandRunner    = errors.New("transcriber: CommandRunner dependency is required")
	ErrNilHTTPDoer         = errors.New("transcriber: HTTPDoer dependency is required")
	ErrNilSecretStore      = errors.New("transcriber: SecretStore dependency is required")
	ErrEmptyAudio          = errors.New("transcriber: audio bytes cannot be empty")
	ErrInvalidConfig       = errors.New("transcriber: invalid configuration")
	ErrInvalidEventPath    = errors.New("transcriber: event path must be a markdown file inside events/")
	ErrUnsupportedProvider = errors.New("transcriber: unsupported cloud STT provider")
	ErrTranscriptionFailed = errors.New("transcriber: transcription failed")
)

// Segment represents a timestamped portion of a transcript.
type Segment struct {
	StartSec float64 `json:"startSec"`
	EndSec   float64 `json:"endSec"`
	Text     string  `json:"text"`
	Speaker  string  `json:"speaker,omitempty"`
}

// TranscriptResult holds the full transcript, optional timestamped segments, and provenance.
type TranscriptResult struct {
	Text     string    `json:"text"`
	Segments []Segment `json:"segments,omitempty"`
	Provider string    `json:"provider"`
	Model    string    `json:"model"`
}

// Transcriber converts raw audio bytes into a structured transcript.
type Transcriber interface {
	Transcribe(ctx context.Context, filename string, audioBytes []byte) (TranscriptResult, error)
}

// CommandRunner executes an external CLI process and returns its stdout output.
type CommandRunner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

const (
	defaultCommandTimeout = 10 * time.Minute
	maxCommandStderrBytes = 16 << 10
)

// ExecCommandRunner is the production CommandRunner backed by os/exec.
type ExecCommandRunner struct{}

// Run executes the command with context cancellation (and a default timeout if none is set),
// returning stdout or an error containing bounded stderr output.
func (ExecCommandRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultCommandTimeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &limitedWriter{buf: &stderr, limit: maxCommandStderrBytes}
	if err := cmd.Run(); err != nil {
		errText := strings.TrimSpace(stderr.String())
		if errText != "" {
			return nil, fmt.Errorf("%w: %s", err, errText)
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

type limitedWriter struct {
	buf   *bytes.Buffer
	limit int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if w.limit > 0 && w.buf.Len() < w.limit {
		n := min(len(p), w.limit-w.buf.Len())
		_, _ = w.buf.Write(p[:n])
	}
	return len(p), nil
}

var _ io.Writer = (*limitedWriter)(nil)

// HTTPDoer is the subset of *http.Client required by cloud STT adapters.
type HTTPDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

// TranscriptEvent is broadcast on ports.WindowEventBus for transcription lifecycle updates.
type TranscriptEvent struct {
	AudioRelPath string `json:"audioRelPath"`
	EventRelPath string `json:"eventRelPath"`
	Provider     string `json:"provider,omitempty"`
	Model        string `json:"model,omitempty"`
	SegmentCount int    `json:"segmentCount,omitempty"`
	Error        string `json:"error,omitempty"`
}
