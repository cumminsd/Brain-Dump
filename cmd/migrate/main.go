package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/adapters/system"
	"github.com/darin/braindump/internal/events"
	"github.com/darin/braindump/internal/migrate"
	"github.com/darin/braindump/internal/mind"
)

func main() {
	os.Exit(runCLI(os.Args[1:], os.Stdout, os.Stderr))
}

func runCLI(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("braindump-migrate", flag.ContinueOnError)
	fs.SetOutput(stderr)

	sourceDir := fs.String("source", "", "Path to source Obsidian vault directory (read-only)")
	mindName := fs.String("mind", "", "Name of the new Brain Dump Mind to create")
	targetDir := fs.String("target-dir", "", "Parent directory for Minds (defaults to ~/BrainDumpMinds)")
	appDataDirFlag := fs.String("app-data-dir", "", "App data directory for Mind registry (defaults to user config dir)")
	dryRun := fs.Bool("dry-run", true, "Run Obsidian vault migration scan without writing files")
	jsonOut := fs.Bool("json", false, "Emit machine-readable JSON output")
	scratchDefault := fs.String("scratch-action", string(migrate.ScratchKeepAsNote), "Default action for unlinked daily scratch sections (keep_as_note|convert_to_event)")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	if strings.TrimSpace(*sourceDir) == "" {
		fmt.Fprintln(stderr, "error: -source is required")
		return 2
	}
	trimmedMind := strings.TrimSpace(*mindName)
	if trimmedMind == "" {
		fmt.Fprintln(stderr, "error: -mind is required")
		return 2
	}
	scratchAction, err := migrate.ParseScratchAction(*scratchDefault)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	clock := system.NewRealClock()
	bus := system.NewInProcessEventBus()
	evSvc, err := events.NewService(clock, bus)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	migSvc, err := migrate.NewService(evSvc, clock)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	if *dryRun {
		report, scanErr := migSvc.Scan(ctx, *sourceDir, trimmedMind)
		if scanErr != nil {
			fmt.Fprintf(stderr, "error scanning vault: %v\n", scanErr)
			return 1
		}
		if *jsonOut {
			if encErr := json.NewEncoder(stdout).Encode(report); encErr != nil {
				fmt.Fprintf(stderr, "error encoding dry-run report: %v\n", encErr)
				return 1
			}
			return 0
		}
		printDryRunReport(stdout, report)
		return 0
	}

	mindsRoot := strings.TrimSpace(*targetDir)
	if mindsRoot == "" {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil {
			fmt.Fprintf(stderr, "error resolving home directory: %v\n", homeErr)
			return 1
		}
		mindsRoot = filepath.Join(home, "BrainDumpMinds")
	}
	targetRoot, err := validateTargetMindPath(mindsRoot, trimmedMind)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}
	if _, statErr := os.Stat(targetRoot); statErr == nil {
		fmt.Fprintf(stderr, "error: target Mind directory already exists: %s\n", targetRoot)
		return 1
	} else if !errors.Is(statErr, os.ErrNotExist) {
		fmt.Fprintf(stderr, "error checking target Mind directory: %v\n", statErr)
		return 1
	}

	if err := os.MkdirAll(mindsRoot, 0o750); err != nil {
		fmt.Fprintf(stderr, "error creating minds root: %v\n", err)
		return 1
	}

	appDataDir := strings.TrimSpace(*appDataDirFlag)
	if appDataDir == "" {
		cfgDir, cfgErr := os.UserConfigDir()
		if cfgErr != nil {
			fmt.Fprintf(stderr, "error resolving config directory: %v\n", cfgErr)
			return 1
		}
		appDataDir = filepath.Join(cfgDir, "braindump")
	}
	if err := os.MkdirAll(appDataDir, 0o750); err != nil {
		fmt.Fprintf(stderr, "error creating app data dir: %v\n", err)
		return 1
	}

	regStore, err := mind.NewFileRegistryStore(appDataDir)
	if err != nil {
		fmt.Fprintf(stderr, "error initializing mind registry: %v\n", err)
		return 1
	}
	secretStore, err := system.NewLocalVaultSecretStore(appDataDir)
	if err != nil {
		fmt.Fprintf(stderr, "error initializing secret store: %v\n", err)
		return 1
	}
	mindSvc, err := mind.NewService(mind.Dependencies{
		Clock:           clock,
		EventBus:        bus,
		SecretStore:     secretStore,
		MindFSFactory:   localfs.NewSandboxedMindFS,
		Scaffolder:      mind.NewOSDirScaffolder(),
		Registry:        regStore,
		DefaultMindsDir: mindsRoot,
	})
	if err != nil {
		fmt.Fprintf(stderr, "error initializing mind service: %v\n", err)
		return 1
	}

	createdMind, err := mindSvc.CreateMind(ctx, mind.CreateMindRequest{
		RootDir: targetRoot,
		Name:    trimmedMind,
	})
	if err != nil {
		fmt.Fprintf(stderr, "error creating target Mind: %v\n", err)
		return 1
	}

	execRes, err := migSvc.Execute(ctx, *sourceDir, createdMind.FS, trimmedMind, migrate.ExecuteOptions{
		DefaultScratchAction: scratchAction,
		Location:             time.Local,
	})
	if err != nil {
		_ = os.RemoveAll(targetRoot)
		fmt.Fprintf(stderr, "error executing migration: %v\n", err)
		return 1
	}

	if *jsonOut {
		if encErr := json.NewEncoder(stdout).Encode(execRes); encErr != nil {
			fmt.Fprintf(stderr, "error encoding execution result: %v\n", encErr)
			return 1
		}
	} else {
		fmt.Fprintf(stdout, "Migrated %q: %d events, %d notes, %d assets (verification passed=%v, todos=%d/%d, broken=%d, checksum_mismatches=%d)\n",
			execRes.MindName,
			execRes.EventsWritten,
			execRes.NotesWritten,
			execRes.AssetsCopied,
			execRes.Verification.Passed,
			execRes.Verification.PreservedTodos,
			execRes.Verification.ExpectedTodos,
			len(execRes.Verification.BrokenLinks),
			len(execRes.Verification.ChecksumMismatches),
		)
		if !execRes.Verification.Passed {
			for _, reason := range execRes.Verification.FailureReasons {
				fmt.Fprintf(stderr, "  verification failure: %s\n", reason)
			}
		}
	}

	if !execRes.Verification.Passed {
		return 1
	}
	return 0
}

func validateTargetMindPath(mindsRoot, mindName string) (string, error) {
	if strings.ContainsAny(mindName, "/\\") || mindName == "." || mindName == ".." || strings.Contains(mindName, "..") {
		return "", fmt.Errorf("invalid mind name %q", mindName)
	}
	targetRoot := filepath.Join(mindsRoot, mindName)
	rel, err := filepath.Rel(filepath.Clean(mindsRoot), filepath.Clean(targetRoot))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("mind directory %q escapes target-dir", mindName)
	}
	return targetRoot, nil
}

func printDryRunReport(w io.Writer, r migrate.DryRunReport) {
	fmt.Fprintf(w, "Obsidian Migration Dry-Run Report\n")
	fmt.Fprintf(w, "  Source Vault:         %s\n", r.SourceRoot)
	fmt.Fprintf(w, "  Target Mind:          %s\n", r.TargetMindName)
	fmt.Fprintf(w, "  Daily Notes Scanned:  %d\n", r.DailyNotesScanned)
	fmt.Fprintf(w, "  Notes Scanned:        %d\n", r.NotesScanned)
	fmt.Fprintf(w, "  Planned Events:       %d\n", len(r.PlannedEvents))
	fmt.Fprintf(w, "  Planned Notes:        %d\n", len(r.PlannedNotes))
	fmt.Fprintf(w, "  Planned Assets:       %d\n", len(r.PlannedAssets))
	fmt.Fprintf(w, "  Unreferenced Assets:  %d\n", len(r.UnreferencedAssets))
	fmt.Fprintf(w, "  Scratch Items:        %d\n", len(r.ScratchItems))
	if len(r.Warnings) > 0 {
		fmt.Fprintf(w, "  Warnings (%d):\n", len(r.Warnings))
		for _, warn := range r.Warnings {
			fmt.Fprintf(w, "    - %s\n", warn)
		}
	}
}
