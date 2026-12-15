package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/darin/braindump/internal/updater"
)

type artifactSpec struct {
	filename string
	goos     string
	goarch   string
	optional bool
}

var releaseArtifacts = []artifactSpec{
	{filename: "braindump-linux-amd64", goos: "linux", goarch: "amd64"},
	{filename: "braindump-windows-amd64.exe", goos: "windows", goarch: "amd64"},
	// Temporarily optional while macOS release builds are disabled in .github/workflows/release.yml.
	{filename: "braindump-darwin-arm64.app.tar.gz", goos: "darwin", goarch: "arm64", optional: true},
}

type manifestOptions struct {
	Version string
	BaseURL string
	OutDir  string
	PrivKey ed25519.PrivateKey
	Now     time.Time
}

func parsePrivateKeyBase64(encoded string) (ed25519.PrivateKey, error) {
	trimmed := strings.TrimSpace(encoded)
	if trimmed == "" {
		return nil, errors.New("UPDATER_SIGNING_KEY is required")
	}
	raw, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("decode signing key base64: %w", err)
	}
	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(raw), nil
	default:
		return nil, fmt.Errorf("invalid Ed25519 private key length %d (want %d or %d)", len(raw), ed25519.SeedSize, ed25519.PrivateKeySize)
	}
}

func generateAndSignManifest(opts manifestOptions) error {
	if _, err := updater.ParseSemVer(opts.Version); err != nil {
		return fmt.Errorf("invalid version %q: %w", opts.Version, err)
	}
	baseURL := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if !strings.HasPrefix(baseURL, "https://") {
		return fmt.Errorf("base-url must use https:// (got %q)", opts.BaseURL)
	}
	if len(opts.PrivKey) != ed25519.PrivateKeySize {
		return errors.New("valid Ed25519 private key is required")
	}
	if strings.TrimSpace(opts.OutDir) == "" {
		return errors.New("out-dir is required")
	}

	artifacts := make([]updater.PlatformArtifact, 0, len(releaseArtifacts))
	for _, spec := range releaseArtifacts {
		path := filepath.Join(opts.OutDir, spec.filename)
		data, err := os.ReadFile(path)
		if err != nil {
			if spec.optional && errors.Is(err, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("read artifact %s: %w", spec.filename, err)
		}
		sum := sha256.Sum256(data)
		sig := ed25519.Sign(opts.PrivKey, data)
		artifacts = append(artifacts, updater.PlatformArtifact{
			OS:        spec.goos,
			Arch:      spec.goarch,
			URL:       baseURL + "/" + spec.filename,
			SHA256:    hex.EncodeToString(sum[:]),
			Signature: sig,
			SizeBytes: int64(len(data)),
		})
	}

	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	manifest := updater.ReleaseManifest{
		Version:     strings.TrimPrefix(strings.TrimSpace(opts.Version), "v"),
		PublishedAt: now.UTC().Format(time.RFC3339),
		Artifacts:   artifacts,
	}

	rawManifest, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal manifest.json: %w", err)
	}
	rawManifest = append(rawManifest, '\n')

	manifestPath := filepath.Join(opts.OutDir, "manifest.json")
	if err := os.WriteFile(manifestPath, rawManifest, 0o600); err != nil {
		return fmt.Errorf("write manifest.json: %w", err)
	}

	manifestSig := ed25519.Sign(opts.PrivKey, rawManifest)
	sigPath := filepath.Join(opts.OutDir, "manifest.json.sig")
	if err := os.WriteFile(sigPath, []byte(base64.StdEncoding.EncodeToString(manifestSig)+"\n"), 0o600); err != nil {
		return fmt.Errorf("write manifest.json.sig: %w", err)
	}
	return nil
}

func main() {
	keygen := flag.Bool("keygen", false, "Generate a new Ed25519 updater signing keypair")
	version := flag.String("version", "", "Release semantic version (X.Y.Z)")
	baseURL := flag.String("base-url", "", "HTTPS base download URL for release assets")
	outDir := flag.String("out-dir", "", "Directory containing release artifacts")
	keyFlag := flag.String("key", "", "Base64-encoded Ed25519 private key (defaults to UPDATER_SIGNING_KEY env)")
	flag.Parse()

	if *keygen {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			fmt.Fprintf(os.Stderr, "keygen failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("UPDATER_SIGNING_KEY=%s\n", base64.StdEncoding.EncodeToString(priv))
		fmt.Printf("UPDATER_PUBLIC_KEY=%s\n", base64.StdEncoding.EncodeToString(pub))
		return
	}

	rawKey := *keyFlag
	if strings.TrimSpace(rawKey) == "" {
		rawKey = os.Getenv("UPDATER_SIGNING_KEY")
	}
	priv, err := parsePrivateKeyBase64(rawKey)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	if err := generateAndSignManifest(manifestOptions{
		Version: *version,
		BaseURL: *baseURL,
		OutDir:  *outDir,
		PrivKey: priv,
		Now:     time.Now().UTC(),
	}); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
