// Package crypto provides client-side end-to-end encryption primitives for Mind sync:
// random 256-bit master key generation, Argon2id passphrase key wrapping,
// AES-256-GCM payload and path encryption, and SecretStore-backed key management.
package crypto

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/darin/braindump/internal/ports"
	"golang.org/x/crypto/argon2"
)

const (
	// MasterKeySize is the required byte length for AES-256 master keys.
	MasterKeySize = 32

	saltSize  = 16
	nonceSize = 12

	defaultArgonTime    uint32 = 3
	defaultArgonMemory  uint32 = 64 * 1024
	defaultArgonThreads uint8  = 4
)

var (
	// ErrInvalidKeyLength indicates a key is not 32 bytes.
	ErrInvalidKeyLength = errors.New("master key must be exactly 32 bytes")
	// ErrInvalidPassphrase indicates an empty passphrase, wrong passphrase, or tampered wrapped key.
	ErrInvalidPassphrase = errors.New("invalid passphrase or corrupted wrapped key")
	// ErrKeyUnavailable indicates a required key is missing or empty in SecretStore.
	ErrKeyUnavailable = errors.New("encryption key unavailable")
	// ErrDecryptionFailed indicates ciphertext authentication or framing failed.
	ErrDecryptionFailed = errors.New("decryption failed")
	// ErrInvalidMindID indicates an empty or whitespace-only mind ID.
	ErrInvalidMindID = errors.New("mind ID must not be empty")
)

// WrappedKey holds an Argon2id-derived AES-256-GCM encrypted master key and its KDF parameters.
type WrappedKey struct {
	Salt       []byte `json:"salt"`
	Nonce      []byte `json:"nonce"`
	Ciphertext []byte `json:"ciphertext"`
	Time       uint32 `json:"time"`
	Memory     uint32 `json:"memory"`
	Threads    uint8  `json:"threads"`
}

// GenerateMasterKey returns a cryptographically random 32-byte master key.
func GenerateMasterKey() ([]byte, error) {
	return randomBytes(MasterKeySize)
}

// WrapMasterKey derives a key-encryption key from passphrase using Argon2id and a random 16-byte salt,
// then wraps masterKey using AES-256-GCM.
func WrapMasterKey(masterKey []byte, passphrase string) (WrappedKey, error) {
	if len(masterKey) != MasterKeySize {
		return WrappedKey{}, ErrInvalidKeyLength
	}
	if passphrase == "" {
		return WrappedKey{}, ErrInvalidPassphrase
	}

	salt, err := randomBytes(saltSize)
	if err != nil {
		return WrappedKey{}, err
	}
	kek := argon2.IDKey([]byte(passphrase), salt, defaultArgonTime, defaultArgonMemory, defaultArgonThreads, MasterKeySize)

	gcm, err := newGCM(kek)
	if err != nil {
		return WrappedKey{}, err
	}
	nonce, err := randomBytes(nonceSize)
	if err != nil {
		return WrappedKey{}, err
	}
	ct := gcm.Seal(nil, nonce, masterKey, nil)

	return WrappedKey{
		Salt:       salt,
		Nonce:      nonce,
		Ciphertext: ct,
		Time:       defaultArgonTime,
		Memory:     defaultArgonMemory,
		Threads:    defaultArgonThreads,
	}, nil
}

// UnwrapMasterKey derives the key-encryption key from passphrase and unwraps wrapped.
// Returns ErrInvalidPassphrase on wrong passphrase or tampered ciphertext.
func UnwrapMasterKey(wrapped WrappedKey, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, ErrInvalidPassphrase
	}
	if len(wrapped.Salt) != saltSize || len(wrapped.Nonce) != nonceSize || len(wrapped.Ciphertext) == 0 {
		return nil, ErrInvalidPassphrase
	}
	if wrapped.Time == 0 || wrapped.Memory == 0 || wrapped.Threads == 0 {
		return nil, ErrInvalidPassphrase
	}

	kek := argon2.IDKey([]byte(passphrase), wrapped.Salt, wrapped.Time, wrapped.Memory, wrapped.Threads, MasterKeySize)
	gcm, err := newGCM(kek)
	if err != nil {
		return nil, err
	}

	masterKey, err := gcm.Open(nil, wrapped.Nonce, wrapped.Ciphertext, nil)
	if err != nil {
		return nil, ErrInvalidPassphrase
	}
	if len(masterKey) != MasterKeySize {
		return nil, ErrInvalidPassphrase
	}
	return masterKey, nil
}

// Cipher provides AES-256-GCM encryption and decryption using a 32-byte master key.
// Cipher is safe for concurrent use by multiple goroutines.
type Cipher struct {
	gcm cipher.AEAD
}

// NewCipher constructs a Cipher from a 32-byte master key, failing fast on invalid lengths.
func NewCipher(masterKey []byte) (*Cipher, error) {
	if len(masterKey) != MasterKeySize {
		return nil, ErrInvalidKeyLength
	}
	gcm, err := newGCM(masterKey)
	if err != nil {
		return nil, err
	}
	return &Cipher{gcm: gcm}, nil
}

// Encrypt encrypts plaintext with a fresh random 12-byte nonce and returns nonce || ciphertext.
func (c *Cipher) Encrypt(plaintext []byte) ([]byte, error) {
	nonce, err := randomBytes(nonceSize)
	if err != nil {
		return nil, err
	}
	out := make([]byte, nonceSize, nonceSize+len(plaintext)+c.gcm.Overhead())
	copy(out, nonce)
	return c.gcm.Seal(out, nonce, plaintext, nil), nil
}

// Decrypt authenticates and decrypts a nonce || ciphertext payload produced by Encrypt.
func (c *Cipher) Decrypt(ciphertext []byte) ([]byte, error) {
	if len(ciphertext) < nonceSize+c.gcm.Overhead() {
		return nil, fmt.Errorf("%w: ciphertext too short", ErrDecryptionFailed)
	}
	nonce := ciphertext[:nonceSize]
	ct := ciphertext[nonceSize:]
	pt, err := c.gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDecryptionFailed, err)
	}
	return pt, nil
}

// EncryptString encrypts s and encodes the result as unpadded base64url for remote manifest paths.
func (c *Cipher) EncryptString(s string) (string, error) {
	ct, err := c.Encrypt([]byte(s))
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(ct), nil
}

// DecryptString decodes an unpadded base64url ciphertext and decrypts it back to the original string.
func (c *Cipher) DecryptString(encoded string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("%w: invalid base64url: %v", ErrDecryptionFailed, err)
	}
	pt, err := c.Decrypt(raw)
	if err != nil {
		return "", err
	}
	return string(pt), nil
}

// KeyManager persists and loads Mind master keys and wrapped keys via ports.SecretStore.
type KeyManager struct {
	secrets ports.SecretStore
}

// NewKeyManager constructs a KeyManager backed by secrets, failing fast if secrets is nil.
func NewKeyManager(secrets ports.SecretStore) (*KeyManager, error) {
	if secrets == nil {
		return nil, errors.New("SecretStore must not be nil")
	}
	return &KeyManager{secrets: secrets}, nil
}

// StoreMasterKey stores a base64-encoded 32-byte master key in SecretStore.
func (km *KeyManager) StoreMasterKey(ctx context.Context, mindID string, masterKey []byte) error {
	if len(masterKey) != MasterKeySize {
		return ErrInvalidKeyLength
	}
	keyName, err := mindSecretKey(mindID, "master_key")
	if err != nil {
		return err
	}
	encoded := base64.StdEncoding.EncodeToString(masterKey)
	return km.secrets.SetSecret(ctx, keyName, encoded)
}

// LoadMasterKey loads and decodes the 32-byte master key for mindID from SecretStore.
// Returns ErrKeyUnavailable if the key is missing or empty.
func (km *KeyManager) LoadMasterKey(ctx context.Context, mindID string) ([]byte, error) {
	keyName, err := mindSecretKey(mindID, "master_key")
	if err != nil {
		return nil, err
	}
	raw, err := km.secrets.GetSecret(ctx, keyName)
	if err != nil {
		if errors.Is(err, ports.ErrSecretNotFound) {
			return nil, ErrKeyUnavailable
		}
		return nil, fmt.Errorf("%w: %v", ErrKeyUnavailable, err)
	}
	if raw == "" {
		return nil, ErrKeyUnavailable
	}
	decoded, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(decoded) != MasterKeySize {
		return nil, fmt.Errorf("%w: malformed master key in SecretStore", ErrKeyUnavailable)
	}
	return decoded, nil
}

// StoreWrappedKey serializes wrapped as JSON and stores it in SecretStore.
func (km *KeyManager) StoreWrappedKey(ctx context.Context, mindID string, wrapped WrappedKey) error {
	keyName, err := mindSecretKey(mindID, "wrapped_key")
	if err != nil {
		return err
	}
	data, err := json.Marshal(wrapped)
	if err != nil {
		return fmt.Errorf("marshal wrapped key: %w", err)
	}
	return km.secrets.SetSecret(ctx, keyName, string(data))
}

// LoadWrappedKey loads and deserializes a WrappedKey for mindID from SecretStore.
// Returns ErrKeyUnavailable if the entry is missing or empty.
func (km *KeyManager) LoadWrappedKey(ctx context.Context, mindID string) (WrappedKey, error) {
	keyName, err := mindSecretKey(mindID, "wrapped_key")
	if err != nil {
		return WrappedKey{}, err
	}
	raw, err := km.secrets.GetSecret(ctx, keyName)
	if err != nil {
		if errors.Is(err, ports.ErrSecretNotFound) {
			return WrappedKey{}, ErrKeyUnavailable
		}
		return WrappedKey{}, fmt.Errorf("%w: %v", ErrKeyUnavailable, err)
	}
	if raw == "" {
		return WrappedKey{}, ErrKeyUnavailable
	}
	var wrapped WrappedKey
	if err := json.Unmarshal([]byte(raw), &wrapped); err != nil {
		return WrappedKey{}, fmt.Errorf("%w: malformed wrapped key JSON: %v", ErrKeyUnavailable, err)
	}
	return wrapped, nil
}

// DeleteMindKeys removes both master_key and wrapped_key for mindID from SecretStore.
func (km *KeyManager) DeleteMindKeys(ctx context.Context, mindID string) error {
	var errs []error
	for _, suffix := range []string{"master_key", "wrapped_key"} {
		keyName, err := mindSecretKey(mindID, suffix)
		if err != nil {
			return err
		}
		if err := km.secrets.DeleteSecret(ctx, keyName); err != nil && !errors.Is(err, ports.ErrSecretNotFound) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func mindSecretKey(mindID, suffix string) (string, error) {
	trimmed := strings.TrimSpace(mindID)
	if trimmed == "" {
		return "", ErrInvalidMindID
	}
	return "braindump/mind/" + trimmed + "/" + suffix, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm, nil
}

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return nil, err
	}
	return b, nil
}
