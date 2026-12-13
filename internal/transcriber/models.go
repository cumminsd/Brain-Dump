package transcriber

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const (
	// WhisperModelsSubdir stores GGML Whisper models alongside semantic search models.
	WhisperModelsSubdir     = "whisper"
	maxWhisperModelBytes    = 2 << 30 // 2 GiB safety cap
)

// WhisperModelSpec describes a curated GGML Whisper model for local whisper.cpp.
type WhisperModelSpec struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Filename    string `json:"filename"`
	URL         string `json:"url"`
}

// DefaultWhisperModels returns the curated list of GGML Whisper models.
func DefaultWhisperModels() []WhisperModelSpec {
	return []WhisperModelSpec{
		{
			ID:          "tiny.en",
			Name:        "Whisper Tiny (English)",
			Description: "Fastest (~75 MB, 39M params) — good for quick meeting notes.",
			Filename:    "ggml-tiny.en.bin",
			URL:         "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-tiny.en.bin",
		},
		{
			ID:          "base.en",
			Name:        "Whisper Base (English)",
			Description: "Balanced speed & accuracy (~142 MB, 74M params) — recommended.",
			Filename:    "ggml-base.en.bin",
			URL:         "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-base.en.bin",
		},
		{
			ID:          "small.en",
			Name:        "Whisper Small (English)",
			Description: "Higher accuracy (~466 MB, 244M params) — slower on CPU.",
			Filename:    "ggml-small.en.bin",
			URL:         "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-small.en.bin",
		},
	}
}

// DetectWhisperBinary checks PATH for an allowlisted whisper.cpp executable name.
func DetectWhisperBinary(lookPath func(string) (string, error)) string {
	if lookPath == nil {
		return ""
	}
	for _, candidate := range []string{"whisper-cli", "whisper-cpp", "main"} {
		if p, err := lookPath(candidate); err == nil && strings.TrimSpace(p) != "" {
			return candidate
		}
	}
	return ""
}

// WhisperModelsDir returns the whisper subdirectory inside the shared modelsDir.
func WhisperModelsDir(modelsDir string) string {
	trimmed := strings.TrimSpace(modelsDir)
	if trimmed == "" {
		return ""
	}
	return filepath.Join(trimmed, WhisperModelsSubdir)
}

// WhisperModelPath returns the expected on-disk path for a curated Whisper model.
func WhisperModelPath(modelsDir string, spec WhisperModelSpec) string {
	dir := WhisperModelsDir(modelsDir)
	if dir == "" || strings.TrimSpace(spec.Filename) == "" {
		return ""
	}
	return filepath.Join(dir, filepath.Base(spec.Filename))
}

// IsWhisperModelInstalled reports whether spec's model file exists and is non-empty.
func IsWhisperModelInstalled(modelsDir string, spec WhisperModelSpec) bool {
	p := WhisperModelPath(modelsDir, spec)
	if p == "" {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && info.Size() > 0
}

// DownloadWhisperModel downloads a curated GGML Whisper model atomically into modelsDir/whisper/.
func DownloadWhisperModel(ctx context.Context, client *http.Client, modelsDir string, spec WhisperModelSpec) (string, error) {
	if client == nil {
		return "", errors.New("transcriber: http client is required")
	}
	destPath := WhisperModelPath(modelsDir, spec)
	if destPath == "" {
		return "", errors.New("transcriber: models directory and filename are required")
	}
	parsed, err := url.Parse(strings.TrimSpace(spec.URL))
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return "", fmt.Errorf("transcriber: invalid model download URL %q", spec.URL)
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o750); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("transcriber: download %s returned HTTP %d", spec.Filename, resp.StatusCode)
	}

	tmpPath := destPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return "", err
	}
	cleanupTmp := func() {
		_ = f.Close()
		_ = os.Remove(tmpPath)
	}

	n, copyErr := io.Copy(f, io.LimitReader(resp.Body, maxWhisperModelBytes+1))
	if copyErr != nil {
		cleanupTmp()
		return "", copyErr
	}
	if n > maxWhisperModelBytes {
		cleanupTmp()
		return "", fmt.Errorf("transcriber: model %s exceeds %d byte limit", spec.Filename, maxWhisperModelBytes)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return destPath, nil
}

// RemoveWhisperModel deletes an installed GGML Whisper model file from disk.
func RemoveWhisperModel(modelsDir string, spec WhisperModelSpec) error {
	p := WhisperModelPath(modelsDir, spec)
	if p == "" {
		return nil
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
