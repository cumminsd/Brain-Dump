package semantic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const maxModelDownloadBytes = 512 * 1024 * 1024 // 512 MB safety cap

// ModelSpec describes a curated data-only HuggingFace BERT/MiniLM embedding model.
type ModelSpec struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Dimensions  int               `json:"dimensions"`
	SizeMB      int               `json:"sizeMb"`
	BaseURL     string            `json:"baseUrl"`
	FileSHA256  map[string]string `json:"fileSha256,omitempty"`
}

// BuiltInModelCatalog returns the curated pure-Go compatible embedding models.
func BuiltInModelCatalog() []ModelSpec {
	return []ModelSpec{
		{
			ID:          "bge-small-en-v1.5",
			Name:        "bge-small-en-v1.5",
			Description: "Higher retrieval accuracy (~133 MB, 12 layers, 384 dims, 512-token context).",
			Dimensions:  384,
			SizeMB:      133,
			BaseURL:     "https://huggingface.co/BAAI/bge-small-en-v1.5/resolve/main",
		},
		{
			ID:          "all-MiniLM-L6-v2",
			Name:        "all-MiniLM-L6-v2",
			Description: "Fast on CPU (~90 MB, 6 layers, 384 dims) — lightweight option for notes and events.",
			Dimensions:  384,
			SizeMB:      90,
			BaseURL:     "https://huggingface.co/sentence-transformers/all-MiniLM-L6-v2/resolve/main",
		},
	}
}

// FindModelSpec looks up a built-in model by ID.
func FindModelSpec(modelID string) (ModelSpec, bool) {
	trimmed := strings.TrimSpace(modelID)
	for _, spec := range BuiltInModelCatalog() {
		if spec.ID == trimmed {
			return spec, true
		}
	}
	return ModelSpec{}, false
}

func isValidModelID(modelID string) bool {
	id := strings.TrimSpace(modelID)
	if id == "" || id == "." || strings.Contains(id, "..") || strings.ContainsAny(id, "/\\") {
		return false
	}
	return true
}

// IsModelInstalled checks whether config.json, vocab.txt, and model.safetensors exist for modelID.
func IsModelInstalled(modelsRoot, modelID string) bool {
	if strings.TrimSpace(modelsRoot) == "" || !isValidModelID(modelID) {
		return false
	}
	dir := filepath.Join(modelsRoot, strings.TrimSpace(modelID))
	for _, name := range []string{"config.json", "vocab.txt", "model.safetensors"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || info.IsDir() || info.Size() == 0 {
			return false
		}
	}
	return true
}

// DownloadModelFiles downloads config.json, vocab.txt, and model.safetensors atomically into <modelsRoot>/<spec.ID>/.
func DownloadModelFiles(ctx context.Context, client *http.Client, modelsRoot string, spec ModelSpec) (string, error) {
	if client == nil {
		client = http.DefaultClient
	}
	if strings.TrimSpace(modelsRoot) == "" {
		return "", errors.New("semantic: modelsRoot is required")
	}
	id := strings.TrimSpace(spec.ID)
	if !isValidModelID(id) {
		return "", errors.New("semantic: invalid model id")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(spec.BaseURL), "/")
	if baseURL == "" {
		return "", errors.New("semantic: model BaseURL is required")
	}

	destDir := filepath.Join(modelsRoot, id)
	if err := os.MkdirAll(destDir, 0o750); err != nil {
		return "", fmt.Errorf("create model dir: %w", err)
	}

	for _, fileName := range []string{"config.json", "vocab.txt", "model.safetensors"} {
		expectedSHA256 := spec.FileSHA256[fileName]
		if err := downloadSingleModelFile(ctx, client, baseURL+"/"+fileName, filepath.Join(destDir, fileName), expectedSHA256); err != nil {
			return "", err
		}
	}
	return destDir, nil
}

func downloadSingleModelFile(ctx context.Context, client *http.Client, url, destPath, expectedSHA256 string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %d", filepath.Base(destPath), resp.StatusCode)
	}

	tmpPath := destPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmpPath)
	}

	expected := strings.ToLower(strings.TrimSpace(expectedSHA256))
	var dst io.Writer = f
	hasher := sha256.New()
	if expected != "" {
		dst = io.MultiWriter(f, hasher)
	}

	n, copyErr := io.Copy(dst, io.LimitReader(resp.Body, maxModelDownloadBytes+1))
	if copyErr != nil {
		cleanup()
		return copyErr
	}
	if n > maxModelDownloadBytes {
		cleanup()
		return fmt.Errorf("download %s exceeds safety limit", filepath.Base(destPath))
	}
	if expected != "" {
		actual := hex.EncodeToString(hasher.Sum(nil))
		if actual != expected {
			cleanup()
			return fmt.Errorf("download %s: sha256 checksum mismatch (got %s, want %s)", filepath.Base(destPath), actual, expected)
		}
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, destPath)
}
