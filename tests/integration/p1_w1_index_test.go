//go:build integration

package integration_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/darin/braindump/internal/adapters/localfs"
	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestPhase1W1_EndToEndMindLifecycleSQLiteAndFSNotifyWatcher(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	baseDir := t.TempDir()
	appDataDir := filepath.Join(baseDir, "appdata")
	mindsDir := filepath.Join(baseDir, "minds")
	workMindRoot := filepath.Join(mindsDir, "work-mind")
	personalMindRoot := filepath.Join(mindsDir, "personal-mind")

	regStore, err := mind.NewFileRegistryStore(appDataDir)
	if err != nil {
		t.Fatalf("NewFileRegistryStore: %v", err)
	}

	bus := testkit.NewInMemoryEventBus()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 28, 15, 30, 0, 0, time.UTC))
	secrets := testkit.NewFakeSecretStore(map[string]string{
		"work-e2ee-key": "age-key-material",
	})

	mindSvc, err := mind.NewService(mind.Dependencies{
		Clock:           clock,
		EventBus:        bus,
		SecretStore:     secrets,
		MindFSFactory:   localfs.NewSandboxedMindFS,
		Scaffolder:      mind.NewOSDirScaffolder(),
		Registry:        regStore,
		DefaultMindsDir: mindsDir,
	})
	if err != nil {
		t.Fatalf("mind.NewService: %v", err)
	}

	workMind, err := mindSvc.CreateMind(ctx, mind.CreateMindRequest{
		RootDir: workMindRoot,
		MindID:  "mind_work",
		Name:    "Work Mind",
		TodoProperties: []mind.TodoPropertyDef{
			{Key: "category", Type: mind.PropertySelect, Options: []mind.PropertyOption{{Value: "Security"}, {Value: "Infra"}}},
			{Key: "due", Type: mind.PropertyDate},
		},
		Sync: &mind.SyncConfig{
			Enabled:     true,
			Provider:    mind.SyncProviderS3,
			Target:      "s3://work-bucket",
			E2EEEnabled: true,
			E2EEKeyID:   "work-e2ee-key",
		},
	})
	if err != nil {
		t.Fatalf("CreateMind work: %v", err)
	}

	if _, err := mindSvc.CreateMind(ctx, mind.CreateMindRequest{
		RootDir: personalMindRoot,
		MindID:  "mind_personal",
		Name:    "Personal Mind",
	}); err != nil {
		t.Fatalf("CreateMind personal: %v", err)
	}

	// Verify canonical folders exist on real OS disk.
	for _, relDir := range mind.CanonicalMindDirs() {
		info, statErr := os.Stat(filepath.Join(workMindRoot, filepath.FromSlash(relDir)))
		if statErr != nil || !info.IsDir() {
			t.Fatalf("missing scaffolded directory %q on disk: %v", relDir, statErr)
		}
	}

	// Open real SQLite index inside .braindump/index.sqlite and start real fsnotify watcher.
	dbPath := filepath.Join(workMindRoot, ".braindump", "index.sqlite")
	store, err := index.OpenStore(ctx, dbPath)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	indexer, err := index.NewIndexer(index.IndexerDeps{
		Store:    store,
		MindFS:   workMind.FS,
		Clock:    clock,
		EventBus: bus,
	})
	if err != nil {
		t.Fatalf("NewIndexer: %v", err)
	}

	osWatcher, err := index.NewFSNotifyWatcher()
	if err != nil {
		t.Fatalf("NewFSNotifyWatcher: %v", err)
	}

	deltas := make(chan index.IndexDelta, 32)
	unsubDelta := bus.Subscribe(index.TopicIndexDelta, func(p any) {
		if d, ok := p.(index.IndexDelta); ok {
			deltas <- d
		}
	})
	defer unsubDelta()

	watcherSvc, err := index.NewWatcherService(index.WatcherDeps{
		MindRootDir: workMindRoot,
		Indexer:     indexer,
		Watcher:     osWatcher,
		EventBus:    bus,
	})
	if err != nil {
		t.Fatalf("NewWatcherService: %v", err)
	}
	if err := watcherSvc.Start(ctx); err != nil {
		t.Fatalf("watcherSvc.Start: %v", err)
	}
	defer watcherSvc.Close()

	// Write a Note in a brand-new subdirectory and an Event via SandboxedMindFS; fsnotify should index both!
	if err := workMind.FS.WriteFileAtomic(ctx, "Architecture/Zero-Trust.md", []byte(`# Zero Trust Architecture

See [NIST SP 800-207](https://csrc.nist.gov/publications/detail/sp/800-207/final) and ![[assets/pdfs/zt-diagram.pdf]].

- [ ] Rotate service mesh mTLS roots [category:: Security] [due:: 2026-12-20]
`), ports.WriteScopeUser); err != nil {
		t.Fatalf("write note: %v", err)
	}

	if err := workMind.FS.WriteFileAtomic(ctx, "events/2026-11-28T11-15-00.md", []byte(`---
type: event
id: evt_zt_review
created_at: 2026-11-28T11:15:00Z
title: Zero Trust Design Review
links:
  - "[[Architecture/Zero-Trust]]"
---
# Zero Trust Design Review
Approved mTLS rollout plan.
`), ports.WriteScopeEventEngine); err != nil {
		t.Fatalf("write event: %v", err)
	}

	waitForPaths := map[string]bool{
		"Architecture/Zero-Trust.md":    true,
		"events/2026-11-28T11-15-00.md": true,
	}
	deadline := time.After(5 * time.Second)
	for len(waitForPaths) > 0 {
		select {
		case d := <-deltas:
			if d.Action == index.DeltaUpserted {
				delete(waitForPaths, d.Path)
			}
		case <-deadline:
			t.Fatalf("timed out waiting for fsnotify index deltas; remaining: %+v", waitForPaths)
		}
	}

	hits, err := indexer.SearchFTS(ctx, "Zero Trust mTLS", 10)
	if err != nil || len(hits) != 2 {
		t.Fatalf("expected 2 FTS hits across note and event, got %+v (err=%v)", hits, err)
	}

	linkedEvents, err := indexer.ListEventsForNote(ctx, "Architecture/Zero-Trust.md")
	if err != nil || len(linkedEvents) != 1 || linkedEvents[0].EventID != "evt_zt_review" {
		t.Fatalf("unexpected linked events: %+v (err=%v)", linkedEvents, err)
	}

	// Remove the Note and verify fsnotify emits removal delta and cleans SQLite + FTS5.
	if err := workMind.FS.Remove(ctx, "Architecture/Zero-Trust.md", ports.WriteScopeUser); err != nil {
		t.Fatalf("remove note: %v", err)
	}

	removed := false
	removeDeadline := time.After(5 * time.Second)
	for !removed {
		select {
		case d := <-deltas:
			if d.Path == "Architecture/Zero-Trust.md" && d.Action == index.DeltaRemoved {
				removed = true
			}
		case <-removeDeadline:
			t.Fatal("timed out waiting for fsnotify removal delta")
		}
	}

	todosAfterRemove, err := indexer.QueryTodos(ctx, index.TodoFilter{Category: "Security"})
	if err != nil || len(todosAfterRemove) != 0 {
		t.Fatalf("expected 0 todos after note removal, got %+v (err=%v)", todosAfterRemove, err)
	}
}
