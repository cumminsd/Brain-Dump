package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/darin/braindump/internal/migrate"
)

func TestRunCLI_FailsFastOnMissingOrInvalidFlags(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer

	if code := runCLI([]string{}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "-source") {
		t.Fatalf("expected exit 2 mentioning -source, got code=%d stderr=%q", code, stderr.String())
	}

	stderr.Reset()
	if code := runCLI([]string{"-source", t.TempDir()}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "-mind") {
		t.Fatalf("expected exit 2 mentioning -mind, got code=%d stderr=%q", code, stderr.String())
	}

	stderr.Reset()
	if code := runCLI([]string{"-source", t.TempDir(), "-mind", "Test", "-scratch-action", "bogus"}, &stdout, &stderr); code != 2 {
		t.Fatalf("expected exit 2 for invalid -scratch-action, got code=%d stderr=%q", code, stderr.String())
	}

	stderr.Reset()
	if code := runCLI([]string{"-source", t.TempDir(), "-mind", "../../evil", "-target-dir", t.TempDir(), "-dry-run=false"}, &stdout, &stderr); code != 2 {
		t.Fatalf("expected exit 2 for path-traversal -mind, got code=%d stderr=%q", code, stderr.String())
	}
}

func TestRunCLI_DryRunAndExecute_CreatesValidMindAndRollsBackOnError(t *testing.T) {
	t.Parallel()
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "2026-11-20.md"), []byte("### [[Work]] - Standup\n- [ ] Check logs\n\n## Scratch\nNote\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mindsDir := t.TempDir()
	appDataDir := t.TempDir()

	// 1. Dry-run human-readable
	var stdout, stderr bytes.Buffer
	code := runCLI([]string{
		"-source", vault,
		"-mind", "Imported",
		"-target-dir", mindsDir,
		"-app-data-dir", appDataDir,
		"-dry-run",
	}, &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), "Obsidian Migration Dry-Run Report") {
		t.Fatalf("human-readable dry-run failed (%d): stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}

	// 2. Dry-run JSON
	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{
		"-source", vault,
		"-mind", "Imported",
		"-target-dir", mindsDir,
		"-app-data-dir", appDataDir,
		"-dry-run",
		"-json",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("dry-run JSON failed (%d): %s", code, stderr.String())
	}
	var report migrate.DryRunReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("invalid dry-run JSON: %v\n%s", err, stdout.String())
	}
	if len(report.PlannedEvents) != 1 {
		t.Fatalf("expected 1 planned event, got %d", len(report.PlannedEvents))
	}
	if _, err := os.Stat(filepath.Join(mindsDir, "Imported")); !os.IsNotExist(err) {
		t.Fatalf("dry-run must not create target mind directory")
	}

	// 3. Execute migration with -scratch-action=convert_to_event
	stdout.Reset()
	stderr.Reset()
	code = runCLI([]string{
		"-source", vault,
		"-mind", "Imported",
		"-target-dir", mindsDir,
		"-app-data-dir", appDataDir,
		"-scratch-action", "convert_to_event",
		"-dry-run=false",
		"-json",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("execute failed (%d): %s", code, stderr.String())
	}
	var execRes migrate.ExecuteResult
	if err := json.Unmarshal(stdout.Bytes(), &execRes); err != nil {
		t.Fatalf("invalid execute JSON: %v\n%s", err, stdout.String())
	}
	if !execRes.Verification.Passed || execRes.EventsWritten != 2 {
		t.Fatalf("unexpected execute result: %+v", execRes)
	}
	if _, err := os.Stat(filepath.Join(mindsDir, "Imported", ".braindump", "mind.json")); err != nil {
		t.Fatalf("expected valid Mind manifest .braindump/mind.json: %v", err)
	}

	// 4. Reject already-existing target Mind
	stdout.Reset()
	stderr.Reset()
	if code := runCLI([]string{
		"-source", vault,
		"-mind", "Imported",
		"-target-dir", mindsDir,
		"-app-data-dir", appDataDir,
		"-dry-run=false",
	}, &stdout, &stderr); code != 1 {
		t.Fatalf("expected exit 1 for existing target Mind, got %d", code)
	}

	// 5. Clean up target Mind directory if Execute fails on missing source vault
	stdout.Reset()
	stderr.Reset()
	if code := runCLI([]string{
		"-source", filepath.Join(t.TempDir(), "missing"),
		"-mind", "ShouldRollback",
		"-target-dir", mindsDir,
		"-app-data-dir", appDataDir,
		"-dry-run=false",
	}, &stdout, &stderr); code != 1 {
		t.Fatalf("expected exit 1 for missing source vault, got %d", code)
	}
	if _, err := os.Stat(filepath.Join(mindsDir, "ShouldRollback")); !os.IsNotExist(err) {
		t.Fatalf("expected target Mind dir to be cleaned up on execute failure")
	}
}
