package updater

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/darin/braindump/internal/fsutil"
)

const (
	defaultMaxManifestBytes   = 1 << 20   // 1 MiB
	defaultMaxArtifactBytes   = 256 << 20 // 256 MiB
	defaultUpdaterHTTPTimeout = 30 * time.Second
	maxUpdaterRedirectHops    = 5
)

// SafeUpdaterCheckRedirect rejects non-HTTPS redirects (including https->http downgrades)
// and caps redirect chains to maxUpdaterRedirectHops.
func SafeUpdaterCheckRedirect(req *http.Request, via []*http.Request) error {
	if req == nil || req.URL == nil || strings.ToLower(req.URL.Scheme) != "https" {
		return fmt.Errorf("%w: non-https redirect disallowed", ErrInsecureURL)
	}
	if len(via) >= maxUpdaterRedirectHops {
		return fmt.Errorf("updater: stopped after %d redirects", maxUpdaterRedirectHops)
	}
	return nil
}

// NewSafeUpdaterHTTPClient returns an *http.Client with an explicit timeout and
// SafeUpdaterCheckRedirect policy that blocks HTTPS->HTTP downgrades and caps redirects.
func NewSafeUpdaterHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = defaultUpdaterHTTPTimeout
	}
	return &http.Client{
		Timeout:       timeout,
		CheckRedirect: SafeUpdaterCheckRedirect,
	}
}

func hardenUpdaterHTTPClient(client *http.Client) *http.Client {
	cloned := *client
	orig := client.CheckRedirect
	cloned.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := SafeUpdaterCheckRedirect(req, via); err != nil {
			return err
		}
		if orig != nil {
			return orig(req, via)
		}
		return nil
	}
	return &cloned
}

// GitHubReleaseManifestClient fetches signed manifest.json + manifest.json.sig from GitHub Releases over HTTPS.
type GitHubReleaseManifestClient struct {
	httpClient   *http.Client
	manifestURL  string
	signatureURL string
}

// NewGitHubReleaseManifestClient creates an HTTP manifest client with fail-fast URL and client validation.
func NewGitHubReleaseManifestClient(httpClient *http.Client, manifestURL, signatureURL string) (*GitHubReleaseManifestClient, error) {
	if httpClient == nil {
		return nil, fmt.Errorf("%w: httpClient is required", ErrInvalidConfig)
	}
	if err := requireHTTPS(manifestURL); err != nil {
		return nil, fmt.Errorf("validate manifestURL: %w", err)
	}
	if err := requireHTTPS(signatureURL); err != nil {
		return nil, fmt.Errorf("validate signatureURL: %w", err)
	}
	return &GitHubReleaseManifestClient{
		httpClient:   hardenUpdaterHTTPClient(httpClient),
		manifestURL:  strings.TrimSpace(manifestURL),
		signatureURL: strings.TrimSpace(signatureURL),
	}, nil
}

// FetchLatestManifest downloads the raw release manifest and its detached Ed25519 signature.
func (c *GitHubReleaseManifestClient) FetchLatestManifest(ctx context.Context) (SignedManifest, error) {
	rawManifest, err := fetchBoundedBytes(ctx, c.httpClient, c.manifestURL, defaultMaxManifestBytes)
	if err != nil {
		return SignedManifest{}, fmt.Errorf("fetch manifest: %w", err)
	}
	rawSig, err := fetchBoundedBytes(ctx, c.httpClient, c.signatureURL, 4096)
	if err != nil {
		return SignedManifest{}, fmt.Errorf("fetch manifest signature: %w", err)
	}
	sig := decodeDetachedSignature(rawSig)
	return SignedManifest{
		RawManifest: rawManifest,
		Signature:   sig,
	}, nil
}

// HTTPArtifactDownloader downloads release binaries over validated HTTPS URLs.
type HTTPArtifactDownloader struct {
	httpClient *http.Client
	maxBytes   int64
}

// NewHTTPArtifactDownloader creates an HTTP artifact downloader with explicit client and size limits.
func NewHTTPArtifactDownloader(httpClient *http.Client, maxBytes int64) (*HTTPArtifactDownloader, error) {
	if httpClient == nil {
		return nil, fmt.Errorf("%w: httpClient is required", ErrInvalidConfig)
	}
	if maxBytes <= 0 {
		maxBytes = defaultMaxArtifactBytes
	}
	return &HTTPArtifactDownloader{
		httpClient: hardenUpdaterHTTPClient(httpClient),
		maxBytes:   maxBytes,
	}, nil
}

// DownloadArtifact fetches binary bytes from a validated https URL.
func (d *HTTPArtifactDownloader) DownloadArtifact(ctx context.Context, artifactURL string) ([]byte, error) {
	if err := requireHTTPS(artifactURL); err != nil {
		return nil, fmt.Errorf("artifact URL: %w", err)
	}
	return fetchBoundedBytes(ctx, d.httpClient, artifactURL, d.maxBytes)
}

// AtomicFileBinaryApplier atomically replaces a target executable file via same-directory temp + fsync + rename.
type AtomicFileBinaryApplier struct {
	targetExecutablePath string
	renameFn             func(oldPath, newPath string) error
}

// NewAtomicFileBinaryApplier constructs an atomic binary applier targeting targetExecutablePath.
func NewAtomicFileBinaryApplier(targetExecutablePath string) (*AtomicFileBinaryApplier, error) {
	return NewAtomicFileBinaryApplierWithRename(targetExecutablePath, os.Rename)
}

// NewAtomicFileBinaryApplierWithRename constructs an atomic binary applier with an injectable rename function.
func NewAtomicFileBinaryApplierWithRename(targetExecutablePath string, renameFn func(oldPath, newPath string) error) (*AtomicFileBinaryApplier, error) {
	trimmed := strings.TrimSpace(targetExecutablePath)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: targetExecutablePath is required", ErrInvalidConfig)
	}
	if renameFn == nil {
		renameFn = os.Rename
	}
	absPath, err := filepath.Abs(trimmed)
	if err != nil {
		return nil, fmt.Errorf("resolve targetExecutablePath: %w", err)
	}
	// Best-effort cleanup of any previous Windows .old backup from an earlier update.
	_ = fsutil.RemoveWithRetry(absPath + ".old")
	return &AtomicFileBinaryApplier{targetExecutablePath: absPath, renameFn: renameFn}, nil
}

// ApplyStagedBinary writes stagedPath into a sibling temporary file, fsyncs, and atomically renames over the target executable.
func (a *AtomicFileBinaryApplier) ApplyStagedBinary(_ context.Context, stagedPath string) error {
	data, err := os.ReadFile(stagedPath)
	if err != nil {
		return err
	}
	targetDir := filepath.Dir(a.targetExecutablePath)
	if err := os.MkdirAll(targetDir, 0o750); err != nil {
		return err
	}

	var randBuf [12]byte
	if _, err := rand.Read(randBuf[:]); err != nil {
		return err
	}
	tmpPath := filepath.Join(targetDir, ".apply-"+hex.EncodeToString(randBuf[:])+".tmp")

	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	cleanup := func() {
		_ = os.Remove(tmpPath)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		cleanup()
		return err
	}
	if err := a.renameFn(tmpPath, a.targetExecutablePath); err != nil {
		// On Windows, renaming over a running .exe fails with Access is denied,
		// whereas renaming the running .exe aside to .old succeeds.
		oldPath := a.targetExecutablePath + ".old"
		_ = fsutil.RemoveWithRetry(oldPath)
		if _, statErr := os.Stat(a.targetExecutablePath); statErr == nil {
			if mvErr := a.renameFn(a.targetExecutablePath, oldPath); mvErr == nil {
				if retryErr := a.renameFn(tmpPath, a.targetExecutablePath); retryErr == nil {
					return nil
				} else {
					rollbackErr := a.renameFn(oldPath, a.targetExecutablePath)
					cleanup()
					if rollbackErr != nil {
						return fmt.Errorf("%w (rollback of %s failed: %v)", retryErr, oldPath, rollbackErr)
					}
					return retryErr
				}
			}
		}
		cleanup()
		return err
	}
	return nil
}

func fetchBoundedBytes(ctx context.Context, client *http.Client, rawURL string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}

	limited := io.LimitReader(resp.Body, maxBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("response exceeds %d byte safety limit", maxBytes)
	}
	return data, nil
}

// decodeDetachedSignature accepts raw 64-byte Ed25519 signatures as well as hex or base64 encoded .sig files.
func decodeDetachedSignature(raw []byte) []byte {
	if len(raw) == 64 {
		return raw
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil
	}
	if decodedHex, err := hex.DecodeString(trimmed); err == nil && len(decodedHex) == 64 {
		return decodedHex
	}
	if decodedB64, err := base64.StdEncoding.DecodeString(trimmed); err == nil && len(decodedB64) == 64 {
		return decodedB64
	}
	return raw
}
