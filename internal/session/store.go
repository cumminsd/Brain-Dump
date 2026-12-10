package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/darin/braindump/internal/fsutil"
)

// GlobalSessionStore persists global <AppDataDir>/ui-session.json state.
type GlobalSessionStore interface {
	LoadGlobalSession(ctx context.Context) (UISession, error)
	SaveGlobalSession(ctx context.Context, s UISession) error
}

// FileGlobalSessionStore writes <AppDataDir>/ui-session.json via atomic temp-file + fsync + rename.
type FileGlobalSessionStore struct {
	mu         sync.Mutex
	appDataDir string
	targetPath string
}

// NewFileGlobalSessionStore validates appDataDir and initializes the global session directory.
func NewFileGlobalSessionStore(appDataDir string) (*FileGlobalSessionStore, error) {
	if strings.TrimSpace(appDataDir) == "" {
		return nil, fmt.Errorf("%w: appDataDir must not be empty", ErrInvalidConfig)
	}
	absDir, err := filepath.Abs(appDataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve appDataDir: %w", err)
	}
	if err := os.MkdirAll(absDir, 0o750); err != nil {
		return nil, fmt.Errorf("create appDataDir: %w", err)
	}
	return &FileGlobalSessionStore{
		appDataDir: absDir,
		targetPath: filepath.Join(absDir, GlobalSessionFile),
	}, nil
}

func (s *FileGlobalSessionStore) LoadGlobalSession(_ context.Context) (UISession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	raw, err := os.ReadFile(s.targetPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return UISession{}, ErrNoSavedSession
		}
		return UISession{}, fmt.Errorf("read ui-session.json: %w", err)
	}

	var out UISession
	if err := json.Unmarshal(raw, &out); err != nil {
		return UISession{}, fmt.Errorf("parse ui-session.json: %w", err)
	}
	return out, nil
}

func (s *FileGlobalSessionStore) SaveGlobalSession(_ context.Context, session UISession) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(s.appDataDir, 0o750); err != nil {
		return fmt.Errorf("ensure appDataDir: %w", err)
	}

	encoded, err := json.MarshalIndent(session, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal ui-session.json: %w", err)
	}

	var randBuf [16]byte
	if _, err := rand.Read(randBuf[:]); err != nil {
		return fmt.Errorf("generate staging filename: %w", err)
	}
	tmpPath := filepath.Join(s.appDataDir, ".ui-session-"+hex.EncodeToString(randBuf[:])+".tmp")

	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return fmt.Errorf("open staging session file: %w", err)
	}

	cleanup := func() {
		_ = os.Remove(tmpPath)
	}

	if _, err := f.Write(encoded); err != nil {
		_ = f.Close()
		cleanup()
		return fmt.Errorf("write staging session file: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		cleanup()
		return fmt.Errorf("fsync staging session file: %w", err)
	}
	if err := f.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close staging session file: %w", err)
	}
	if err := fsutil.RenameWithRetry(tmpPath, s.targetPath); err != nil {
		cleanup()
		return fmt.Errorf("rename staging session file: %w", err)
	}
	return nil
}
