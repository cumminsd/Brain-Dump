package system

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/darin/braindump/internal/adapters/pathguard"
	"github.com/darin/braindump/internal/fsutil"
	"github.com/darin/braindump/internal/ports"
)

// RealClock provides UTC wall-clock timestamps in production.
type RealClock struct{}

func NewRealClock() RealClock {
	return RealClock{}
}

func (RealClock) Now() time.Time {
	return time.Now()
}

// CommandRunner starts an external command without waiting for it to finish.
type CommandRunner interface {
	Run(ctx context.Context, name string, args ...string) error
}

// ExecCommandRunner launches commands with os/exec and reaps them in the background.
type ExecCommandRunner struct{}

func (ExecCommandRunner) Run(_ context.Context, name string, args ...string) error {
	// Detach from the RPC request context so Wails cancelling ctx on return does not kill the launched app.
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }() // reap to avoid zombie launcher processes
	return nil
}

// launcherCommand returns the OS default-handler launcher for target on goos.
func launcherCommand(goos, target string) (string, []string) {
	switch goos {
	case "darwin":
		return "open", []string{target}
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", target}
	default:
		return "xdg-open", []string{target}
	}
}

// OSBrowserOpener opens validated http/https URLs using the host OS launcher.
type OSBrowserOpener struct {
	runner CommandRunner
	goos   string
}

// NewOSBrowserOpener returns an opener that launches real OS processes.
func NewOSBrowserOpener() OSBrowserOpener {
	return OSBrowserOpener{runner: ExecCommandRunner{}, goos: runtime.GOOS}
}

// NewOSBrowserOpenerWithRunner returns an opener using an injected runner and platform.
func NewOSBrowserOpenerWithRunner(runner CommandRunner, goos string) (OSBrowserOpener, error) {
	if runner == nil {
		return OSBrowserOpener{}, errors.New("command runner must not be nil")
	}
	return OSBrowserOpener{runner: runner, goos: goos}, nil
}

// OpenURL validates rawURL and launches its canonical form.
func (o OSBrowserOpener) OpenURL(ctx context.Context, rawURL string) error {
	if err := ports.ValidateExternalURL(rawURL); err != nil {
		return err
	}
	canonical, err := ports.CanonicalExternalURL(rawURL)
	if err != nil {
		return err
	}
	name, args := launcherCommand(o.goos, canonical)
	return o.runner.Run(ctx, name, args...)
}

// OSExternalFileOpener opens Mind-confined asset files in the OS default handler.
type OSExternalFileOpener struct {
	mindRootDir string
	runner      CommandRunner
	goos        string
}

// NewOSExternalFileOpener initializes an ExternalFileOpener rooted at mindRootDir.
func NewOSExternalFileOpener(mindRootDir string) (*OSExternalFileOpener, error) {
	return NewOSExternalFileOpenerWithRunner(mindRootDir, ExecCommandRunner{}, runtime.GOOS)
}

// NewOSExternalFileOpenerWithRunner is NewOSExternalFileOpener with an injected runner and platform.
func NewOSExternalFileOpenerWithRunner(mindRootDir string, runner CommandRunner, goos string) (*OSExternalFileOpener, error) {
	if runner == nil {
		return nil, errors.New("command runner must not be nil")
	}
	canonicalRoot, err := pathguard.CanonicalRoot(mindRootDir)
	if err != nil {
		return nil, fmt.Errorf("resolve Mind root: %w", err)
	}
	return &OSExternalFileOpener{mindRootDir: canonicalRoot, runner: runner, goos: goos}, nil
}

// OpenFile opens mindRelPath in the OS default application after verifying that the
// physical path (symlinks resolved) stays inside the Mind root and the file exists.
func (o *OSExternalFileOpener) OpenFile(ctx context.Context, mindRelPath string) error {
	return o.OpenFileWithApp(ctx, mindRelPath, "")
}

// OpenFileWithApp opens mindRelPath with a custom application binary/bundle when appPath is
// non-empty, or falls back to the OS default handler when appPath is empty.
func (o *OSExternalFileOpener) OpenFileWithApp(ctx context.Context, mindRelPath, appPath string) error {
	cleanRel, err := ports.NormalizeMindPath(mindRelPath, ports.WriteScopeUser, false)
	if err != nil {
		return err
	}
	absTarget, err := pathguard.Resolve(o.mindRootDir, cleanRel)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(absTarget); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ports.ErrFileNotFound
		}
		return err
	}
	trimmedApp := strings.TrimSpace(appPath)
	if trimmedApp == "" {
		name, args := launcherCommand(o.goos, absTarget)
		return o.runner.Run(ctx, name, args...)
	}
	if _, err := os.Stat(trimmedApp); err != nil {
		return fmt.Errorf("configured external application not found (%s): %w", trimmedApp, err)
	}
	if o.goos == "darwin" && strings.HasSuffix(strings.ToLower(trimmedApp), ".app") {
		return o.runner.Run(ctx, "open", "-a", trimmedApp, absTarget)
	}
	return o.runner.Run(ctx, trimmedApp, absTarget)
}

// SecretCipher encrypts and decrypts the secret store payload at rest.
type SecretCipher interface {
	Seal(plaintext []byte) ([]byte, error)
	Open(sealed []byte) ([]byte, error)
}

type aesGCMCipher struct {
	aead cipher.AEAD
}

// NewAESGCMCipher returns an AES-256-GCM SecretCipher. key must be exactly 32 bytes.
func NewAESGCMCipher(key []byte) (SecretCipher, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("AES-256-GCM key must be 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &aesGCMCipher{aead: aead}, nil
}

// Seal returns nonce || ciphertext with a fresh random nonce.
func (c *aesGCMCipher) Seal(plaintext []byte) ([]byte, error) {
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}
	return c.aead.Seal(nonce, nonce, plaintext, nil), nil
}

func (c *aesGCMCipher) Open(sealed []byte) ([]byte, error) {
	ns := c.aead.NonceSize()
	if len(sealed) < ns+c.aead.Overhead() {
		return nil, errors.New("sealed secret store is truncated")
	}
	plain, err := c.aead.Open(nil, sealed[:ns], sealed[ns:], nil)
	if err != nil {
		return nil, fmt.Errorf("decrypt secret store: %w", err)
	}
	return plain, nil
}

// LocalVaultSecretStore stores credentials in a restricted 0600 file inside AppDataDir
// until OS keyring integration is wired in. When constructed with a SecretCipher the file
// is encrypted at rest; otherwise it holds plain JSON.
type LocalVaultSecretStore struct {
	mu       sync.Mutex
	dir      string
	filePath string
	cipher   SecretCipher // nil means plaintext JSON
}

// NewLocalVaultSecretStore creates a plaintext (0600) store under appDataDir.
func NewLocalVaultSecretStore(appDataDir string) (*LocalVaultSecretStore, error) {
	if err := os.MkdirAll(appDataDir, 0o700); err != nil {
		return nil, fmt.Errorf("initialize secret store dir: %w", err)
	}
	return &LocalVaultSecretStore{
		dir:      appDataDir,
		filePath: filepath.Join(appDataDir, "secrets.json"),
	}, nil
}

// NewLocalVaultSecretStoreWithCipher creates a store that encrypts secrets.json at rest.
func NewLocalVaultSecretStoreWithCipher(appDataDir string, c SecretCipher) (*LocalVaultSecretStore, error) {
	if c == nil {
		return nil, errors.New("secret cipher must not be nil")
	}
	s, err := NewLocalVaultSecretStore(appDataDir)
	if err != nil {
		return nil, err
	}
	s.cipher = c
	return s, nil
}

func (s *LocalVaultSecretStore) readAllLocked() (map[string]string, error) {
	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return make(map[string]string), nil
		}
		return nil, err
	}
	if s.cipher != nil {
		if raw, err = s.cipher.Open(raw); err != nil {
			return nil, err
		}
	}
	out := make(map[string]string)
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("corrupt secret store: %w", err)
	}
	return out, nil
}

// writeAllLocked writes via an exclusive, randomly named 0600 temp file, fsync, and atomic rename.
func (s *LocalVaultSecretStore) writeAllLocked(data map[string]string) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if s.cipher != nil {
		if payload, err = s.cipher.Seal(payload); err != nil {
			return err
		}
	}

	var randBuf [16]byte
	if _, err := rand.Read(randBuf[:]); err != nil {
		return fmt.Errorf("generate staging name: %w", err)
	}
	tmp := filepath.Join(s.dir, ".secrets-"+hex.EncodeToString(randBuf[:])+".tmp")

	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open staging file: %w", err)
	}
	fail := func(op string, err error) error {
		_ = f.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("%s: %w", op, err)
	}
	if _, err := f.Write(payload); err != nil {
		return fail("write staging file", err)
	}
	if err := f.Sync(); err != nil {
		return fail("fsync staging file", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("close staging file: %w", err)
	}
	if err := fsutil.RenameWithRetry(tmp, s.filePath); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("atomic rename: %w", err)
	}
	return nil
}

func (s *LocalVaultSecretStore) GetSecret(_ context.Context, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.readAllLocked()
	if err != nil {
		return "", err
	}
	val, ok := m[key]
	if !ok {
		return "", ports.ErrSecretNotFound
	}
	return val, nil
}

func (s *LocalVaultSecretStore) SetSecret(_ context.Context, key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.readAllLocked()
	if err != nil {
		return err
	}
	m[key] = value
	return s.writeAllLocked(m)
}

func (s *LocalVaultSecretStore) DeleteSecret(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.readAllLocked()
	if err != nil {
		return err
	}
	delete(m, key)
	return s.writeAllLocked(m)
}
