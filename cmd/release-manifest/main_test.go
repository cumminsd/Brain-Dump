package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/darin/braindump/internal/updater"
)

func TestGenerateAndSignManifest(t *testing.T) {
	t.Parallel()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	dir := t.TempDir()
	linuxBytes := []byte("linux-binary-payload")
	winBytes := []byte("windows-binary-payload")
	macBytes := []byte("darwin-tar-gz-payload")

	if err := os.WriteFile(filepath.Join(dir, "braindump-linux-amd64"), linuxBytes, 0o600); err != nil {
		t.Fatalf("write linux artifact: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "braindump-windows-amd64.exe"), winBytes, 0o600); err != nil {
		t.Fatalf("write windows artifact: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "braindump-darwin-arm64.app.tar.gz"), macBytes, 0o600); err != nil {
		t.Fatalf("write darwin artifact: %v", err)
	}

	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	if err := generateAndSignManifest(manifestOptions{
		Version: "0.1.1",
		BaseURL: "https://github.com/cumminsd/Brain-Dump/releases/download/v0.1.1",
		OutDir:  dir,
		PrivKey: priv,
		Now:     now,
	}); err != nil {
		t.Fatalf("generateAndSignManifest: %v", err)
	}

	rawManifest, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatalf("read manifest.json: %v", err)
	}
	rawSigB64, err := os.ReadFile(filepath.Join(dir, "manifest.json.sig"))
	if err != nil {
		t.Fatalf("read manifest.json.sig: %v", err)
	}
	sigBytes, err := base64.StdEncoding.DecodeString(string(rawSigB64))
	if err != nil {
		t.Fatalf("decode manifest.json.sig: %v", err)
	}
	if !ed25519.Verify(pub, rawManifest, sigBytes) {
		t.Fatalf("manifest.json Ed25519 signature verification failed")
	}

	var manifest updater.ReleaseManifest
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		t.Fatalf("unmarshal manifest.json: %v", err)
	}
	if manifest.Version != "0.1.1" {
		t.Fatalf("manifest.Version = %q, want 0.1.1", manifest.Version)
	}
	if len(manifest.Artifacts) != 3 {
		t.Fatalf("len(manifest.Artifacts) = %d, want 3", len(manifest.Artifacts))
	}

	for _, art := range manifest.Artifacts {
		if art.OS == "windows" && art.Arch == "amd64" {
			sum := sha256.Sum256(winBytes)
			if art.SHA256 != hex.EncodeToString(sum[:]) {
				t.Fatalf("windows sha256 mismatch: got %q", art.SHA256)
			}
			if !ed25519.Verify(pub, winBytes, art.Signature) {
				t.Fatalf("windows binary Ed25519 signature invalid")
			}
		}
	}
}
