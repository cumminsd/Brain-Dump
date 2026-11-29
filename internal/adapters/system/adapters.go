package system

import (
	"context"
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

	"github.com/darin/braindump/internal/ports"
)

// RealClock provides UTC wall-clock timestamps in production.
type RealClock struct{}

func NewRealClock() RealClock {
	return RealClock{}
}

func (RealClock) Now() time.Time {
	return time.Now().UTC()
}

// OSBrowserOpener opens validated http/https URLs using the host OS launcher.
type OSBrowserOpener struct{}

func NewOSBrowserOpener() OSBrowserOpener {
	return OSBrowserOpener{}
}

func (OSBrowserOpener) OpenURL(ctx context.Context, rawURL string) error {
	if err := ports.ValidateExternalURL(rawURL); err != nil {
		return err
	}

	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "open", rawURL)
	case "windows":
		cmd = exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", rawURL)
	default:
		cmd = exec.CommandContext(ctx, "xdg-open", rawURL)
	}
	return cmd.Start()
}

// OSExternalFileOpener opens Mind-confined asset files in the OS default handler.
type OSExternalFileOpener struct {
	mindRootDir string
}

// NewOSExternalFileOpener initializes an ExternalFileOpener rooted at mindRootDir.
func NewOSExternalFileOpener(mindRootDir string) (*OSExternalFileOpener, error) {
	if strings.TrimSpace(mindRootDir) == "" {
		return nil, errors.New("mindRootDir must not be empty")
	}
	absRoot, err := filepath.Abs(mindRootDir)
	if err != nil {
		return nil, fmt.Errorf("resolve Mind root: %w", err)
	}
	return &OSExternalFileOpener{mindRootDir: absRoot}, nil
}

// OpenFile opens mindRelPath in the OS default application after verifying Mind confinement.
func (o *OSExternalFileOpener) OpenFile(ctx context.Context, mindRelPath string) error {
	cleanRel, err := ports.NormalizeMindPath(mindRelPath, ports.WriteScopeUser, false)
	if err != nil {
		return err
	}
	absTarget := filepath.Join(o.mindRootDir, filepath.FromSlash(cleanRel))
	relCheck, err := filepath.Rel(o.mindRootDir, absTarget)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return ports.ErrPathOutsideMind
	}

	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "open", absTarget)
	case "windows":
		cmd = exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", absTarget)
	default:
		cmd = exec.CommandContext(ctx, "xdg-open", absTarget)
	}
	return cmd.Start()
}

// LocalVaultSecretStore stores sensitive credentials in a restricted 0600 file inside AppDataDir
// until OS keyring integration is wired in Phase 5.
type LocalVaultSecretStore struct {
	mu       sync.Mutex
	filePath string
}

func NewLocalVaultSecretStore(appDataDir string) (*LocalVaultSecretStore, error) {
	if err := os.MkdirAll(appDataDir, 0o700); err != nil {
		return nil, fmt.Errorf("initialize secret store dir: %w", err)
	}
	return &LocalVaultSecretStore{
		filePath: filepath.Join(appDataDir, "secrets.json"),
	}, nil
}

func (s *LocalVaultSecretStore) readAllLocked() (map[string]string, error) {
	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return make(map[string]string), nil
		}
		return nil, err
	}
	out := make(map[string]string)
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("corrupt secret store: %w", err)
	}
	return out, nil
}

func (s *LocalVaultSecretStore) writeAllLocked(data map[string]string) error {
	encoded, err := json.Marshal(data)
	if err != nil {
		return err
	}
	tmp := s.filePath + ".tmp"
	if err := os.WriteFile(tmp, encoded, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.filePath)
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
