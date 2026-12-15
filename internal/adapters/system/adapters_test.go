package system_test

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/system"
	"github.com/darin/braindump/internal/ports"
)

type call struct {
	name string
	args []string
}

type fakeRunner struct {
	mu    sync.Mutex
	calls []call
	err   error
}

func (r *fakeRunner) Run(_ context.Context, name string, args ...string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, call{name, args})
	return r.err
}

func TestRealClock_ReturnsLocalNow(t *testing.T) {
	t.Parallel()
	before := time.Now().Add(-time.Second)
	got := system.NewRealClock().Now()
	if got.Location() != time.Local || got.Before(before) {
		t.Fatalf("unexpected clock value %v", got)
	}
}

func TestOSBrowserOpener_LauncherPerPlatform(t *testing.T) {
	t.Parallel()
	tests := []struct {
		goos     string
		wantName string
		wantArgs []string
	}{
		{"darwin", "open", []string{"https://example.com/a?b=1"}},
		{"windows", "rundll32", []string{"url.dll,FileProtocolHandler", "https://example.com/a?b=1"}},
		{"linux", "xdg-open", []string{"https://example.com/a?b=1"}},
	}
	for _, tc := range tests {
		t.Run(tc.goos, func(t *testing.T) {
			t.Parallel()
			runner := &fakeRunner{}
			opener, err := system.NewOSBrowserOpenerWithRunner(runner, tc.goos)
			if err != nil {
				t.Fatal(err)
			}
			if err := opener.OpenURL(context.Background(), "  https://example.com/a?b=1 "); err != nil {
				t.Fatal(err)
			}
			if len(runner.calls) != 1 || runner.calls[0].name != tc.wantName || strings.Join(runner.calls[0].args, "|") != strings.Join(tc.wantArgs, "|") {
				t.Fatalf("calls = %+v", runner.calls)
			}
		})
	}
}

func TestOSBrowserOpener_CanonicalizesURL(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{}
	opener, _ := system.NewOSBrowserOpenerWithRunner(runner, "linux")
	if err := opener.OpenURL(context.Background(), "HTTPS://Example.COM/path"); err != nil {
		t.Fatal(err)
	}
	if got := runner.calls[0].args[0]; got != "https://Example.COM/path" {
		t.Fatalf("launched %q", got)
	}
}

func TestOSBrowserOpener_RejectsDisallowedSchemeWithoutLaunching(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"file:///etc/passwd", "javascript:alert(1)", "ftp://x.test", "", "not a url", "--help"} {
		runner := &fakeRunner{}
		opener, _ := system.NewOSBrowserOpenerWithRunner(runner, "linux")
		if err := opener.OpenURL(context.Background(), raw); !errors.Is(err, ports.ErrDisallowedURLScheme) {
			t.Fatalf("%q: got %v, want ErrDisallowedURLScheme", raw, err)
		}
		if len(runner.calls) != 0 {
			t.Fatalf("%q: runner must not be invoked", raw)
		}
	}
}

func TestOSBrowserOpener_PropagatesRunnerError(t *testing.T) {
	t.Parallel()
	boom := errors.New("launch failed")
	opener, _ := system.NewOSBrowserOpenerWithRunner(&fakeRunner{err: boom}, "linux")
	if err := opener.OpenURL(context.Background(), "https://example.com"); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
}

func TestNewOSBrowserOpenerWithRunner_RejectsNilRunner(t *testing.T) {
	t.Parallel()
	if _, err := system.NewOSBrowserOpenerWithRunner(nil, "linux"); err == nil {
		t.Fatal("expected error")
	}
	if _, err := system.NewOSExternalFileOpenerWithRunner(t.TempDir(), nil, "linux"); err == nil {
		t.Fatal("expected error")
	}
}

func TestDefaultConstructors(t *testing.T) {
	t.Parallel()
	var _ ports.BrowserOpener = system.NewOSBrowserOpener()
	if _, err := system.NewOSExternalFileOpener(t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

func TestExecCommandRunner_StartsAndReportsMissingBinary(t *testing.T) {
	t.Parallel()
	r := system.ExecCommandRunner{}
	if err := r.Run(context.Background(), "definitely-not-a-real-binary-xyz"); err == nil {
		t.Fatal("expected error for missing binary")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	if err := r.Run(context.Background(), exe, "-test.run=^$"); err != nil {
		t.Fatalf("start failed: %v", err)
	}
}

func newOpener(t *testing.T, goos string) (*system.OSExternalFileOpener, *fakeRunner, string) {
	t.Helper()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	runner := &fakeRunner{}
	o, err := system.NewOSExternalFileOpenerWithRunner(root, runner, goos)
	if err != nil {
		t.Fatal(err)
	}
	return o, runner, root
}

func TestNewOSExternalFileOpener_Validation(t *testing.T) {
	t.Parallel()
	if _, err := system.NewOSExternalFileOpener(" "); err == nil {
		t.Fatal("expected error for blank root")
	}
	if _, err := system.NewOSExternalFileOpener(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected error for missing root")
	}
}

func TestOSExternalFileOpener_OpensConfinedFile(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ goos, name string }{{"darwin", "open"}, {"windows", "rundll32"}, {"linux", "xdg-open"}} {
		t.Run(tc.goos, func(t *testing.T) {
			t.Parallel()
			o, runner, root := newOpener(t, tc.goos)
			if err := os.MkdirAll(filepath.Join(root, "assets", "pdfs"), 0o750); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(root, "assets", "pdfs", "a.pdf")
			if err := os.WriteFile(target, []byte("%PDF"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := o.OpenFile(context.Background(), "assets/pdfs/a.pdf"); err != nil {
				t.Fatal(err)
			}
			if len(runner.calls) != 1 || runner.calls[0].name != tc.name || runner.calls[0].args[len(runner.calls[0].args)-1] != target {
				t.Fatalf("calls = %+v", runner.calls)
			}
		})
	}
}

func TestOSExternalFileOpener_RejectsEscapesAndMissing(t *testing.T) {
	t.Parallel()
	o, runner, root := newOpener(t, "linux")

	outside := t.TempDir()
	secret := filepath.Join(outside, "s.txt")
	_ = os.WriteFile(secret, []byte("x"), 0o600)
	if err := os.Symlink(outside, filepath.Join(root, "dirlink")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	_ = os.Symlink(secret, filepath.Join(root, "filelink"))

	for _, rel := range []string{"../x", "/etc/passwd", "", "dirlink/s.txt", "filelink"} {
		if err := o.OpenFile(context.Background(), rel); !errors.Is(err, ports.ErrPathOutsideMind) {
			t.Fatalf("%q: got %v, want ErrPathOutsideMind", rel, err)
		}
	}
	if err := o.OpenFile(context.Background(), "nope.pdf"); !errors.Is(err, ports.ErrFileNotFound) {
		t.Fatalf("got %v, want ErrFileNotFound", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("runner invoked for rejected paths: %+v", runner.calls)
	}
}

func TestOSExternalFileOpener_PropagatesRunnerError(t *testing.T) {
	t.Parallel()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	_ = os.WriteFile(filepath.Join(root, "a.txt"), nil, 0o600)
	boom := errors.New("nope")
	o, _ := system.NewOSExternalFileOpenerWithRunner(root, &fakeRunner{err: boom}, "linux")
	if err := o.OpenFile(context.Background(), "a.txt"); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
}

func TestOSExternalFileOpener_OpenFileWithApp(t *testing.T) {
	t.Parallel()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	target := filepath.Join(root, "assets", "powerpoint", "Deck.pptx")
	_ = os.MkdirAll(filepath.Dir(target), 0o750)
	_ = os.WriteFile(target, []byte("pptx"), 0o600)

	appBin := filepath.Join(t.TempDir(), "simpress.exe")
	_ = os.WriteFile(appBin, []byte("exe"), 0o700)

	winRunner := &fakeRunner{}
	oWin, _ := system.NewOSExternalFileOpenerWithRunner(root, winRunner, "windows")
	if err := oWin.OpenFileWithApp(context.Background(), "assets/powerpoint/Deck.pptx", appBin); err != nil {
		t.Fatalf("OpenFileWithApp windows failed: %v", err)
	}
	if len(winRunner.calls) != 1 || winRunner.calls[0].name != appBin || len(winRunner.calls[0].args) != 1 || winRunner.calls[0].args[0] != target {
		t.Fatalf("unexpected windows call: %+v", winRunner.calls)
	}

	macApp := filepath.Join(t.TempDir(), "Keynote.app")
	_ = os.MkdirAll(macApp, 0o750)
	macRunner := &fakeRunner{}
	oMac, _ := system.NewOSExternalFileOpenerWithRunner(root, macRunner, "darwin")
	if err := oMac.OpenFileWithApp(context.Background(), "assets/powerpoint/Deck.pptx", macApp); err != nil {
		t.Fatalf("OpenFileWithApp darwin .app failed: %v", err)
	}
	if len(macRunner.calls) != 1 || macRunner.calls[0].name != "open" || macRunner.calls[0].args[0] != "-a" || macRunner.calls[0].args[1] != macApp {
		t.Fatalf("unexpected darwin call: %+v", macRunner.calls)
	}

	if err := oWin.OpenFileWithApp(context.Background(), "assets/powerpoint/Deck.pptx", filepath.Join(t.TempDir(), "missing.exe")); err == nil {
		t.Fatal("expected error for missing custom external app path")
	}
}

// ---- LocalVaultSecretStore ----

func newKey(t *testing.T) []byte {
	t.Helper()
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		t.Fatal(err)
	}
	return k
}

func TestLocalVaultSecretStore_PlainRoundTripAndPermissions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	store, err := system.NewLocalVaultSecretStore(dir)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := store.GetSecret(ctx, "k"); !errors.Is(err, ports.ErrSecretNotFound) {
		t.Fatalf("got %v, want ErrSecretNotFound", err)
	}
	if err := store.SetSecret(ctx, "k", "v"); err != nil {
		t.Fatal(err)
	}
	if got, err := store.GetSecret(ctx, "k"); err != nil || got != "v" {
		t.Fatalf("got %q, %v", got, err)
	}
	if err := store.DeleteSecret(ctx, "k"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetSecret(ctx, "k"); !errors.Is(err, ports.ErrSecretNotFound) {
		t.Fatalf("got %v after delete", err)
	}

	info, err := os.Stat(filepath.Join(dir, "secrets.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("perm = %v, want 0600", info.Mode().Perm())
	}
}

func TestLocalVaultSecretStore_NoTempFilesLeftBehind(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, _ := system.NewLocalVaultSecretStore(dir)
	for i := 0; i < 5; i++ {
		if err := store.SetSecret(context.Background(), fmt.Sprintf("k%d", i), "v"); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "secrets.json" {
		t.Fatalf("unexpected dir contents: %v", entries)
	}
}

func TestLocalVaultSecretStore_EncryptedAtRest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	key := newKey(t)
	cipher, err := system.NewAESGCMCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	store, err := system.NewLocalVaultSecretStoreWithCipher(dir, cipher)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetSecret(ctx, "api-key", "s3cr3t-value"); err != nil {
		t.Fatal(err)
	}

	raw, _ := os.ReadFile(filepath.Join(dir, "secrets.json"))
	if strings.Contains(string(raw), "s3cr3t-value") || strings.Contains(string(raw), "api-key") {
		t.Fatalf("plaintext leaked to disk: %q", raw)
	}

	// A fresh store with the same key reads it back.
	again, _ := system.NewLocalVaultSecretStoreWithCipher(dir, cipher)
	if got, err := again.GetSecret(ctx, "api-key"); err != nil || got != "s3cr3t-value" {
		t.Fatalf("got %q, %v", got, err)
	}

	// A different key must fail loudly, never return empty success.
	otherCipher, _ := system.NewAESGCMCipher(newKey(t))
	wrong, _ := system.NewLocalVaultSecretStoreWithCipher(dir, otherCipher)
	if _, err := wrong.GetSecret(ctx, "api-key"); err == nil || errors.Is(err, ports.ErrSecretNotFound) {
		t.Fatalf("expected decrypt error, got %v", err)
	}
}

func TestLocalVaultSecretStore_RejectsTamperedAndCorruptFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("corrupt plaintext json", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "secrets.json"), []byte("{not json"), 0o600)
		store, _ := system.NewLocalVaultSecretStore(dir)
		if _, err := store.GetSecret(ctx, "k"); err == nil {
			t.Fatal("expected corrupt error")
		}
		if err := store.SetSecret(ctx, "k", "v"); err == nil {
			t.Fatal("expected corrupt error on set")
		}
		if err := store.DeleteSecret(ctx, "k"); err == nil {
			t.Fatal("expected corrupt error on delete")
		}
	})

	t.Run("tampered ciphertext", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		cipher, _ := system.NewAESGCMCipher(newKey(t))
		store, _ := system.NewLocalVaultSecretStoreWithCipher(dir, cipher)
		_ = store.SetSecret(ctx, "k", "v")
		path := filepath.Join(dir, "secrets.json")
		raw, _ := os.ReadFile(path)
		raw[len(raw)-1] ^= 0xff
		_ = os.WriteFile(path, raw, 0o600)
		if _, err := store.GetSecret(ctx, "k"); err == nil {
			t.Fatal("expected authentication failure")
		}
	})

	t.Run("plaintext file with cipher configured", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		plain, _ := system.NewLocalVaultSecretStore(dir)
		_ = plain.SetSecret(ctx, "k", "v")
		cipher, _ := system.NewAESGCMCipher(newKey(t))
		store, _ := system.NewLocalVaultSecretStoreWithCipher(dir, cipher)
		if _, err := store.GetSecret(ctx, "k"); err == nil {
			t.Fatal("must not silently accept an unencrypted store when a cipher is configured")
		}
	})
}

func TestLocalVaultSecretStore_ConstructorValidation(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "f")
	_ = os.WriteFile(file, nil, 0o600)
	if _, err := system.NewLocalVaultSecretStore(filepath.Join(file, "sub")); err == nil {
		t.Fatal("expected mkdir error")
	}
	if _, err := system.NewLocalVaultSecretStoreWithCipher(t.TempDir(), nil); err == nil {
		t.Fatal("expected error for nil cipher")
	}
	for _, n := range []int{0, 16, 31, 33} {
		if _, err := system.NewAESGCMCipher(make([]byte, n)); err == nil {
			t.Fatalf("expected error for %d-byte key", n)
		}
	}
}

func TestLocalVaultSecretStore_WriteFailureSurfaces(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "vault")
	store, err := system.NewLocalVaultSecretStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := store.SetSecret(context.Background(), "k", "v"); err == nil {
		t.Fatal("expected write error when directory is gone")
	}
}

func TestAESGCMCipher_RoundTripUsesFreshNonce(t *testing.T) {
	t.Parallel()
	c, _ := system.NewAESGCMCipher(newKey(t))
	a, _ := c.Seal([]byte("same"))
	b, _ := c.Seal([]byte("same"))
	if string(a) == string(b) {
		t.Fatal("nonce reuse: identical ciphertexts")
	}
	got, err := c.Open(a)
	if err != nil || string(got) != "same" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := c.Open([]byte("short")); err == nil {
		t.Fatal("expected error for truncated ciphertext")
	}
}

func TestLocalVaultSecretStore_ConcurrentWritersKeepAllKeys(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, _ := system.NewLocalVaultSecretStore(t.TempDir())
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := store.SetSecret(ctx, fmt.Sprintf("k%d", i), "v"); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	for i := 0; i < 10; i++ {
		if _, err := store.GetSecret(ctx, fmt.Sprintf("k%d", i)); err != nil {
			t.Fatalf("k%d lost: %v", i, err)
		}
	}
}
