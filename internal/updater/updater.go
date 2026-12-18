package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/darin/braindump/internal/ports"
)

// State represents the Status Bar auto-updater state machine value.
type State string

const (
	StateUpToDate        State = "up_to_date"
	StateChecking        State = "checking"
	StateUpdateAvailable State = "update_available"
	StateDownloading     State = "downloading"
	StateReadyToApply    State = "ready_to_apply"
	StateError           State = "error"
)

const TopicUpdateStatus = "updater.status"

var (
	ErrInvalidConfig        = errors.New("updater: invalid configuration")
	ErrInvalidPublicKey     = errors.New("updater: valid 32-byte Ed25519 public key is required")
	ErrInvalidVersion       = errors.New("updater: invalid semantic version")
	ErrMissingSignature     = errors.New("updater: signature is missing")
	ErrInvalidSignature     = errors.New("updater: Ed25519 signature verification failed")
	ErrChecksumMismatch     = errors.New("updater: SHA-256 digest mismatch")
	ErrVersionDowngrade     = errors.New("updater: release version is older than current version")
	ErrPlatformNotSupported = errors.New("updater: no release artifact for target OS/arch")
	ErrUpdateNotReady       = errors.New("updater: no verified staged update ready to apply")
	ErrInsecureURL          = fmt.Errorf("%w: updater: https:// URL is required", ports.ErrDisallowedURLScheme)
)

// PlatformArtifact describes a single OS/arch binary inside a signed release manifest.
type PlatformArtifact struct {
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	Signature []byte `json:"signature"`
	SizeBytes int64  `json:"sizeBytes,omitempty"`
}

// ReleaseManifest is the canonical JSON payload signed with the release Ed25519 key.
type ReleaseManifest struct {
	Version     string             `json:"version"`
	PublishedAt string             `json:"publishedAt"`
	Notes       string             `json:"notes,omitempty"`
	Artifacts   []PlatformArtifact `json:"artifacts"`
}

// SignedManifest pairs raw manifest bytes with their detached Ed25519 signature.
type SignedManifest struct {
	RawManifest []byte
	Signature   []byte
}

// ReleaseManifestClient fetches the latest signed release manifest.
type ReleaseManifestClient interface {
	FetchLatestManifest(ctx context.Context) (SignedManifest, error)
}

// ArtifactDownloader downloads raw binary bytes from a validated artifact URL.
type ArtifactDownloader interface {
	DownloadArtifact(ctx context.Context, artifactURL string) ([]byte, error)
}

// BinaryApplier atomically applies a verified staged binary path.
type BinaryApplier interface {
	ApplyStagedBinary(ctx context.Context, stagedPath string) error
}

// Config configures the signed release auto-updater.
type Config struct {
	CurrentVersion string
	PublicKey      ed25519.PublicKey
	StagingDir     string
	TargetOS       string
	TargetArch     string
}

// Dependencies groups all narrow ports injected into the updater service.
type Dependencies struct {
	ManifestClient ReleaseManifestClient
	Downloader     ArtifactDownloader
	Applier        BinaryApplier
	EventBus       ports.WindowEventBus
}

// StatusEvent is emitted on TopicUpdateStatus to drive the Status Bar update badge.
type StatusEvent struct {
	State          State  `json:"state"`
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion,omitempty"`
	StagedPath     string `json:"stagedPath,omitempty"`
	BadgeText      string `json:"badgeText,omitempty"`
	Error          string `json:"error,omitempty"`
}

// AvailableUpdate describes a verified newer release ready to download/stage.
type AvailableUpdate struct {
	Version     string
	PublishedAt string
	Notes       string
	Artifact    PlatformArtifact
}

type verifiedRelease struct {
	semVer     SemVer
	update     AvailableUpdate
	digest     [sha256.Size]byte
	binarySig  []byte
	stagedPath string
}

// Service manages signed GitHub Release update checks, atomic staging, and application.
type Service struct {
	mu             sync.Mutex
	currentSemVer  SemVer
	pubKey         ed25519.PublicKey
	stagingDir     string
	targetOS       string
	targetArch     string
	manifestClient ReleaseManifestClient
	downloader     ArtifactDownloader
	applier        BinaryApplier
	eventBus       ports.WindowEventBus

	status    StatusEvent
	available *verifiedRelease
	staged    *verifiedRelease
}

// NewService validates config and dependencies up front (fail-fast, zero fallbacks).
func NewService(cfg Config, deps Dependencies) (*Service, error) {
	currentVer, err := ParseSemVer(cfg.CurrentVersion)
	if err != nil {
		return nil, fmt.Errorf("parse CurrentVersion: %w", err)
	}
	if len(cfg.PublicKey) != ed25519.PublicKeySize {
		return nil, ErrInvalidPublicKey
	}
	stagingDir := strings.TrimSpace(cfg.StagingDir)
	if stagingDir == "" {
		return nil, fmt.Errorf("%w: StagingDir is required", ErrInvalidConfig)
	}
	targetOS := strings.TrimSpace(cfg.TargetOS)
	targetArch := strings.TrimSpace(cfg.TargetArch)
	if targetOS == "" || targetArch == "" {
		return nil, fmt.Errorf("%w: TargetOS and TargetArch are required", ErrInvalidConfig)
	}
	if deps.ManifestClient == nil {
		return nil, fmt.Errorf("%w: ManifestClient is required", ErrInvalidConfig)
	}
	if deps.Downloader == nil {
		return nil, fmt.Errorf("%w: Downloader is required", ErrInvalidConfig)
	}
	if deps.Applier == nil {
		return nil, fmt.Errorf("%w: Applier is required", ErrInvalidConfig)
	}
	if deps.EventBus == nil {
		return nil, fmt.Errorf("%w: EventBus is required", ErrInvalidConfig)
	}

	pubCopy := make(ed25519.PublicKey, ed25519.PublicKeySize)
	copy(pubCopy, cfg.PublicKey)

	canonicalCurrent := currentVer.String()
	return &Service{
		currentSemVer:  currentVer,
		pubKey:         pubCopy,
		stagingDir:     stagingDir,
		targetOS:       targetOS,
		targetArch:     targetArch,
		manifestClient: deps.ManifestClient,
		downloader:     deps.Downloader,
		applier:        deps.Applier,
		eventBus:       deps.EventBus,
		status: StatusEvent{
			State:          StateUpToDate,
			CurrentVersion: canonicalCurrent,
		},
	}, nil
}

// CurrentStatus returns a snapshot of the current Status Bar update state.
func (s *Service) CurrentStatus() StatusEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// CheckForUpdate fetches and verifies the signed release manifest against the configured Ed25519 key.
func (s *Service) CheckForUpdate(ctx context.Context) (*AvailableUpdate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkForUpdateLocked(ctx)
}

func (s *Service) checkForUpdateLocked(ctx context.Context) (*AvailableUpdate, error) {
	s.setStatusLocked(StatusEvent{
		State:          StateChecking,
		CurrentVersion: s.currentSemVer.String(),
	})

	signed, err := s.manifestClient.FetchLatestManifest(ctx)
	if err != nil {
		return nil, s.failLocked("Could not check for updates", fmt.Errorf("fetch release manifest: %w", err))
	}

	manifest, manifestVer, err := verifyManifestPayload(s.pubKey, signed)
	if err != nil {
		return nil, s.failLocked("Update manifest could not be verified", err)
	}

	cmp := manifestVer.Compare(s.currentSemVer)
	if cmp < 0 {
		s.available = nil
		s.staged = nil
		return nil, s.failLocked("", fmt.Errorf("%w: remote %s < current %s", ErrVersionDowngrade, manifestVer, s.currentSemVer))
	}
	if cmp == 0 {
		s.available = nil
		s.staged = nil
		s.setStatusLocked(StatusEvent{
			State:          StateUpToDate,
			CurrentVersion: s.currentSemVer.String(),
			LatestVersion:  manifestVer.String(),
		})
		return nil, nil
	}

	artifact, found := findArtifactForPlatform(manifest.Artifacts, s.targetOS, s.targetArch)
	if !found {
		return nil, s.failLocked("", fmt.Errorf("%w: %s/%s", ErrPlatformNotSupported, s.targetOS, s.targetArch))
	}

	expectedDigest, err := validateArtifactMetadata(artifact)
	if err != nil {
		return nil, s.failLocked("Update metadata is invalid", err)
	}

	canonicalLatest := manifestVer.String()
	sigCopy := append([]byte(nil), artifact.Signature...)
	artifactCopy := artifact
	artifactCopy.Signature = sigCopy

	avail := AvailableUpdate{
		Version:     canonicalLatest,
		PublishedAt: manifest.PublishedAt,
		Notes:       manifest.Notes,
		Artifact:    artifactCopy,
	}

	s.available = &verifiedRelease{
		semVer:    manifestVer,
		update:    avail,
		digest:    expectedDigest,
		binarySig: sigCopy,
	}

	s.setStatusLocked(StatusEvent{
		State:          StateUpdateAvailable,
		CurrentVersion: s.currentSemVer.String(),
		LatestVersion:  canonicalLatest,
		BadgeText:      fmt.Sprintf("⬆ Update %s Available", canonicalLatest),
	})

	out := avail
	return &out, nil
}

// StageUpdate downloads, cryptographically verifies (SHA-256 + Ed25519), and atomically stages the available update.
func (s *Service) StageUpdate(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stageAvailableLocked(ctx)
}

// CheckAndStage performs CheckForUpdate and immediately stages the binary if a newer release is available.
// If already up to date, returns ("", nil).
func (s *Service) CheckAndStage(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	avail, err := s.checkForUpdateLocked(ctx)
	if err != nil {
		return "", err
	}
	if avail == nil {
		return "", nil
	}
	return s.stageAvailableLocked(ctx)
}

// ApplyUpdate re-verifies the staged binary on disk and invokes BinaryApplier.
func (s *Service) ApplyUpdate(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.staged == nil || s.staged.stagedPath == "" {
		return s.failLocked("", ErrUpdateNotReady)
	}
	if s.staged.semVer.Compare(s.currentSemVer) <= 0 {
		return s.failLocked("", ErrVersionDowngrade)
	}

	// Re-verify staged binary immediately prior to apply (defends against TOCTOU staging tampering).
	stagedBytes, err := os.ReadFile(s.staged.stagedPath)
	if err != nil {
		s.staged = nil
		return s.failLocked("Could not read the staged update", fmt.Errorf("read staged binary: %w", err))
	}
	if err := verifyBinaryPayload(s.pubKey, stagedBytes, s.staged.digest, s.staged.binarySig, s.staged.update.Artifact.SizeBytes); err != nil {
		_ = os.Remove(s.staged.stagedPath)
		s.staged = nil
		return s.failLocked("Staged update failed verification", err)
	}

	if err := s.applier.ApplyStagedBinary(ctx, s.staged.stagedPath); err != nil {
		return s.failLocked("Could not apply the update", fmt.Errorf("apply staged binary: %w", err))
	}

	s.currentSemVer = s.staged.semVer
	s.available = nil
	s.staged = nil
	s.setStatusLocked(StatusEvent{
		State:          StateUpToDate,
		CurrentVersion: s.currentSemVer.String(),
		LatestVersion:  s.currentSemVer.String(),
	})
	return nil
}

func (s *Service) stageAvailableLocked(ctx context.Context) (string, error) {
	if s.available == nil {
		return "", s.failLocked("", ErrUpdateNotReady)
	}
	rel := s.available
	if rel.semVer.Compare(s.currentSemVer) <= 0 {
		s.available = nil
		return "", s.failLocked("", ErrVersionDowngrade)
	}

	canonicalVer := rel.semVer.String()
	if s.staged != nil && s.staged.semVer.Compare(rel.semVer) == 0 {
		if _, statErr := os.Stat(s.staged.stagedPath); statErr == nil {
			s.setStatusLocked(StatusEvent{
				State:          StateReadyToApply,
				CurrentVersion: s.currentSemVer.String(),
				LatestVersion:  canonicalVer,
				BadgeText:      fmt.Sprintf("Restart to Update %s", canonicalVer),
			})
			return s.staged.stagedPath, nil
		}
	}
	s.setStatusLocked(StatusEvent{
		State:          StateDownloading,
		CurrentVersion: s.currentSemVer.String(),
		LatestVersion:  canonicalVer,
		BadgeText:      fmt.Sprintf("⬇ Downloading Update %s...", canonicalVer),
	})

	binaryBytes, err := s.downloader.DownloadArtifact(ctx, rel.update.Artifact.URL)
	if err != nil {
		return "", s.failLocked("Could not download the update", fmt.Errorf("download release artifact: %w", err))
	}

	if err := verifyBinaryPayload(s.pubKey, binaryBytes, rel.digest, rel.binarySig, rel.update.Artifact.SizeBytes); err != nil {
		return "", s.failLocked("Downloaded update failed verification", err)
	}

	stagedPath, err := writeStagedBinaryAtomic(s.stagingDir, s.targetOS, rel.semVer.String(), binaryBytes)
	if err != nil {
		return "", s.failLocked("Could not stage the update", fmt.Errorf("stage verified binary: %w", err))
	}

	stagedRel := *rel
	stagedRel.stagedPath = stagedPath
	s.staged = &stagedRel

	s.setStatusLocked(StatusEvent{
		State:          StateReadyToApply,
		CurrentVersion: s.currentSemVer.String(),
		LatestVersion:  canonicalVer,
		StagedPath:     stagedPath,
		BadgeText:      fmt.Sprintf("⬆ Update %s Ready", canonicalVer),
	})
	return stagedPath, nil
}

func (s *Service) setStatusLocked(ev StatusEvent) {
	s.status = ev
	s.eventBus.Emit(TopicUpdateStatus, ev)
}

// failLocked emits a sanitized error status and returns err unchanged. The StatusEvent only carries a
// user-facing category (never filesystem paths or raw dependency errors); the full detail stays in err.
func (s *Service) failLocked(fallbackCategory string, err error) error {
	s.setStatusLocked(StatusEvent{
		State:          StateError,
		CurrentVersion: s.currentSemVer.String(),
		Error:          userFacingCategory(err, fallbackCategory),
	})
	return err
}

func userFacingCategory(err error, fallback string) string {
	switch {
	case errors.Is(err, ErrInvalidSignature), errors.Is(err, ErrMissingSignature):
		return "Update signature verification failed"
	case errors.Is(err, ErrChecksumMismatch):
		return "Update integrity check failed"
	case errors.Is(err, ErrVersionDowngrade):
		return "Update rejected: release is older than the installed version"
	case errors.Is(err, ErrPlatformNotSupported):
		return "No update is available for this platform"
	case errors.Is(err, ErrUpdateNotReady):
		return "No verified update is ready to apply"
	case errors.Is(err, ErrInsecureURL):
		return "Update source must use https"
	default:
		return fallback
	}
}

// requireHTTPS rejects every URL that is not an absolute https:// URL.
func requireHTTPS(rawURL string) error {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" || !strings.EqualFold(parsed.Scheme, "https") {
		return ErrInsecureURL
	}
	return nil
}

func verifyManifestPayload(pubKey ed25519.PublicKey, signed SignedManifest) (ReleaseManifest, SemVer, error) {
	if len(signed.RawManifest) == 0 {
		return ReleaseManifest{}, SemVer{}, ErrMissingSignature
	}
	if len(signed.Signature) == 0 {
		return ReleaseManifest{}, SemVer{}, ErrMissingSignature
	}
	if len(signed.Signature) != ed25519.SignatureSize || !ed25519.Verify(pubKey, signed.RawManifest, signed.Signature) {
		return ReleaseManifest{}, SemVer{}, ErrInvalidSignature
	}

	var manifest ReleaseManifest
	if err := json.Unmarshal(signed.RawManifest, &manifest); err != nil {
		return ReleaseManifest{}, SemVer{}, fmt.Errorf("%w: malformed manifest JSON: %v", ErrInvalidConfig, err)
	}

	ver, err := ParseSemVer(manifest.Version)
	if err != nil {
		return ReleaseManifest{}, SemVer{}, err
	}
	return manifest, ver, nil
}

func findArtifactForPlatform(artifacts []PlatformArtifact, goos, goarch string) (PlatformArtifact, bool) {
	for _, a := range artifacts {
		if strings.EqualFold(strings.TrimSpace(a.OS), goos) && strings.EqualFold(strings.TrimSpace(a.Arch), goarch) {
			return a, true
		}
	}
	return PlatformArtifact{}, false
}

func validateArtifactMetadata(a PlatformArtifact) ([sha256.Size]byte, error) {
	var digest [sha256.Size]byte
	if err := requireHTTPS(a.URL); err != nil {
		return digest, fmt.Errorf("artifact URL: %w", err)
	}
	if len(a.Signature) == 0 {
		return digest, ErrMissingSignature
	}
	if len(a.Signature) != ed25519.SignatureSize {
		return digest, ErrInvalidSignature
	}
	decoded, err := hex.DecodeString(strings.TrimSpace(a.SHA256))
	if err != nil || len(decoded) != sha256.Size {
		return digest, ErrChecksumMismatch
	}
	copy(digest[:], decoded)
	return digest, nil
}

func verifyBinaryPayload(
	pubKey ed25519.PublicKey,
	data []byte,
	expectedDigest [sha256.Size]byte,
	signature []byte,
	expectedSize int64,
) error {
	if expectedSize > 0 && int64(len(data)) != expectedSize {
		return ErrChecksumMismatch
	}
	actualDigest := sha256.Sum256(data)
	if subtle.ConstantTimeCompare(actualDigest[:], expectedDigest[:]) != 1 {
		return ErrChecksumMismatch
	}
	if len(signature) == 0 {
		return ErrMissingSignature
	}
	if len(signature) != ed25519.SignatureSize || !ed25519.Verify(pubKey, data, signature) {
		return ErrInvalidSignature
	}
	return nil
}

func writeStagedBinaryAtomic(stagingDir, targetOS, canonicalVersion string, data []byte) (string, error) {
	if err := os.MkdirAll(stagingDir, 0o750); err != nil {
		return "", err
	}

	var randBuf [16]byte
	if _, err := rand.Read(randBuf[:]); err != nil {
		return "", err
	}
	tmpPath := filepath.Join(stagingDir, ".stage-"+hex.EncodeToString(randBuf[:])+".tmp")

	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	cleanup := func() {
		_ = os.Remove(tmpPath)
	}

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		cleanup()
		return "", err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		cleanup()
		return "", err
	}
	if err := f.Chmod(0o755); err != nil {
		_ = f.Close()
		cleanup()
		return "", err
	}
	if err := f.Close(); err != nil {
		cleanup()
		return "", err
	}

	binaryName := "braindump-" + canonicalVersion
	if strings.EqualFold(targetOS, "windows") {
		binaryName += ".exe"
	}
	finalPath := filepath.Join(stagingDir, binaryName)

	if err := os.Rename(tmpPath, finalPath); err != nil {
		cleanup()
		return "", err
	}
	return finalPath, nil
}
