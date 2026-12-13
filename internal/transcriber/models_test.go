package transcriber_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/darin/braindump/internal/transcriber"
)

func TestDetectWhisperBinary(t *testing.T) {
	t.Parallel()

	bin := transcriber.DetectWhisperBinary(func(name string) (string, error) {
		if name == "whisper-cli" {
			return "/usr/local/bin/whisper-cli", nil
		}
		return "", errors.New("not found")
	})
	if bin != "whisper-cli" {
		t.Fatalf("DetectWhisperBinary = %q, want whisper-cli", bin)
	}

	none := transcriber.DetectWhisperBinary(func(string) (string, error) {
		return "", errors.New("not found")
	})
	if none != "" {
		t.Fatalf("DetectWhisperBinary(none) = %q, want empty", none)
	}
}

func TestDownloadAndRemoveWhisperModel(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ggml-fake-model-bytes"))
	}))
	defer srv.Close()

	modelsDir := t.TempDir()
	spec := transcriber.WhisperModelSpec{
		ID:       "tiny.en",
		Name:     "Whisper Tiny",
		Filename: "ggml-tiny.en.bin",
		URL:      srv.URL + "/ggml-tiny.en.bin",
	}

	destPath, err := transcriber.DownloadWhisperModel(context.Background(), srv.Client(), modelsDir, spec)
	if err != nil {
		t.Fatalf("DownloadWhisperModel: %v", err)
	}
	wantPath := filepath.Join(modelsDir, "whisper", "ggml-tiny.en.bin")
	if destPath != wantPath {
		t.Fatalf("destPath = %q, want %q", destPath, wantPath)
	}
	if !transcriber.IsWhisperModelInstalled(modelsDir, spec) {
		t.Fatal("expected IsWhisperModelInstalled = true")
	}

	got, err := os.ReadFile(destPath)
	if err != nil || string(got) != "ggml-fake-model-bytes" {
		t.Fatalf("downloaded file = (%q, %v), want ggml-fake-model-bytes", string(got), err)
	}

	if err := transcriber.RemoveWhisperModel(modelsDir, spec); err != nil {
		t.Fatalf("RemoveWhisperModel: %v", err)
	}
	if transcriber.IsWhisperModelInstalled(modelsDir, spec) {
		t.Fatal("expected IsWhisperModelInstalled = false after removal")
	}
}
