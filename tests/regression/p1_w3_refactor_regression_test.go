//go:build regression

package regression_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/refactor"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/updater"
)

func TestRegression_MarkdownCodeFencesInlineSpansTablesAndUnicode(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	bus := testkit.NewInMemoryEventBus()
	svc, err := refactor.NewService(bus)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	fs := testkit.NewInMemoryMindFS()
	mustWriteReg(t, fs, "People/Søren Kierkegaard.md", "# Søren\n", ports.WriteScopeUser)

	complexDoc := `# Philosophy Index

1. Inline triple-backtick span ` + "```[[People/Søren Kierkegaard]]```" + ` must NOT open a fenced block!
2. Real link right after inline triple-backtick: [[People/Søren Kierkegaard|Søren]]
3. Escaped WikiLink: \[[People/Søren Kierkegaard]] must NOT change.
4. Markdown table escaped pipe:
| Author | Bio |
| :--- | :--- |
| [[People/Søren Kierkegaard\|Kierkegaard]] | [[Søren Kierkegaard#^ existential-leap\|Leap]] |
5. URL-encoded & angle-bracketed Markdown links:
- Encoded: [Søren](../People/S%C3%B8ren%20Kierkegaard.md#Works "Complete Works")
- Bracketed: [Søren](<../People/Søren Kierkegaard.md#Works>)
6. Blockquote fenced code block:
> ` + "```markdown" + `
> [[People/Søren Kierkegaard]]
> ` + "```" + `
7. Four-backtick outer fence containing three-backtick inner fence:
` + "````markdown" + `
` + "```" + `
[[People/Søren Kierkegaard]]
` + "```" + `
` + "````" + `
8. Link after 4-backtick fence closes: [[Søren Kierkegaard]]
`
	mustWriteReg(t, fs, "Topics/Existentialism.md", complexDoc, ports.WriteScopeUser)

	if _, err := svc.MoveOrRename(ctx, fs, "People/Søren Kierkegaard.md", "Authors/Søren Kierkegaard.md"); err != nil {
		t.Fatalf("MoveOrRename Unicode note failed: %v", err)
	}

	gotBytes, err := fs.ReadFile(ctx, "Topics/Existentialism.md")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	wantDoc := `# Philosophy Index

1. Inline triple-backtick span ` + "```[[People/Søren Kierkegaard]]```" + ` must NOT open a fenced block!
2. Real link right after inline triple-backtick: [[Authors/Søren Kierkegaard|Søren]]
3. Escaped WikiLink: \[[People/Søren Kierkegaard]] must NOT change.
4. Markdown table escaped pipe:
| Author | Bio |
| :--- | :--- |
| [[Authors/Søren Kierkegaard\|Kierkegaard]] | [[Authors/Søren Kierkegaard#^ existential-leap\|Leap]] |
5. URL-encoded & angle-bracketed Markdown links:
- Encoded: [Søren](../Authors/Søren%20Kierkegaard.md#Works "Complete Works")
- Bracketed: [Søren](<../Authors/Søren Kierkegaard.md#Works>)
6. Blockquote fenced code block:
> ` + "```markdown" + `
> [[People/Søren Kierkegaard]]
> ` + "```" + `
7. Four-backtick outer fence containing three-backtick inner fence:
` + "````markdown" + `
` + "```" + `
[[People/Søren Kierkegaard]]
` + "```" + `
` + "````" + `
8. Link after 4-backtick fence closes: [[Authors/Søren Kierkegaard]]
`
	if string(gotBytes) != wantDoc {
		t.Fatalf("regression output mismatch:\ngot:\n%s\nwant:\n%s", string(gotBytes), wantDoc)
	}
}

func TestRegression_MoveCollisionCircularAndSneakyEventsPaths(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, _ := refactor.NewService(testkit.NewInMemoryEventBus())
	fs := testkit.NewInMemoryMindFS()

	mustWriteReg(t, fs, "People/Sara.md", "# Sara\n", ports.WriteScopeUser)
	mustWriteReg(t, fs, "Coworkers/Sara.md", "# Existing Coworker Sara\n", ports.WriteScopeUser)
	mustWriteReg(t, fs, "events/2026-11-28T10-00-00.md", "# Event\n", ports.WriteScopeEventEngine)

	// Target collision must fail fast without overwriting Coworkers/Sara.md.
	if _, err := svc.MoveOrRename(ctx, fs, "People/Sara.md", "Coworkers/Sara.md"); !errors.Is(err, refactor.ErrTargetAlreadyExists) {
		t.Fatalf("expected ErrTargetAlreadyExists, got %v", err)
	}
	if _, err := svc.MoveOrRename(ctx, fs, "People/", "Coworkers/"); !errors.Is(err, refactor.ErrTargetAlreadyExists) {
		t.Fatalf("expected ErrTargetAlreadyExists on folder collision, got %v", err)
	}

	// Circular folder move into own child must fail fast.
	if _, err := svc.MoveOrRename(ctx, fs, "People", "People/Subteam"); !errors.Is(err, refactor.ErrInvalidMoveTarget) {
		t.Fatalf("expected ErrInvalidMoveTarget on circular directory move, got %v", err)
	}

	// Sneaky relative events/ paths must still fail with ErrProtectedEventsDir.
	sneakyEvents := [][2]string{
		{"./events/2026-11-28T10-00-00.md", "Notes/Out.md"},
		{"People/../events/2026-11-28T10-00-00.md", "Notes/Out.md"},
		{"People/Sara.md", "Notes/../events/Sara.md"},
	}
	for _, pair := range sneakyEvents {
		if _, err := svc.MoveOrRename(ctx, fs, pair[0], pair[1]); !errors.Is(err, ports.ErrProtectedEventsDir) {
			t.Errorf("sneaky path %v: expected ErrProtectedEventsDir, got %v", pair, err)
		}
	}
}

func TestRegression_UpdaterTamperingPrereleaseDowngradeDisallowedURLAndTOCTOU(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)

	binary := []byte("verified-release-v1.0.0")
	sum := sha256.Sum256(binary)
	goodURL := "https://github.com/darin/braindump/releases/download/v1.0.0/braindump"

	t.Run("1-bit flip in manifest JSON fails Ed25519 verification", func(t *testing.T) {
		raw, sig := signRegManifest(t, priv, "v1.0.0", goodURL, hex.EncodeToString(sum[:]), ed25519.Sign(priv, binary))
		tamperedRaw := append([]byte(nil), raw...)
		tamperedRaw[len(tamperedRaw)/2] ^= 0x01

		svc := newRegUpdater(t, "v0.9.0", pub, updater.SignedManifest{RawManifest: tamperedRaw, Signature: sig}, binary, goodURL, nil)
		if _, err := svc.CheckForUpdate(ctx); !errors.Is(err, updater.ErrInvalidSignature) {
			t.Fatalf("expected ErrInvalidSignature, got %v", err)
		}
	})

	t.Run("prerelease v1.0.0-rc.1 is rejected as downgrade from v1.0.0", func(t *testing.T) {
		raw, sig := signRegManifest(t, priv, "v1.0.0-rc.1", goodURL, hex.EncodeToString(sum[:]), ed25519.Sign(priv, binary))
		svc := newRegUpdater(t, "v1.0.0", pub, updater.SignedManifest{RawManifest: raw, Signature: sig}, binary, goodURL, nil)
		if _, err := svc.CheckForUpdate(ctx); !errors.Is(err, updater.ErrVersionDowngrade) {
			t.Fatalf("expected ErrVersionDowngrade, got %v", err)
		}
	})

	t.Run("file:// URL inside signed manifest is blocked by scheme allowlist", func(t *testing.T) {
		badURL := "file:///etc/passwd"
		raw, sig := signRegManifest(t, priv, "v1.0.0", badURL, hex.EncodeToString(sum[:]), ed25519.Sign(priv, binary))
		svc := newRegUpdater(t, "v0.9.0", pub, updater.SignedManifest{RawManifest: raw, Signature: sig}, binary, badURL, nil)
		if _, err := svc.CheckForUpdate(ctx); !errors.Is(err, ports.ErrDisallowedURLScheme) {
			t.Fatalf("expected ErrDisallowedURLScheme, got %v", err)
		}
	})

	t.Run("TOCTOU modification of staged binary before ApplyUpdate is blocked and purged", func(t *testing.T) {
		raw, sig := signRegManifest(t, priv, "v1.0.0", goodURL, hex.EncodeToString(sum[:]), ed25519.Sign(priv, binary))
		appliedCalled := false
		svc := newRegUpdater(t, "v0.9.0", pub, updater.SignedManifest{RawManifest: raw, Signature: sig}, binary, goodURL, func(_ string) error {
			appliedCalled = true
			return nil
		})

		stagedPath, err := svc.CheckAndStage(ctx)
		if err != nil {
			t.Fatalf("CheckAndStage: %v", err)
		}

		// Simulate local attacker corrupting staged binary before ApplyUpdate.
		corrupt := append([]byte(nil), binary...)
		corrupt[0] ^= 0xff
		if err := os.WriteFile(stagedPath, corrupt, 0o755); err != nil {
			t.Fatalf("WriteFile corrupt: %v", err)
		}

		if err := svc.ApplyUpdate(ctx); !errors.Is(err, updater.ErrChecksumMismatch) {
			t.Fatalf("expected ErrChecksumMismatch on TOCTOU tamper, got %v", err)
		}
		if appliedCalled {
			t.Fatalf("BinaryApplier must NEVER be invoked when staged file was tampered")
		}
		if _, statErr := os.Stat(stagedPath); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("tampered staged file should be removed, stat err=%v", statErr)
		}
	})
}

type regManifestClient struct{ m updater.SignedManifest }

func (c *regManifestClient) FetchLatestManifest(_ context.Context) (updater.SignedManifest, error) {
	return c.m, nil
}

type regDownloader struct {
	url  string
	data []byte
}

func (d *regDownloader) DownloadArtifact(_ context.Context, u string) ([]byte, error) {
	if u != d.url {
		return nil, errors.New("unexpected url")
	}
	return append([]byte(nil), d.data...), nil
}

type regApplier struct{ fn func(string) error }

func (a *regApplier) ApplyStagedBinary(_ context.Context, path string) error {
	if a.fn != nil {
		return a.fn(path)
	}
	return nil
}

func signRegManifest(t *testing.T, priv ed25519.PrivateKey, ver, url, shaHex string, binSig []byte) ([]byte, []byte) {
	t.Helper()
	m := updater.ReleaseManifest{
		Version:     ver,
		PublishedAt: "2026-11-28T12:00:00Z",
		Artifacts: []updater.PlatformArtifact{{
			OS:        "linux",
			Arch:      "amd64",
			URL:       url,
			SHA256:    shaHex,
			Signature: binSig,
		}},
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return raw, ed25519.Sign(priv, raw)
}

func newRegUpdater(t *testing.T, curVer string, pub ed25519.PublicKey, sm updater.SignedManifest, bin []byte, url string, applyFn func(string) error) *updater.Service {
	t.Helper()
	svc, err := updater.NewService(updater.Config{
		CurrentVersion: curVer,
		PublicKey:      pub,
		StagingDir:     t.TempDir(),
		TargetOS:       "linux",
		TargetArch:     "amd64",
	}, updater.Dependencies{
		ManifestClient: &regManifestClient{m: sm},
		Downloader:     &regDownloader{url: url, data: bin},
		Applier:        &regApplier{fn: applyFn},
		EventBus:       testkit.NewInMemoryEventBus(),
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return svc
}

func mustWriteReg(t *testing.T, fs ports.MindFS, rel, content string, scope ports.WriteScope) {
	t.Helper()
	if err := fs.WriteFileAtomic(context.Background(), rel, []byte(content), scope); err != nil {
		t.Fatalf("WriteFileAtomic(%s): %v", rel, err)
	}
}
