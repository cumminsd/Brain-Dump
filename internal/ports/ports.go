package ports

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"time"
)

var (
	// ErrPathOutsideMind indicates an attempted path traversal escaping the Mind root.
	ErrPathOutsideMind = errors.New("path escapes Mind root boundary")
	// ErrProtectedEventsDir indicates an unauthorized write/move into or out of events/.
	ErrProtectedEventsDir = errors.New("events/ directory is a protected lockbox")
	// ErrProtectedSystemDir indicates an unauthorized write/move into .braindump/.
	ErrProtectedSystemDir = errors.New(".braindump/ directory is a protected system directory")
	// ErrFileNotFound indicates a requested file does not exist inside the Mind.
	ErrFileNotFound = errors.New("file not found")
	// ErrSecretNotFound indicates a required credential or key is missing in SecretStore.
	ErrSecretNotFound = errors.New("required secret not found")
	// ErrDisallowedURLScheme indicates an external URL did not use http or https.
	ErrDisallowedURLScheme = errors.New("external URL must use http or https scheme")
	// ErrDisallowedURLHost indicates an external URL targets a disallowed local/private host.
	ErrDisallowedURLHost = errors.New("external URL host is not allowed")
)

// WriteScope identifies which subsystem is mutating a Mind path.
type WriteScope int

const (
	WriteScopeUser WriteScope = iota
	WriteScopeEventEngine
	WriteScopeSystem
)

// NormalizeMindPath validates that a relative path stays strictly inside the Mind root
// and enforces the guarded events/ lockbox invariant on mutations.
func NormalizeMindPath(rel string, scope WriteScope, isMutating bool) (string, error) {
	trimmed := strings.TrimSpace(rel)
	if trimmed == "" {
		return "", ErrPathOutsideMind
	}
	normalizedSlashes := strings.ReplaceAll(trimmed, "\\", "/")
	if strings.HasPrefix(normalizedSlashes, "/") {
		return "", ErrPathOutsideMind
	}

	cleaned := path.Clean(normalizedSlashes)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", ErrPathOutsideMind
	}

	if isMutating && (cleaned == "events" || strings.HasPrefix(cleaned, "events/")) {
		if scope != WriteScopeEventEngine && scope != WriteScopeSystem {
			return "", ErrProtectedEventsDir
		}
	}
	if isMutating && (cleaned == ".braindump" || strings.HasPrefix(cleaned, ".braindump/")) {
		if scope != WriteScopeSystem {
			return "", ErrProtectedSystemDir
		}
	}

	return cleaned, nil
}

// NormalizeEventPath validates that rel is a Markdown file inside the guarded events/ directory.
func NormalizeEventPath(rel string) (string, error) {
	cleaned, err := NormalizeMindPath(rel, WriteScopeEventEngine, true)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(cleaned, "events/") || !strings.HasSuffix(strings.ToLower(cleaned), ".md") {
		return "", ErrProtectedEventsDir
	}
	return cleaned, nil
}

// ValidateExternalURL enforces the http/https scheme invariant for external links.
func ValidateExternalURL(rawURL string) error {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" {
		return ErrDisallowedURLScheme
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return ErrDisallowedURLScheme
	}
	return nil
}

// CanonicalExternalURL returns the re-serialized form of a validated http/https URL,
// so launchers never receive the caller's raw (possibly padded or oddly cased) string.
func CanonicalExternalURL(rawURL string) (string, error) {
	if err := ValidateExternalURL(rawURL); err != nil {
		return "", err
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", ErrDisallowedURLScheme
	}
	return parsed.String(), nil
}

// ValidatePublicExternalURL validates an http/https URL and rejects loopback, private,
// link-local, and multicast hosts to mitigate SSRF.
func ValidatePublicExternalURL(rawURL string) (string, error) {
	canonical, err := CanonicalExternalURL(rawURL)
	if err != nil {
		return "", err
	}
	parsed, err := url.Parse(canonical)
	if err != nil {
		return "", ErrDisallowedURLScheme
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return "", ErrDisallowedURLHost
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
			addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
			return "", ErrDisallowedURLHost
		}
	}
	return canonical, nil
}

// Clock provides deterministic current time access.
type Clock interface {
	Now() time.Time
}

// FileEntry summarizes a file inside a Mind.
type FileEntry struct {
	RelPath   string
	SizeBytes int64
	ModTime   time.Time
}

// MindFS defines confined, atomic filesystem operations within a single Mind root.
type MindFS interface {
	ReadFile(ctx context.Context, relPath string) ([]byte, error)
	// OpenReader streams a file without loading it fully into memory; callers must Close it.
	OpenReader(ctx context.Context, relPath string) (io.ReadCloser, error)
	WriteFileAtomic(ctx context.Context, relPath string, data []byte, scope WriteScope) error
	Rename(ctx context.Context, oldRelPath, newRelPath string, scope WriteScope) error
	Remove(ctx context.Context, relPath string, scope WriteScope) error
	ListFiles(ctx context.Context) ([]FileEntry, error)
	CreateDir(ctx context.Context, relDir string, scope WriteScope) error
	RemoveDir(ctx context.Context, relDir string, scope WriteScope) error
	ListDirs(ctx context.Context) ([]string, error)
}

// MindFSFactory creates a confined MindFS rooted at mindRootDir.
type MindFSFactory func(mindRootDir string) (MindFS, error)

// SecretStore manages sensitive credentials and encryption keys outside plain config files.
type SecretStore interface {
	GetSecret(ctx context.Context, key string) (string, error)
	SetSecret(ctx context.Context, key, value string) error
	DeleteSecret(ctx context.Context, key string) error
}

// WindowEventBus broadcasts real-time events across panes and windows.
type WindowEventBus interface {
	Emit(topic string, payload any)
	Subscribe(topic string, handler func(payload any)) (unsubscribe func())
}

// BrowserOpener opens validated http/https URLs in the OS default browser.
type BrowserOpener interface {
	OpenURL(ctx context.Context, rawURL string) error
}

// IsTransientLockFile reports whether relPath is an Office/OS temporary lock file
// (such as Microsoft Office "~$..." or LibreOffice ".~lock....#") that must be
// ignored during listing, indexing, watching, and syncing.
func IsTransientLockFile(relPath string) bool {
	base := path.Base(strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/"))
	return strings.HasPrefix(base, "~$") || strings.HasPrefix(base, ".~lock.")
}
