package bootstrap

import (
	"context"
	"log/slog"
	"os"

	"github.com/darin/braindump/internal/migrate"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
)

// migrationDelegate owns Obsidian vault dry-run scanning and transactional Mind import.
type migrationDelegate struct {
	migrateSvc ObsidianMigrator
	mindSvc    *mind.Service
	clock      ports.Clock
	bus        ports.WindowEventBus
	logger     *slog.Logger
}

func newMigrationDelegate(
	migrateSvc ObsidianMigrator,
	mindSvc *mind.Service,
	clock ports.Clock,
	bus ports.WindowEventBus,
	logger *slog.Logger,
) *migrationDelegate {
	if logger == nil {
		logger = slog.Default()
	}
	return &migrationDelegate{
		migrateSvc: migrateSvc,
		mindSvc:    mindSvc,
		clock:      clock,
		bus:        bus,
		logger:     logger,
	}
}

func (d *migrationDelegate) preview(ctx context.Context, sourceDir, mindName string) (MigrationPreviewReport, error) {
	started := d.clock.Now()
	report, err := d.migrateSvc.Scan(ctx, sourceDir, mindName)
	if err != nil {
		d.logger.Error("obsidian migration preview failed", "sourceDir", sourceDir, "mindName", mindName, "err", err)
		return MigrationPreviewReport{}, err
	}
	d.logger.Info("obsidian migration preview completed",
		"mindName", mindName,
		"dailyNotes", report.DailyNotesScanned,
		"notes", report.NotesScanned,
		"plannedEvents", len(report.PlannedEvents),
		"plannedAssets", len(report.PlannedAssets),
		"warnings", len(report.Warnings),
		"durationMs", d.clock.Now().Sub(started).Milliseconds(),
	)
	unreferenced := report.UnreferencedAssets
	if unreferenced == nil {
		unreferenced = []string{}
	}
	scratch := report.ScratchItems
	if scratch == nil {
		scratch = []migrate.ScratchItem{}
	}
	warnings := report.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	return MigrationPreviewReport{
		SourceRoot:         report.SourceRoot,
		TargetMindName:     report.TargetMindName,
		DailyNotesScanned:  report.DailyNotesScanned,
		NotesScanned:       report.NotesScanned,
		PlannedEventsCount: len(report.PlannedEvents),
		PlannedNotesCount:  len(report.PlannedNotes),
		PlannedAssetsCount: len(report.PlannedAssets),
		UnreferencedAssets: unreferenced,
		ScratchItems:       scratch,
		Warnings:           warnings,
	}, nil
}

func (d *migrationDelegate) execute(
	ctx context.Context,
	sourceDir, mindName string,
	scratchDecisions map[string]string,
	createMindFn func(context.Context, string) (*mind.Mind, error),
) (MigrationExecutionResult, error) {
	started := d.clock.Now()
	decisions := make(map[string]migrate.ScratchAction, len(scratchDecisions))
	for id, rawAction := range scratchDecisions {
		parsed, err := migrate.ParseScratchAction(rawAction)
		if err != nil {
			d.logger.Error("invalid obsidian migration scratch action", "id", id, "action", rawAction, "err", err)
			return MigrationExecutionResult{}, err
		}
		decisions[id] = parsed
	}

	var prevActiveID string
	if prev := d.mindSvc.ActiveMind(); prev != nil {
		prevActiveID = prev.Manifest.MindID
	}

	created, err := createMindFn(ctx, mindName)
	if err != nil {
		d.logger.Error("obsidian migration failed creating mind", "mindName", mindName, "err", err)
		return MigrationExecutionResult{}, err
	}

	rollbackMind := func() {
		if created.RootDir != "" {
			if rmErr := os.RemoveAll(created.RootDir); rmErr != nil {
				d.logger.Warn("failed removing rolled-back migration mind dir", "rootDir", created.RootDir, "err", rmErr)
			}
		}
		if prevActiveID != "" {
			if _, swErr := d.mindSvc.SwitchMindByID(ctx, prevActiveID); swErr != nil {
				d.logger.Warn("failed restoring previous active mind after migration rollback", "prevActiveID", prevActiveID, "err", swErr)
			}
		}
	}

	res, err := d.migrateSvc.Execute(ctx, sourceDir, created.FS, created.Manifest.Name, migrate.ExecuteOptions{
		ScratchDecisions: decisions,
		Location:         d.clock.Now().Location(),
		OnProgress: func(ev migrate.ProgressEvent) {
			if d.bus != nil {
				d.bus.Emit("migration:progress", ev)
			}
		},
	})
	if err != nil {
		d.logger.Error("obsidian migration execution failed; rolling back", "mindName", created.Manifest.Name, "err", err)
		rollbackMind()
		return MigrationExecutionResult{}, err
	}
	if _, swErr := d.mindSvc.SwitchMindByID(ctx, created.Manifest.MindID); swErr != nil {
		d.logger.Warn("failed activating newly migrated mind", "mindId", created.Manifest.MindID, "err", swErr)
	}
	if !res.Verification.Passed {
		d.logger.Warn("obsidian migration completed with verification failures",
			"mindName", created.Manifest.Name,
			"brokenLinks", len(res.Verification.BrokenLinks),
			"checksumMismatches", len(res.Verification.ChecksumMismatches),
			"failureReasons", res.Verification.FailureReasons,
		)
	} else {
		d.logger.Info("obsidian migration completed",
			"mindName", created.Manifest.Name,
			"eventsWritten", res.EventsWritten,
			"notesWritten", res.NotesWritten,
			"assetsCopied", res.AssetsCopied,
			"durationMs", d.clock.Now().Sub(started).Milliseconds(),
		)
	}
	if res.Verification.BrokenLinks == nil {
		res.Verification.BrokenLinks = []string{}
	}
	if res.Verification.ChecksumMismatches == nil {
		res.Verification.ChecksumMismatches = []string{}
	}
	if res.Verification.FailureReasons == nil {
		res.Verification.FailureReasons = []string{}
	}
	return MigrationExecutionResult{
		MindID:        created.Manifest.MindID,
		MindName:      created.Manifest.Name,
		MindRoot:      created.RootDir,
		EventsWritten: res.EventsWritten,
		NotesWritten:  res.NotesWritten,
		AssetsCopied:  res.AssetsCopied,
		Verification:  res.Verification,
	}, nil
}
