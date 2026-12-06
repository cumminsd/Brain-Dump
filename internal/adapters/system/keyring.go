package system

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/zalando/go-keyring"
)

const (
	// DefaultKeyringService is the OS keychain service name for Brain Dump's vault sealing key.
	DefaultKeyringService = "braindump"
	// DefaultKeyringAccount is the OS keychain account name for Brain Dump's vault sealing key.
	DefaultKeyringAccount = "vault-sealing-key"

	sealingKeyBytes = 32
)

// ErrKeyringNotFound indicates the requested item does not exist in the OS keychain.
var ErrKeyringNotFound = errors.New("keyring item not found")

// KeyringBackend abstracts OS keychain get/set operations for dependency injection.
type KeyringBackend interface {
	Get(service, user string) (string, error)
	Set(service, user, password string) error
}

type osKeyringBackend struct{}

// NewOSKeyringBackend returns a KeyringBackend backed by the host OS keychain
// (macOS Keychain, Windows Credential Manager, or Linux Secret Service).
func NewOSKeyringBackend() KeyringBackend {
	return osKeyringBackend{}
}

func (osKeyringBackend) Get(service, user string) (string, error) {
	val, err := keyring.Get(service, user)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrKeyringNotFound
	}
	return val, err
}

func (osKeyringBackend) Set(service, user, password string) error {
	return keyring.Set(service, user, password)
}

// LoadOrCreateSealingKey loads a 32-byte AES-256-GCM sealing key from backend,
// or generates and stores a new one if none exists yet.
func LoadOrCreateSealingKey(backend KeyringBackend, service, account string) ([]byte, error) {
	if backend == nil {
		return nil, errors.New("keyring backend must not be nil")
	}
	if strings.TrimSpace(service) == "" {
		return nil, errors.New("keyring service must not be empty")
	}
	if strings.TrimSpace(account) == "" {
		return nil, errors.New("keyring account must not be empty")
	}

	raw, err := backend.Get(service, account)
	if err == nil {
		key, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
		if decErr != nil {
			return nil, fmt.Errorf("decode keyring sealing key: %w", decErr)
		}
		if len(key) != sealingKeyBytes {
			return nil, fmt.Errorf("keyring sealing key must be %d bytes, got %d", sealingKeyBytes, len(key))
		}
		return key, nil
	}
	if !errors.Is(err, ErrKeyringNotFound) {
		return nil, fmt.Errorf("read keyring sealing key: %w", err)
	}

	key := make([]byte, sealingKeyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate sealing key: %w", err)
	}
	if err := backend.Set(service, account, base64.StdEncoding.EncodeToString(key)); err != nil {
		clear(key)
		return nil, fmt.Errorf("store sealing key in keyring: %w", err)
	}
	return key, nil
}

// NewKeychainSealedSecretStore opens an encrypted LocalVaultSecretStore under appDataDir
// using a 32-byte sealing key stored in backend.
func NewKeychainSealedSecretStore(appDataDir string, backend KeyringBackend, service, account string) (*LocalVaultSecretStore, error) {
	sealingKey, err := LoadOrCreateSealingKey(backend, service, account)
	if err != nil {
		return nil, err
	}
	defer clear(sealingKey)

	cipher, err := NewAESGCMCipher(sealingKey)
	if err != nil {
		return nil, err
	}
	return NewLocalVaultSecretStoreWithCipher(appDataDir, cipher)
}
