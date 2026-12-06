package system_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/darin/braindump/internal/adapters/system"
)

type fakeKeyringBackend struct {
	items  map[string]string
	getErr error
	setErr error
	sets   int
}

func newFakeKeyringBackend() *fakeKeyringBackend {
	return &fakeKeyringBackend{items: make(map[string]string)}
}

func (f *fakeKeyringBackend) key(service, user string) string {
	return service + "\x00" + user
}

func (f *fakeKeyringBackend) Get(service, user string) (string, error) {
	if f.getErr != nil {
		return "", f.getErr
	}
	v, ok := f.items[f.key(service, user)]
	if !ok {
		return "", system.ErrKeyringNotFound
	}
	return v, nil
}

func (f *fakeKeyringBackend) Set(service, user, password string) error {
	f.sets++
	if f.setErr != nil {
		return f.setErr
	}
	f.items[f.key(service, user)] = password
	return nil
}

func TestLoadOrCreateSealingKey_CreatesAndReusesKey(t *testing.T) {
	t.Parallel()
	backend := newFakeKeyringBackend()

	key1, err := system.LoadOrCreateSealingKey(backend, "braindump", "vault-sealing-key")
	if err != nil {
		t.Fatalf("first LoadOrCreateSealingKey: %v", err)
	}
	if len(key1) != 32 {
		t.Fatalf("len(key1) = %d, want 32", len(key1))
	}
	if backend.sets != 1 {
		t.Fatalf("backend.sets = %d, want 1", backend.sets)
	}

	key2, err := system.LoadOrCreateSealingKey(backend, "braindump", "vault-sealing-key")
	if err != nil {
		t.Fatalf("second LoadOrCreateSealingKey: %v", err)
	}
	if !bytes.Equal(key1, key2) {
		t.Fatal("expected second call to return the persisted sealing key")
	}
	if backend.sets != 1 {
		t.Fatalf("backend.sets = %d, want 1 (no extra Set on cache hit)", backend.sets)
	}
}

func TestLoadOrCreateSealingKey_FailFastValidationAndErrors(t *testing.T) {
	t.Parallel()

	t.Run("nil backend", func(t *testing.T) {
		t.Parallel()
		if _, err := system.LoadOrCreateSealingKey(nil, "braindump", "vault"); err == nil {
			t.Fatal("expected error for nil backend")
		}
	})

	t.Run("empty service or account", func(t *testing.T) {
		t.Parallel()
		b := newFakeKeyringBackend()
		if _, err := system.LoadOrCreateSealingKey(b, "", "vault"); err == nil {
			t.Fatal("expected error for empty service")
		}
		if _, err := system.LoadOrCreateSealingKey(b, "braindump", "  "); err == nil {
			t.Fatal("expected error for empty account")
		}
	})

	t.Run("keyring backend error", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("dbus unavailable")
		b := newFakeKeyringBackend()
		b.getErr = boom
		if _, err := system.LoadOrCreateSealingKey(b, "braindump", "vault"); !errors.Is(err, boom) {
			t.Fatalf("got %v, want %v", err, boom)
		}
		if b.sets != 0 {
			t.Fatalf("must not call Set on Get error, sets=%d", b.sets)
		}
	})

	t.Run("corrupt base64 in keyring", func(t *testing.T) {
		t.Parallel()
		b := newFakeKeyringBackend()
		b.items[b.key("braindump", "vault")] = "not-valid-base64!!!"
		if _, err := system.LoadOrCreateSealingKey(b, "braindump", "vault"); err == nil {
			t.Fatal("expected error for invalid base64")
		}
		if b.sets != 0 {
			t.Fatalf("must not overwrite corrupt key, sets=%d", b.sets)
		}
	})

	t.Run("wrong key length in keyring", func(t *testing.T) {
		t.Parallel()
		b := newFakeKeyringBackend()
		b.items[b.key("braindump", "vault")] = base64.StdEncoding.EncodeToString([]byte("short-key"))
		if _, err := system.LoadOrCreateSealingKey(b, "braindump", "vault"); err == nil {
			t.Fatal("expected error for wrong key length")
		}
		if b.sets != 0 {
			t.Fatalf("must not overwrite wrong-length key, sets=%d", b.sets)
		}
	})

	t.Run("keyring set error", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("keychain locked")
		b := newFakeKeyringBackend()
		b.setErr = boom
		if _, err := system.LoadOrCreateSealingKey(b, "braindump", "vault"); !errors.Is(err, boom) {
			t.Fatalf("got %v, want %v", err, boom)
		}
	})
}

func TestNewKeychainSealedSecretStore_EncryptsAtRestAndReopens(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	backend := newFakeKeyringBackend()
	ctx := context.Background()

	store, err := system.NewKeychainSealedSecretStore(dir, backend, "braindump", "vault-sealing-key")
	if err != nil {
		t.Fatalf("NewKeychainSealedSecretStore: %v", err)
	}
	if err := store.SetSecret(ctx, "openai_api_key", "sk-super-secret-value"); err != nil {
		t.Fatalf("SetSecret: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "secrets.json"))
	if err != nil {
		t.Fatalf("ReadFile secrets.json: %v", err)
	}
	if strings.Contains(string(raw), "sk-super-secret-value") || strings.Contains(string(raw), "openai_api_key") {
		t.Fatal("secrets.json must not contain plaintext keys or values")
	}

	reopened, err := system.NewKeychainSealedSecretStore(dir, backend, "braindump", "vault-sealing-key")
	if err != nil {
		t.Fatalf("reopen NewKeychainSealedSecretStore: %v", err)
	}
	got, err := reopened.GetSecret(ctx, "openai_api_key")
	if err != nil {
		t.Fatalf("GetSecret: %v", err)
	}
	if got != "sk-super-secret-value" {
		t.Fatalf("got %q, want %q", got, "sk-super-secret-value")
	}

	// Wrong key must fail fast (no plaintext fallback).
	otherStore, err := system.NewKeychainSealedSecretStore(dir, newFakeKeyringBackend(), "braindump", "vault-sealing-key")
	if err != nil {
		t.Fatalf("otherStore: %v", err)
	}
	if _, err := otherStore.GetSecret(ctx, "openai_api_key"); err == nil {
		t.Fatal("expected decryption failure with wrong keyring key")
	}
}
