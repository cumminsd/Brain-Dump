package remote

import (
	"context"
	"errors"
	"path"
	"strings"
	"time"

	"github.com/darin/braindump/internal/crypto"
)

var (
	// ErrObjectNotFound indicates the requested object key does not exist remotely.
	ErrObjectNotFound = errors.New("remote: object not found")
	// ErrManifestConflict indicates the remote manifest ETag/revision changed concurrently.
	ErrManifestConflict = errors.New("remote: manifest CAS conflict")
	// ErrInvalidRemoteKey indicates an empty, traversal, or protected remote key.
	ErrInvalidRemoteKey = errors.New("remote: invalid or protected object key")
)

// RemoteFileEntry describes a single synced file or tombstone in RemoteManifest.
// When E2EE is enabled, SHA256 and SizeBytes are zeroed and stored encrypted in EncryptedMeta.
type RemoteFileEntry struct {
	ObjectKey     string    `json:"objectKey"`
	SHA256        string    `json:"sha256,omitempty"`
	SizeBytes     int64     `json:"sizeBytes,omitempty"`
	EncryptedMeta string    `json:"encryptedMeta,omitempty"`
	UpdatedAt     time.Time `json:"updatedAt"`
	Deleted       bool      `json:"deleted,omitempty"`
}

// RemoteManifest is the atomic state index stored on the remote backend.
type RemoteManifest struct {
	Version     int                        `json:"version"`
	MindID      string                     `json:"mindId,omitempty"`
	E2EEEnabled bool                       `json:"e2eeEnabled,omitempty"`
	WrappedKey  *crypto.WrappedKey         `json:"wrappedKey,omitempty"`
	UpdatedAt   time.Time                  `json:"updatedAt"`
	Files       map[string]RemoteFileEntry `json:"files"`
}

// RemoteStore abstracts object and CAS manifest operations over Blob or Git backends.
type RemoteStore interface {
	PutObject(ctx context.Context, key string, data []byte) error
	GetObject(ctx context.Context, key string) ([]byte, error)
	DeleteObject(ctx context.Context, key string) error
	ObjectExists(ctx context.Context, key string) (bool, error)
	GetManifest(ctx context.Context) (RemoteManifest, string, error)
	PutManifestCAS(ctx context.Context, manifest RemoteManifest, expectedETag string) (string, error)
}

// validateRemoteKey rejects empty, absolute, traversal, .git/, and .braindump/ keys.
func validateRemoteKey(key string) (string, error) {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return "", ErrInvalidRemoteKey
	}
	slashed := strings.ReplaceAll(trimmed, "\\", "/")
	if strings.HasPrefix(slashed, "/") {
		return "", ErrInvalidRemoteKey
	}
	for _, seg := range strings.Split(slashed, "/") {
		if seg == ".." {
			return "", ErrInvalidRemoteKey
		}
	}
	cleaned := path.Clean(slashed)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", ErrInvalidRemoteKey
	}
	if cleaned == ".git" || strings.HasPrefix(cleaned, ".git/") {
		return "", ErrInvalidRemoteKey
	}
	return cleaned, nil
}
