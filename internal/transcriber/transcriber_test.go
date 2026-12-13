package transcriber_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/transcriber"
)

type fakeCommandRunner struct {
	mu          sync.Mutex
	calls       []commandCall
	output      []byte
	err         error
	sawTempFile bool
	tempPath    string
}

type commandCall struct {
	name string
	args []string
}

func (f *fakeCommandRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make([]string, len(args))
	copy(cp, args)
	f.calls = append(f.calls, commandCall{name: name, args: cp})

	for i := 0; i < len(args)-1; i++ {
		if args[i] == "-f" {
			f.tempPath = args[i+1]
			if _, err := os.Stat(f.tempPath); err == nil {
				f.sawTempFile = true
			}
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	return f.output, nil
}

type fakeHTTPDoer struct {
	mu      sync.Mutex
	reqs    []*http.Request
	bodies  [][]byte
	handler func(req *http.Request, body []byte) (*http.Response, error)
}

func (f *fakeHTTPDoer) Do(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		var err error
		body, err = io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
	}
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	f.bodies = append(f.bodies, body)
	f.mu.Unlock()

	return f.handler(req, body)
}

type fakeTranscriber struct {
	result transcriber.TranscriptResult
	err    error
	calls  int
}

func (f *fakeTranscriber) Transcribe(_ context.Context, _ string, _ []byte) (transcriber.TranscriptResult, error) {
	f.calls++
	if f.err != nil {
		return transcriber.TranscriptResult{}, f.err
	}
	return f.result, nil
}

func createDummyFiles(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "whisper-cli")
	model := filepath.Join(dir, "ggml-base.en.bin")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write dummy binary: %v", err)
	}
	if err := os.WriteFile(model, []byte("model-bytes"), 0o600); err != nil {
		t.Fatalf("write dummy model: %v", err)
	}
	return bin, model
}

func TestLocalWhisperAdapter_FailFastValidation(t *testing.T) {
	bin, model := createDummyFiles(t)
	runner := &fakeCommandRunner{}

	cases := []struct {
		name   string
		cfg    transcriber.LocalWhisperConfig
		runner transcriber.CommandRunner
		want   error
	}{
		{
			name:   "nil runner",
			cfg:    transcriber.LocalWhisperConfig{BinaryPath: bin, ModelPath: model},
			runner: nil,
			want:   transcriber.ErrNilCommandRunner,
		},
		{
			name:   "empty binaryPath",
			cfg:    transcriber.LocalWhisperConfig{BinaryPath: "  ", ModelPath: model},
			runner: runner,
			want:   transcriber.ErrInvalidConfig,
		},
		{
			name:   "missing binaryPath",
			cfg:    transcriber.LocalWhisperConfig{BinaryPath: filepath.Join(t.TempDir(), "missing-bin"), ModelPath: model},
			runner: runner,
			want:   transcriber.ErrInvalidConfig,
		},
		{
			name:   "empty modelPath",
			cfg:    transcriber.LocalWhisperConfig{BinaryPath: bin, ModelPath: ""},
			runner: runner,
			want:   transcriber.ErrInvalidConfig,
		},
		{
			name:   "missing modelPath",
			cfg:    transcriber.LocalWhisperConfig{BinaryPath: bin, ModelPath: filepath.Join(t.TempDir(), "missing.bin")},
			runner: runner,
			want:   transcriber.ErrInvalidConfig,
		},
		{
			name:   "directory as modelPath",
			cfg:    transcriber.LocalWhisperConfig{BinaryPath: bin, ModelPath: t.TempDir()},
			runner: runner,
			want:   transcriber.ErrInvalidConfig,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := transcriber.NewLocalWhisperAdapter(tc.cfg, tc.runner)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got err %v, want %v", err, tc.want)
			}
		})
	}
}

func TestLocalWhisperAdapter_TranscribeAndCleanup(t *testing.T) {
	bin, model := createDummyFiles(t)
	runner := &fakeCommandRunner{
		output: []byte("[00:00:00.000 --> 00:00:04.500]   Hello world.\n[00:00:04.500 --> 00:01:05.250]   Phase six test.\n"),
	}

	adapter, err := transcriber.NewLocalWhisperAdapter(transcriber.LocalWhisperConfig{
		BinaryPath: bin,
		ModelPath:  model,
		Language:   "en",
	}, runner)
	if err != nil {
		t.Fatalf("NewLocalWhisperAdapter: %v", err)
	}

	// Empty audio fails fast.
	if _, err := adapter.Transcribe(context.Background(), "meeting.wav", nil); !errors.Is(err, transcriber.ErrEmptyAudio) {
		t.Fatalf("empty audio got %v, want ErrEmptyAudio", err)
	}

	res, err := adapter.Transcribe(context.Background(), "meeting.wav", []byte("RIFF-audio"))
	if err != nil {
		t.Fatalf("Transcribe: %v", err)
	}

	if !runner.sawTempFile {
		t.Fatal("expected temp audio file to exist while command runner executed")
	}
	if _, err := os.Stat(runner.tempPath); !os.IsNotExist(err) {
		t.Fatalf("expected temp audio file %q to be cleaned up, stat err=%v", runner.tempPath, err)
	}

	if res.Provider != transcriber.ProviderLocalWhisper {
		t.Fatalf("got provider %q, want %q", res.Provider, transcriber.ProviderLocalWhisper)
	}
	if res.Model != "ggml-base.en.bin" {
		t.Fatalf("got model %q, want %q", res.Model, "ggml-base.en.bin")
	}
	if len(res.Segments) != 2 {
		t.Fatalf("got %d segments, want 2", len(res.Segments))
	}
	if res.Segments[0].StartSec != 0 || res.Segments[0].EndSec != 4.5 || res.Segments[0].Text != "Hello world." {
		t.Fatalf("unexpected segment 0: %+v", res.Segments[0])
	}
	if res.Segments[1].StartSec != 4.5 || res.Segments[1].EndSec != 65.25 || res.Segments[1].Text != "Phase six test." {
		t.Fatalf("unexpected segment 1: %+v", res.Segments[1])
	}
	if res.Text != "Hello world. Phase six test." {
		t.Fatalf("got text %q", res.Text)
	}
}

func TestLocalWhisperAdapter_JSONOutputAndRunnerErrorCleanup(t *testing.T) {
	bin, model := createDummyFiles(t)
	runner := &fakeCommandRunner{
		output: []byte(`{"transcription":[{"timestamps":{"from":"00:00:01,000","to":"00:00:03,500"},"text":" JSON line."}]}`),
	}
	adapter, err := transcriber.NewLocalWhisperAdapter(transcriber.LocalWhisperConfig{
		BinaryPath: bin,
		ModelPath:  model,
	}, runner)
	if err != nil {
		t.Fatalf("NewLocalWhisperAdapter: %v", err)
	}

	res, err := adapter.Transcribe(context.Background(), "clip.ogg", []byte("ogg-bytes"))
	if err != nil {
		t.Fatalf("Transcribe JSON: %v", err)
	}
	if len(res.Segments) != 1 || res.Segments[0].StartSec != 1.0 || res.Segments[0].EndSec != 3.5 || res.Segments[0].Text != "JSON line." {
		t.Fatalf("unexpected JSON segments: %+v", res.Segments)
	}

	// Runner error still cleans up temp file.
	errRunner := &fakeCommandRunner{err: errors.New("exit status 1")}
	errAdapter, err := transcriber.NewLocalWhisperAdapter(transcriber.LocalWhisperConfig{
		BinaryPath: bin,
		ModelPath:  model,
	}, errRunner)
	if err != nil {
		t.Fatalf("NewLocalWhisperAdapter: %v", err)
	}
	_, err = errAdapter.Transcribe(context.Background(), "clip.wav", []byte("wav-bytes"))
	if !errors.Is(err, transcriber.ErrTranscriptionFailed) {
		t.Fatalf("got err %v, want ErrTranscriptionFailed", err)
	}
	if _, statErr := os.Stat(errRunner.tempPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected temp file %q to be cleaned up on error", errRunner.tempPath)
	}
}

func TestCloudSTTAdapter_ValidationAndMissingSecret(t *testing.T) {
	secrets := testkit.NewFakeSecretStore(nil)
	doer := &fakeHTTPDoer{}

	if _, err := transcriber.NewCloudSTTAdapter(transcriber.CloudSTTConfig{Provider: "unknown"}, secrets, doer); !errors.Is(err, transcriber.ErrUnsupportedProvider) {
		t.Fatalf("unknown provider got %v, want ErrUnsupportedProvider", err)
	}
	if _, err := transcriber.NewCloudSTTAdapter(transcriber.CloudSTTConfig{Provider: "openai"}, nil, doer); !errors.Is(err, transcriber.ErrNilSecretStore) {
		t.Fatalf("nil secrets got %v, want ErrNilSecretStore", err)
	}
	if _, err := transcriber.NewCloudSTTAdapter(transcriber.CloudSTTConfig{Provider: "openai"}, secrets, nil); !errors.Is(err, transcriber.ErrNilHTTPDoer) {
		t.Fatalf("nil doer got %v, want ErrNilHTTPDoer", err)
	}

	adapter, err := transcriber.NewCloudSTTAdapter(transcriber.CloudSTTConfig{Provider: "openai"}, secrets, doer)
	if err != nil {
		t.Fatalf("NewCloudSTTAdapter: %v", err)
	}

	_, err = adapter.Transcribe(context.Background(), "audio.wav", []byte("wav"))
	if !errors.Is(err, ports.ErrSecretNotFound) {
		t.Fatalf("missing secret got %v, want ports.ErrSecretNotFound", err)
	}
}

func TestCloudSTTAdapter_Providers(t *testing.T) {
	t.Run("openai multipart", func(t *testing.T) {
		secrets := testkit.NewFakeSecretStore(map[string]string{
			"stt.openai.api_key": "sk-test-openai",
		})
		doer := &fakeHTTPDoer{
			handler: func(req *http.Request, body []byte) (*http.Response, error) {
				if req.Header.Get("Authorization") != "Bearer sk-test-openai" {
					t.Fatalf("unexpected auth header: %q", req.Header.Get("Authorization"))
				}
				_, params, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
				if err != nil {
					t.Fatalf("parse content-type: %v", err)
				}
				mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
				parts := map[string]string{}
				for {
					p, err := mr.NextPart()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatalf("next part: %v", err)
					}
					b, _ := io.ReadAll(p)
					parts[p.FormName()] = string(b)
				}
				if parts["file"] != "audio-data" || parts["model"] != "whisper-1" || parts["response_format"] != "verbose_json" {
					t.Fatalf("unexpected multipart fields: %+v", parts)
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body: io.NopCloser(strings.NewReader(`{
						"text": "Hello from OpenAI.",
						"segments": [{"start": 0.0, "end": 2.2, "text": " Hello from OpenAI."}]
					}`)),
				}, nil
			},
		}

		adapter, err := transcriber.NewCloudSTTAdapter(transcriber.CloudSTTConfig{Provider: "openai"}, secrets, doer)
		if err != nil {
			t.Fatalf("NewCloudSTTAdapter: %v", err)
		}
		res, err := adapter.Transcribe(context.Background(), "call.wav", []byte("audio-data"))
		if err != nil {
			t.Fatalf("Transcribe: %v", err)
		}
		if res.Provider != "openai" || res.Model != "whisper-1" || res.Text != "Hello from OpenAI." || len(res.Segments) != 1 {
			t.Fatalf("unexpected result: %+v", res)
		}
	})

	t.Run("deepgram binary", func(t *testing.T) {
		secrets := testkit.NewFakeSecretStore(map[string]string{
			"stt.deepgram.api_key": "dg-secret",
		})
		doer := &fakeHTTPDoer{
			handler: func(req *http.Request, body []byte) (*http.Response, error) {
				if req.Header.Get("Authorization") != "Token dg-secret" {
					t.Fatalf("unexpected auth header: %q", req.Header.Get("Authorization"))
				}
				if string(body) != "mp3-bytes" {
					t.Fatalf("unexpected body: %q", string(body))
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body: io.NopCloser(strings.NewReader(`{
						"results": {
							"channels": [{"alternatives": [{"transcript": "Deepgram works."}]}],
							"utterances": [{"start": 1.0, "end": 3.0, "transcript": "Deepgram works."}]
						}
					}`)),
				}, nil
			},
		}

		adapter, err := transcriber.NewCloudSTTAdapter(transcriber.CloudSTTConfig{Provider: "deepgram"}, secrets, doer)
		if err != nil {
			t.Fatalf("NewCloudSTTAdapter: %v", err)
		}
		res, err := adapter.Transcribe(context.Background(), "call.mp3", []byte("mp3-bytes"))
		if err != nil {
			t.Fatalf("Transcribe: %v", err)
		}
		if res.Provider != "deepgram" || res.Model != "nova-2" || res.Text != "Deepgram works." || len(res.Segments) != 1 {
			t.Fatalf("unexpected result: %+v", res)
		}
	})

	t.Run("gemini json", func(t *testing.T) {
		secrets := testkit.NewFakeSecretStore(map[string]string{
			"stt.gemini.api_key": "gm-secret",
		})
		doer := &fakeHTTPDoer{
			handler: func(req *http.Request, body []byte) (*http.Response, error) {
				if req.Header.Get("x-goog-api-key") != "gm-secret" {
					t.Fatalf("unexpected api key header: %q", req.Header.Get("x-goog-api-key"))
				}
				if !strings.Contains(req.URL.Path, "/models/gemini-3.5-flash-lite:generateContent") {
					t.Fatalf("expected default gemini-3.5-flash-lite model in URL, got %q", req.URL.Path)
				}
				if !strings.Contains(string(body), `"inlineData"`) {
					t.Fatalf("expected inlineData in Gemini payload: %s", string(body))
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body: io.NopCloser(strings.NewReader(`{
						"candidates": [{"content": {"parts": [{"text": "Gemini transcript."}]}}]
					}`)),
				}, nil
			},
		}

		adapter, err := transcriber.NewCloudSTTAdapter(transcriber.CloudSTTConfig{Provider: "gemini"}, secrets, doer)
		if err != nil {
			t.Fatalf("NewCloudSTTAdapter: %v", err)
		}
		res, err := adapter.Transcribe(context.Background(), "call.wav", []byte("wav-bytes"))
		if err != nil {
			t.Fatalf("Transcribe: %v", err)
		}
		if res.Provider != "gemini" || res.Text != "Gemini transcript." {
			t.Fatalf("unexpected result: %+v", res)
		}
	})

	t.Run("non-2xx returns error", func(t *testing.T) {
		secrets := testkit.NewFakeSecretStore(map[string]string{"stt.openai.api_key": "sk-test"})
		doer := &fakeHTTPDoer{
			handler: func(_ *http.Request, _ []byte) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusUnauthorized,
					Body:       io.NopCloser(strings.NewReader(`{"error":"invalid key"}`)),
				}, nil
			},
		}
		adapter, err := transcriber.NewCloudSTTAdapter(transcriber.CloudSTTConfig{Provider: "openai"}, secrets, doer)
		if err != nil {
			t.Fatalf("NewCloudSTTAdapter: %v", err)
		}
		if _, err := adapter.Transcribe(context.Background(), "call.wav", []byte("wav")); !errors.Is(err, transcriber.ErrTranscriptionFailed) {
			t.Fatalf("got err %v, want ErrTranscriptionFailed", err)
		}
	})
}

func TestService_NewServiceFailFast(t *testing.T) {
	fs := testkit.NewInMemoryMindFS()
	tr := &fakeTranscriber{}
	clk := testkit.NewFixedClock(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	if _, err := transcriber.NewService(nil, tr, clk, bus); !errors.Is(err, transcriber.ErrNilMindFS) {
		t.Fatalf("nil fs: got %v", err)
	}
	if _, err := transcriber.NewService(fs, nil, clk, bus); !errors.Is(err, transcriber.ErrNilTranscriber) {
		t.Fatalf("nil transcriber: got %v", err)
	}
	if _, err := transcriber.NewService(fs, tr, nil, bus); !errors.Is(err, transcriber.ErrNilClock) {
		t.Fatalf("nil clock: got %v", err)
	}
	if _, err := transcriber.NewService(fs, tr, clk, nil); !errors.Is(err, transcriber.ErrNilEventBus) {
		t.Fatalf("nil bus: got %v", err)
	}
}

func TestService_TranscribeAndAppend(t *testing.T) {
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clk)
	bus := testkit.NewInMemoryEventBus()

	audioPath := "assets/audio/2026-11-29T10-00-00.wav"
	eventPath := "events/2026-11-29T10-00-00.md"

	if err := fs.WriteFileAtomic(ctx, audioPath, []byte("audio-payload"), ports.WriteScopeUser); err != nil {
		t.Fatalf("seed audio: %v", err)
	}
	if err := fs.WriteFileAtomic(ctx, eventPath, []byte("---\ntitle: Weekly Sync\n---\n\nNotes here.\n"), ports.WriteScopeEventEngine); err != nil {
		t.Fatalf("seed event: %v", err)
	}

	var started, completed int
	unsubStart := bus.Subscribe(transcriber.TopicTranscriptStarted, func(_ any) { started++ })
	defer unsubStart()
	unsubDone := bus.Subscribe(transcriber.TopicTranscriptCompleted, func(_ any) { completed++ })
	defer unsubDone()

	tr := &fakeTranscriber{
		result: transcriber.TranscriptResult{
			Provider: transcriber.ProviderLocalWhisper,
			Model:    "ggml-base.en.bin",
			Text:     "Hello team. Let's ship phase six.",
			Segments: []transcriber.Segment{
				{StartSec: 0, EndSec: 5, Text: "Hello team."},
				{StartSec: 75, EndSec: 82, Text: "Let's ship phase six."},
			},
		},
	}

	svc, err := transcriber.NewService(fs, tr, clk, bus)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	res, err := svc.TranscribeAndAppend(ctx, audioPath, eventPath)
	if err != nil {
		t.Fatalf("TranscribeAndAppend: %v", err)
	}
	if res.Provider != transcriber.ProviderLocalWhisper || len(res.Segments) != 2 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if started != 1 || completed != 1 {
		t.Fatalf("expected started=1, completed=1, got %d, %d", started, completed)
	}

	raw, err := fs.ReadFile(ctx, eventPath)
	if err != nil {
		t.Fatalf("read event: %v", err)
	}
	got := string(raw)
	wantSuffix := "## Transcript\n\n- **[00:00]** Hello team.\n- **[01:15]** Let's ship phase six.\n"
	if !strings.HasSuffix(got, wantSuffix) {
		t.Fatalf("event markdown did not end with expected transcript:\n%s", got)
	}
	if !strings.Contains(got, "Notes here.") {
		t.Fatalf("existing event content lost:\n%s", got)
	}
}

func TestService_TranscribeAndAppend_TextOnlyAndErrors(t *testing.T) {
	ctx := context.Background()
	clk := testkit.NewFixedClock(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clk)
	bus := testkit.NewInMemoryEventBus()

	audioPath := "assets/audio/clip.wav"
	eventPath := "events/2026-11-29T11-00-00.md"
	_ = fs.WriteFileAtomic(ctx, audioPath, []byte("audio"), ports.WriteScopeUser)
	_ = fs.WriteFileAtomic(ctx, eventPath, []byte("# Standup\n"), ports.WriteScopeEventEngine)

	tr := &fakeTranscriber{
		result: transcriber.TranscriptResult{
			Provider: transcriber.ProviderGemini,
			Model:    "gemini-2.5-flash",
			Text:     "Quick standup summary.",
		},
	}
	svc, err := transcriber.NewService(fs, tr, clk, bus)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	if _, err := svc.TranscribeAndAppend(ctx, audioPath, eventPath); err != nil {
		t.Fatalf("TranscribeAndAppend text-only: %v", err)
	}
	raw, _ := fs.ReadFile(ctx, eventPath)
	if !strings.Contains(string(raw), "## Transcript\n\nQuick standup summary.\n") {
		t.Fatalf("unexpected text-only transcript:\n%s", string(raw))
	}

	// Guarded events/ validation: reject non-event path.
	if _, err := svc.TranscribeAndAppend(ctx, audioPath, "notes/regular.md"); !errors.Is(err, transcriber.ErrInvalidEventPath) {
		t.Fatalf("non-event path got %v, want ErrInvalidEventPath", err)
	}

	// Failure emits TopicTranscriptFailed.
	var failed int
	unsubFail := bus.Subscribe(transcriber.TopicTranscriptFailed, func(_ any) { failed++ })
	defer unsubFail()

	if _, err := svc.TranscribeAndAppend(ctx, "assets/audio/missing.wav", eventPath); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("missing audio got %v, want ports.ErrFileNotFound", err)
	}
	if failed != 1 {
		t.Fatalf("expected failed=1, got %d", failed)
	}
}

type fakeFileInfo struct{}

func (fakeFileInfo) Name() string       { return "ggml-base.bin" }
func (fakeFileInfo) Size() int64        { return 1024 }
func (fakeFileInfo) Mode() os.FileMode  { return 0o644 }
func (fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (fakeFileInfo) IsDir() bool        { return false }
func (fakeFileInfo) Sys() any           { return nil }

func TestLocalWhisperAdapter_BinaryAllowlistAndInjectedLookup(t *testing.T) {
	runner := &fakeCommandRunner{}
	_, err := transcriber.NewLocalWhisperAdapter(transcriber.LocalWhisperConfig{
		BinaryPath: "/bin/sh",
		ModelPath:  "/tmp/model.bin",
		Stat:       func(string) (os.FileInfo, error) { return fakeFileInfo{}, nil },
	}, runner)
	if !errors.Is(err, transcriber.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for /bin/sh, got %v", err)
	}

	adapter, err := transcriber.NewLocalWhisperAdapter(transcriber.LocalWhisperConfig{
		BinaryPath: "whisper-cli",
		ModelPath:  "/tmp/model.bin",
		LookPath:   func(name string) (string, error) { return "/usr/local/bin/" + name, nil },
		Stat:       func(string) (os.FileInfo, error) { return fakeFileInfo{}, nil },
	}, runner)
	if err != nil {
		t.Fatalf("NewLocalWhisperAdapter(whisper-cli) unexpected error: %v", err)
	}
	runner.output = []byte("plain text output")
	res, err := adapter.Transcribe(context.Background(), "clip.wav", []byte("wav"))
	if err != nil {
		t.Fatalf("Transcribe() error = %v", err)
	}
	if res.Text != "plain text output" {
		t.Fatalf("Text = %q, want plain text output", res.Text)
	}
}

func TestCloudSTTAdapter_ValidationAndErrorBranches(t *testing.T) {
	secrets := testkit.NewFakeSecretStore(map[string]string{"stt.openai.api_key": "sk-test"})

	if _, err := transcriber.NewCloudSTTAdapter(transcriber.CloudSTTConfig{
		Provider: "openai",
		BaseURL:  "http://insecure.example.com",
	}, secrets, &fakeHTTPDoer{}); !errors.Is(err, transcriber.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for http BaseURL, got %v", err)
	}

	for _, ssrfBase := range []string{
		"https://127.0.0.1:8443",
		"https://localhost/v1",
		"https://169.254.169.254",
		"https://10.0.0.5",
	} {
		_, err := transcriber.NewCloudSTTAdapter(transcriber.CloudSTTConfig{
			Provider: "openai",
			BaseURL:  ssrfBase,
		}, secrets, &fakeHTTPDoer{})
		if !errors.Is(err, transcriber.ErrInvalidConfig) || !errors.Is(err, ports.ErrDisallowedURLHost) {
			t.Fatalf("BaseURL=%s: expected ErrInvalidConfig wrapping ErrDisallowedURLHost, got %v", ssrfBase, err)
		}
	}

	t.Run("transport error", func(t *testing.T) {
		doer := &fakeHTTPDoer{
			handler: func(_ *http.Request, _ []byte) (*http.Response, error) {
				return nil, errors.New("connection reset")
			},
		}
		adapter, _ := transcriber.NewCloudSTTAdapter(transcriber.CloudSTTConfig{Provider: "openai"}, secrets, doer)
		if _, err := adapter.Transcribe(context.Background(), "a.wav", []byte("x")); !errors.Is(err, transcriber.ErrTranscriptionFailed) {
			t.Fatalf("expected ErrTranscriptionFailed, got %v", err)
		}
	})

	t.Run("malformed json", func(t *testing.T) {
		doer := &fakeHTTPDoer{
			handler: func(_ *http.Request, _ []byte) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader("{bad-json")),
				}, nil
			},
		}
		adapter, _ := transcriber.NewCloudSTTAdapter(transcriber.CloudSTTConfig{Provider: "openai"}, secrets, doer)
		if _, err := adapter.Transcribe(context.Background(), "a.wav", []byte("x")); !errors.Is(err, transcriber.ErrTranscriptionFailed) {
			t.Fatalf("expected ErrTranscriptionFailed on malformed json, got %v", err)
		}
	})
}

func TestService_TranscribeAndAppend_HourTimestampAndTranscriberFailure(t *testing.T) {
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	clk := testkit.NewFixedClock(time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC))
	bus := testkit.NewInMemoryEventBus()

	audioPath := "assets/audio/long.wav"
	eventPath := "events/2026-06-01T10-00-00.md"
	_ = fs.WriteFileAtomic(ctx, audioPath, []byte("wav"), ports.WriteScopeUser)
	_ = fs.WriteFileAtomic(ctx, eventPath, []byte("# Long Call\n"), ports.WriteScopeEventEngine)

	tr := &fakeTranscriber{
		result: transcriber.TranscriptResult{
			Provider: "openai",
			Text:     "Past one hour",
			Segments: []transcriber.Segment{{StartSec: 3900, EndSec: 3960, Text: "Past one hour"}},
		},
	}
	svc, _ := transcriber.NewService(fs, tr, clk, bus)
	if _, err := svc.TranscribeAndAppend(ctx, audioPath, eventPath); err != nil {
		t.Fatalf("TranscribeAndAppend() error = %v", err)
	}
	raw, _ := fs.ReadFile(ctx, eventPath)
	if !strings.Contains(string(raw), "- **[65:00]** Past one hour") {
		t.Fatalf("expected **[65:00]** timestamp, got:\n%s", string(raw))
	}

	var failed int
	unsub := bus.Subscribe(transcriber.TopicTranscriptFailed, func(_ any) { failed++ })
	defer unsub()
	trFail := &fakeTranscriber{err: errors.New("stt timeout")}
	svcFail, _ := transcriber.NewService(fs, trFail, clk, bus)
	if _, err := svcFail.TranscribeAndAppend(ctx, audioPath, eventPath); err == nil {
		t.Fatalf("expected error from failing transcriber")
	}
	if failed != 1 {
		t.Fatalf("expected TopicTranscriptFailed count=1, got %d", failed)
	}
}
