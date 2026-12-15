package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/updater"
)

func TestParsePrivateKeyBase64(t *testing.T) {
	t.Parallel()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	seed := priv.Seed()

	cases := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "empty", input: "   ", wantErr: true},
		{name: "invalid base64", input: "not!valid!base64", wantErr: true},
		{name: "wrong length", input: base64.StdEncoding.EncodeToString([]byte("too-short")), wantErr: true},
		{name: "32-byte seed", input: base64.StdEncoding.EncodeToString(seed)},
		{name: "64-byte private key", input: base64.StdEncoding.EncodeToString(priv)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := parsePrivateKeyBase64(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %s, got nil", tc.name)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %s: %v", tc.name, err)
			}
			if !got.Public().(ed25519.PublicKey).Equal(pub) {
				t.Fatalf("derived public key mismatch for %s", tc.name)
			}
		})
	}
}

func TestGenerateAndSignManifest_ErrorBranchesAndHappyPath(t *testing.T) {
	t.Parallel()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	errCases := []struct {
		name    string
		opts    manifestOptions
		wantSub string
	}{
		{
			name:    "invalid version",
			opts:    manifestOptions{Version: "not-semver", BaseURL: "https://example.com", OutDir: t.TempDir(), PrivKey: priv, Now: now},
			wantSub: "invalid version",
		},
		{
			name:    "non-https base URL",
			opts:    manifestOptions{Version: "1.2.3", BaseURL: "http://example.com", OutDir: t.TempDir(), PrivKey: priv, Now: now},
			wantSub: "https://",
		},
		{
			name:    "invalid private key length",
			opts:    manifestOptions{Version: "1.2.3", BaseURL: "https://example.com", OutDir: t.TempDir(), PrivKey: ed25519.PrivateKey("short"), Now: now},
			wantSub: "private key",
		},
		{
			name:    "empty out-dir",
			opts:    manifestOptions{Version: "1.2.3", BaseURL: "https://example.com", OutDir: "  ", PrivKey: priv, Now: now},
			wantSub: "out-dir",
		},
		{
			name:    "missing artifact",
			opts:    manifestOptions{Version: "1.2.3", BaseURL: "https://example.com", OutDir: t.TempDir(), PrivKey: priv, Now: now},
			wantSub: "read artifact",
		},
	}

	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := generateAndSignManifest(tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("expected error containing %q, got %v", tc.wantSub, err)
			}
		})
	}

	// Happy path: create all 3 artifacts and verify manifest.json + manifest.json.sig.
	outDir := t.TempDir()
	for _, spec := range releaseArtifacts {
		if err := os.WriteFile(filepath.Join(outDir, spec.filename), []byte("binary-"+spec.goos), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := generateAndSignManifest(manifestOptions{
		Version: "1.5.0",
		BaseURL: "https://releases.example.com/v1.5.0/",
		OutDir:  outDir,
		PrivKey: priv,
		Now:     now,
	}); err != nil {
		t.Fatalf("generateAndSignManifest happy path failed: %v", err)
	}

	rawManifest, err := os.ReadFile(filepath.Join(outDir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	rawSigB64, err := os.ReadFile(filepath.Join(outDir, "manifest.json.sig"))
	if err != nil {
		t.Fatal(err)
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(rawSigB64)))
	if err != nil {
		t.Fatal(err)
	}
	if !ed25519.Verify(pub, rawManifest, sig) {
		t.Fatal("manifest.json.sig verification failed")
	}

	var parsed updater.ReleaseManifest
	if err := json.Unmarshal(rawManifest, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Version != "1.5.0" || len(parsed.Artifacts) != len(releaseArtifacts) {
		t.Fatalf("unexpected manifest: %+v", parsed)
	}

	// Optional macOS artifact omitted (while macOS CI builds are disabled): still succeeds for Linux + Windows.
	noMacDir := t.TempDir()
	for _, spec := range releaseArtifacts {
		if spec.optional {
			continue
		}
		if err := os.WriteFile(filepath.Join(noMacDir, spec.filename), []byte("binary-"+spec.goos), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := generateAndSignManifest(manifestOptions{
		Version: "1.5.0",
		BaseURL: "https://releases.example.com/v1.5.0/",
		OutDir:  noMacDir,
		PrivKey: priv,
		Now:     now,
	}); err != nil {
		t.Fatalf("generateAndSignManifest without optional darwin artifact failed: %v", err)
	}
}
