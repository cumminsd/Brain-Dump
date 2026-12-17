package mind_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

type fsMap struct {
	mu  sync.Mutex
	fss map[string]*testkit.InMemoryMindFS
}

func newFSMap() *fsMap {
	return &fsMap{fss: make(map[string]*testkit.InMemoryMindFS)}
}

func (m *fsMap) factory(root string) (ports.MindFS, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	fs, ok := m.fss[root]
	if !ok {
		fs = testkit.NewInMemoryMindFS()
		m.fss[root] = fs
	}
	return fs, nil
}

func (m *fsMap) get(root string) *testkit.InMemoryMindFS {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fss[root] == nil {
		m.fss[root] = testkit.NewInMemoryMindFS()
	}
	return m.fss[root]
}

func buildTestService(t *testing.T, secrets map[string]string) (*mind.Service, *fsMap, *MemoryDirScaffolder, *testkit.InMemoryEventBus) {
	t.Helper()
	fsm := newFSMap()
	scaffolder := NewMemoryDirScaffolder()
	bus := testkit.NewInMemoryEventBus()
	svc, err := mind.NewService(mind.Dependencies{
		Clock:           testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 0, 0, 0, time.UTC)),
		EventBus:        bus,
		SecretStore:     testkit.NewFakeSecretStore(secrets),
		MindFSFactory:   fsm.factory,
		Scaffolder:      scaffolder,
		Registry:        NewMemoryRegistryStore(),
		DefaultMindsDir: "/virtual/minds",
	})
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	return svc, fsm, scaffolder, bus
}

func TestNewService_FailFastOnMissingDependencies(t *testing.T) {
	t.Parallel()
	validDeps := mind.Dependencies{
		Clock:           testkit.NewFixedClock(time.Now()),
		EventBus:        testkit.NewInMemoryEventBus(),
		SecretStore:     testkit.NewFakeSecretStore(nil),
		MindFSFactory:   func(string) (ports.MindFS, error) { return testkit.NewInMemoryMindFS(), nil },
		Scaffolder:      NewMemoryDirScaffolder(),
		Registry:        NewMemoryRegistryStore(),
		DefaultMindsDir: "/virtual/minds",
	}

	cases := []struct {
		name   string
		mutate func(*mind.Dependencies)
	}{
		{"nil Clock", func(d *mind.Dependencies) { d.Clock = nil }},
		{"nil EventBus", func(d *mind.Dependencies) { d.EventBus = nil }},
		{"nil SecretStore", func(d *mind.Dependencies) { d.SecretStore = nil }},
		{"nil MindFSFactory", func(d *mind.Dependencies) { d.MindFSFactory = nil }},
		{"nil Scaffolder", func(d *mind.Dependencies) { d.Scaffolder = nil }},
		{"nil Registry", func(d *mind.Dependencies) { d.Registry = nil }},
		{"empty DefaultMindsDir", func(d *mind.Dependencies) { d.DefaultMindsDir = "   " }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := validDeps
			tc.mutate(&d)
			if _, err := mind.NewService(d); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestCreateMind_ScaffoldsCanonicalDirectoriesAndPersistsManifest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, fsm, scaffolder, bus := buildTestService(t, map[string]string{
		"e2ee-work-key": "age-secret-key-xyz",
	})

	var createdEvents []mind.MindLifecycleEvent
	unsub := bus.Subscribe(mind.TopicMindCreated, func(p any) {
		if ev, ok := p.(mind.MindLifecycleEvent); ok {
			createdEvents = append(createdEvents, ev)
		}
	})
	defer unsub()

	created, err := svc.CreateMind(ctx, mind.CreateMindRequest{
		RootDir: "/virtual/minds/work",
		MindID:  "mind_work_01",
		Name:    "Work Mind",
		TodoProperties: []mind.TodoPropertyDef{
			{
				Key:  "category",
				Type: mind.PropertySelect,
				Options: []mind.PropertyOption{
					{Value: "Security", Color: "#c678dd"},
					{Value: "Engineering", Color: "#98c379"},
				},
			},
			{
				Key:  "due",
				Type: mind.PropertyDate,
			},
		},
		Sync: &mind.SyncConfig{
			Enabled:     true,
			Provider:    mind.SyncProviderS3,
			Target:      "s3://braindump-work?region=us-west-2",
			E2EEEnabled: true,
			E2EEKeyID:   "e2ee-work-key",
		},
	})
	if err != nil {
		t.Fatalf("CreateMind failed: %v", err)
	}

	if created.Manifest.MindID != "mind_work_01" {
		t.Fatalf("MindID = %q, want mind_work_01", created.Manifest.MindID)
	}
	if created.Manifest.FormatVersion != mind.CurrentFormatVersion {
		t.Fatalf("FormatVersion = %d, want %d", created.Manifest.FormatVersion, mind.CurrentFormatVersion)
	}

	expectedDirs := []string{
		"events",
		"templates",
		"assets/images",
		"assets/pdfs",
		"assets/word",
		"assets/excel",
		"assets/powerpoint",
		"assets/audio",
		"assets/html",
		"assets/other",
		".braindump/wal",
		".braindump/history",
		".braindump/tmp",
		".braindump/cache/bookmarks",
		".braindump/trash/notes",
		".braindump/trash/events",
		".braindump/trash/assets",
	}
	for _, relDir := range expectedDirs {
		if !scaffolder.HasDir("/virtual/minds/work", relDir) {
			t.Errorf("expected canonical directory %q to be scaffolded", relDir)
		}
	}

	rawManifest, err := fsm.get("/virtual/minds/work").ReadFile(ctx, mind.ManifestRelPath)
	if err != nil {
		t.Fatalf("read %s failed: %v", mind.ManifestRelPath, err)
	}
	var diskManifest mind.Manifest
	if err := json.Unmarshal(rawManifest, &diskManifest); err != nil {
		t.Fatalf("unmarshal manifest failed: %v", err)
	}
	if diskManifest.Name != "Work Mind" || len(diskManifest.TodoProperties) != 2 {
		t.Fatalf("unexpected persisted manifest: %+v", diskManifest)
	}
	if len(createdEvents) != 1 || createdEvents[0].MindID != "mind_work_01" {
		t.Fatalf("expected 1 mind.created event, got %+v", createdEvents)
	}

	// Duplicate CreateMind on already initialized directory fails fast.
	if _, err := svc.CreateMind(ctx, mind.CreateMindRequest{
		RootDir: "/virtual/minds/work",
		Name:    "Duplicate",
	}); !errors.Is(err, mind.ErrMindAlreadyExists) {
		t.Fatalf("expected ErrMindAlreadyExists, got %v", err)
	}
}

func TestOpenMind_FailFastOnInvalidOrMissingManifestAndSecrets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, fsm, _, _ := buildTestService(t, nil)

	// 1. Uninitialized folder -> ErrMindNotInitialized (never silently falls back).
	if _, err := svc.OpenMind(ctx, "/virtual/minds/missing"); !errors.Is(err, mind.ErrMindNotInitialized) {
		t.Fatalf("expected ErrMindNotInitialized, got %v", err)
	}

	badPayloads := []struct {
		name string
		body string
	}{
		{"corrupt json", `{not-json`},
		{"missing mindId", `{"name":"Work","formatVersion":1}`},
		{"missing name", `{"mindId":"mind_1","formatVersion":1}`},
		{"zero formatVersion", `{"mindId":"mind_1","name":"Work","formatVersion":0}`},
		{"unsupported formatVersion", `{"mindId":"mind_1","name":"Work","formatVersion":99}`},
		{"unknown field", `{"mindId":"mind_1","name":"Work","formatVersion":1,"unknownKey":true}`},
		{"invalid property type", `{"mindId":"mind_1","name":"Work","formatVersion":1,"todoProperties":[{"key":"cat","type":"invalid"}]}`},
		{"duplicate property key", `{"mindId":"mind_1","name":"Work","formatVersion":1,"todoProperties":[{"key":"cat","type":"text"},{"key":"cat","type":"date"}]}`},
		{"sync enabled without provider", `{"mindId":"mind_1","name":"Work","formatVersion":1,"sync":{"enabled":true,"target":"s3://b"}}`},
		{"sync enabled without target", `{"mindId":"mind_1","name":"Work","formatVersion":1,"sync":{"enabled":true,"provider":"s3"}}`},
		{"e2ee enabled without keyId", `{"mindId":"mind_1","name":"Work","formatVersion":1,"sync":{"enabled":true,"provider":"s3","target":"s3://b","e2eeEnabled":true}}`},
	}

	for _, tc := range badPayloads {
		t.Run(tc.name, func(t *testing.T) {
			root := "/virtual/minds/" + tc.name
			if err := fsm.get(root).WriteFileAtomic(ctx, mind.ManifestRelPath, []byte(tc.body), ports.WriteScopeSystem); err != nil {
				t.Fatalf("seed manifest: %v", err)
			}
			_, err := svc.OpenMind(ctx, root)
			if !errors.Is(err, mind.ErrInvalidManifest) {
				t.Fatalf("%s: expected ErrInvalidManifest, got %v", tc.name, err)
			}
		})
	}

	// E2EE enabled with missing key in SecretStore must fail fast with ErrSecretNotFound.
	e2eeRoot := "/virtual/minds/e2ee-locked"
	e2eeManifest := `{"mindId":"mind_sec","name":"Locked","formatVersion":1,"sync":{"enabled":true,"provider":"s3","target":"s3://b","e2eeEnabled":true,"e2eeKeyId":"missing-key"}}`
	if err := fsm.get(e2eeRoot).WriteFileAtomic(ctx, mind.ManifestRelPath, []byte(e2eeManifest), ports.WriteScopeSystem); err != nil {
		t.Fatalf("seed e2ee manifest: %v", err)
	}
	if _, err := svc.OpenMind(ctx, e2eeRoot); !errors.Is(err, ports.ErrSecretNotFound) {
		t.Fatalf("expected ErrSecretNotFound when E2EE key missing, got %v", err)
	}
}

func TestListAndSwitchMinds_LifecycleAndEvents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, _, _, bus := buildTestService(t, nil)

	var switchedEvents []mind.MindLifecycleEvent
	unsub := bus.Subscribe(mind.TopicMindSwitched, func(p any) {
		if ev, ok := p.(mind.MindLifecycleEvent); ok {
			switchedEvents = append(switchedEvents, ev)
		}
	})
	defer unsub()

	work, err := svc.CreateMind(ctx, mind.CreateMindRequest{
		RootDir: "/virtual/minds/work",
		MindID:  "mind_work",
		Name:    "Work Mind",
	})
	if err != nil {
		t.Fatalf("CreateMind work: %v", err)
	}
	personal, err := svc.CreateMind(ctx, mind.CreateMindRequest{
		RootDir: "/virtual/minds/personal",
		MindID:  "mind_personal",
		Name:    "Personal Mind",
	})
	if err != nil {
		t.Fatalf("CreateMind personal: %v", err)
	}

	if _, err := svc.OpenMind(ctx, work.RootDir); err != nil {
		t.Fatalf("OpenMind work: %v", err)
	}
	if got := svc.ActiveMind(); got == nil || got.Manifest.MindID != "mind_work" {
		t.Fatalf("expected active mind_work, got %+v", got)
	}

	switched, err := svc.SwitchMindByID(ctx, personal.Manifest.MindID)
	if err != nil {
		t.Fatalf("SwitchMindByID failed: %v", err)
	}
	if switched.Manifest.MindID != "mind_personal" {
		t.Fatalf("switched MindID = %q, want mind_personal", switched.Manifest.MindID)
	}
	if len(switchedEvents) != 1 || switchedEvents[0].PreviousMindID != "mind_work" || switchedEvents[0].MindID != "mind_personal" {
		t.Fatalf("unexpected switch events: %+v", switchedEvents)
	}

	summaries, err := svc.ListMinds(ctx)
	if err != nil {
		t.Fatalf("ListMinds failed: %v", err)
	}
	if len(summaries) != 2 {
		t.Fatalf("len(summaries) = %d, want 2", len(summaries))
	}
	activeCount := 0
	for _, s := range summaries {
		if s.Active {
			activeCount++
			if s.MindID != "mind_personal" {
				t.Fatalf("expected mind_personal active, got %s", s.MindID)
			}
		}
	}
	if activeCount != 1 {
		t.Fatalf("expected exactly 1 active Mind, got %d", activeCount)
	}
}

// slowRegistry yields mid-Load and tracks concurrent Load calls to verify serialization
// without relying on real-time sleep delays.
type slowRegistry struct {
	*MemoryRegistryStore
	inFlight *atomic.Int32
	overlap  *atomic.Bool
}

func (s slowRegistry) Load(ctx context.Context) (mind.RegistrySnapshot, error) {
	if s.inFlight.Add(1) > 1 {
		s.overlap.Store(true)
	}
	defer s.inFlight.Add(-1)
	snap, err := s.MemoryRegistryStore.Load(ctx)
	runtime.Gosched()
	return snap, err
}

func TestService_ConcurrentCreateMindDoesNotLoseRegistryEntries(t *testing.T) {
	ctx := context.Background()
	reg := slowRegistry{
		MemoryRegistryStore: NewMemoryRegistryStore(),
		inFlight:            &atomic.Int32{},
		overlap:             &atomic.Bool{},
	}
	svc, err := mind.NewService(mind.Dependencies{
		Clock:           testkit.NewFixedClock(time.Date(2026, 11, 28, 14, 0, 0, 0, time.UTC)),
		EventBus:        testkit.NewInMemoryEventBus(),
		SecretStore:     testkit.NewFakeSecretStore(nil),
		MindFSFactory:   newFSMap().factory,
		Scaffolder:      NewMemoryDirScaffolder(),
		Registry:        reg,
		DefaultMindsDir: "/virtual/minds",
	})
	if err != nil {
		t.Fatal(err)
	}

	const n = 8
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, cErr := svc.CreateMind(ctx, mind.CreateMindRequest{
				Name:    fmt.Sprintf("Mind %d", i),
				RootDir: fmt.Sprintf("/virtual/minds/m%d", i),
			})
			if cErr != nil {
				t.Errorf("CreateMind %d: %v", i, cErr)
			}
		}(i)
	}
	wg.Wait()

	snap, err := reg.MemoryRegistryStore.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Minds) != n {
		t.Fatalf("registry has %d entries, want %d (lost updates)", len(snap.Minds), n)
	}
	if reg.overlap.Load() {
		t.Fatalf("expected Registry.Load calls to be serialized without overlap")
	}
}

func TestService_ListMindsPrunesDeletedDirectories(t *testing.T) {
	ctx := context.Background()
	fss := newFSMap()
	reg := NewMemoryRegistryStore()
	svc, err := mind.NewService(mind.Dependencies{
		DefaultMindsDir: "/virtual/minds",
		Clock:           testkit.NewFixedClock(time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)),
		EventBus:        testkit.NewInMemoryEventBus(),
		SecretStore:     testkit.NewFakeSecretStore(nil),
		Registry:        reg,
		Scaffolder:      NewMemoryDirScaffolder(),
		MindFSFactory:   fss.factory,
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.CreateMind(ctx, mind.CreateMindRequest{
		MindID:  "mind_keep",
		Name:    "Keep",
		RootDir: "/virtual/minds/Keep",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateMind(ctx, mind.CreateMindRequest{
		MindID:  "mind_deleted",
		Name:    "Deleted",
		RootDir: "/virtual/minds/Deleted",
	}); err != nil {
		t.Fatal(err)
	}

	// Simulate deleting the Mind directory on disk.
	fss.mu.Lock()
	delete(fss.fss, "/virtual/minds/Deleted")
	fss.mu.Unlock()

	summaries, err := svc.ListMinds(ctx)
	if err != nil {
		t.Fatalf("ListMinds failed: %v", err)
	}
	if len(summaries) != 1 || summaries[0].MindID != "mind_keep" {
		t.Fatalf("expected only mind_keep after directory deletion, got %+v", summaries)
	}
}

func TestService_RenameAndDeleteMindByID(t *testing.T) {
	ctx := context.Background()
	fss := newFSMap()
	reg := NewMemoryRegistryStore()
	svc, err := mind.NewService(mind.Dependencies{
		DefaultMindsDir: "/virtual/minds",
		Clock:           testkit.NewFixedClock(time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)),
		EventBus:        testkit.NewInMemoryEventBus(),
		SecretStore:     testkit.NewFakeSecretStore(nil),
		Registry:        reg,
		Scaffolder:      NewMemoryDirScaffolder(),
		MindFSFactory:   fss.factory,
	})
	if err != nil {
		t.Fatal(err)
	}

	m1, err := svc.CreateMind(ctx, mind.CreateMindRequest{
		MindID:  "mind_one",
		Name:    "One",
		RootDir: "/virtual/minds/One",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SwitchMindByID(ctx, m1.Manifest.MindID); err != nil {
		t.Fatal(err)
	}

	renamed, err := svc.RenameMindByID(ctx, m1.Manifest.MindID, "Renamed One")
	if err != nil {
		t.Fatalf("RenameMindByID failed: %v", err)
	}
	if renamed.Manifest.Name != "Renamed One" {
		t.Fatalf("expected Renamed One, got %q", renamed.Manifest.Name)
	}
	if svc.ActiveMind() == nil || svc.ActiveMind().Manifest.Name != "Renamed One" {
		t.Fatalf("expected ActiveMind updated to Renamed One, got %+v", svc.ActiveMind())
	}

	if err := svc.DeleteMindByID(ctx, m1.Manifest.MindID); err != nil {
		t.Fatalf("DeleteMindByID failed: %v", err)
	}
	if svc.ActiveMind() != nil {
		t.Fatalf("expected ActiveMind nil after deleting active mind, got %+v", svc.ActiveMind())
	}
	list, err := svc.ListMinds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("expected 0 minds after delete, got %+v", list)
	}
}

func TestService_MindsDirPersistenceAndRelocateRoots(t *testing.T) {
	ctx := context.Background()
	fss := newFSMap()
	reg := NewMemoryRegistryStore()
	svc, err := mind.NewService(mind.Dependencies{
		DefaultMindsDir: "/virtual/default",
		Clock:           testkit.NewFixedClock(time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)),
		EventBus:        testkit.NewInMemoryEventBus(),
		SecretStore:     testkit.NewFakeSecretStore(nil),
		Registry:        reg,
		Scaffolder:      NewMemoryDirScaffolder(),
		MindFSFactory:   fss.factory,
	})
	if err != nil {
		t.Fatal(err)
	}

	dir, configured, err := svc.GetMindsDir(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if dir != "/virtual/default" || configured {
		t.Fatalf("expected unconfigured /virtual/default, got (%q, %v)", dir, configured)
	}

	if _, err := svc.SetMindsDir(ctx, "/virtual/custom"); err != nil {
		t.Fatal(err)
	}
	dir, configured, err = svc.GetMindsDir(ctx)
	if err != nil || dir != "/virtual/custom" || !configured {
		t.Fatalf("expected configured /virtual/custom, got (%q, %v, %v)", dir, configured, err)
	}

	m1, err := svc.CreateMind(ctx, mind.CreateMindRequest{
		MindID:  "mind_work",
		Name:    "Work",
		RootDir: "/virtual/custom/Work",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SwitchMindByID(ctx, m1.Manifest.MindID); err != nil {
		t.Fatal(err)
	}

	// Simulate moving the Mind directory to /virtual/relocated/Work in the underlying FS map.
	fss.mu.Lock()
	fss.fss["/virtual/relocated/Work"] = fss.fss["/virtual/custom/Work"]
	delete(fss.fss, "/virtual/custom/Work")
	fss.mu.Unlock()

	if err := svc.RelocateMindRoots(ctx, map[string]string{
		m1.Manifest.MindID: "/virtual/relocated/Work",
	}); err != nil {
		t.Fatalf("RelocateMindRoots failed: %v", err)
	}

	if svc.ActiveMind() == nil || svc.ActiveMind().RootDir != "/virtual/relocated/Work" {
		t.Fatalf("expected active Mind RootDir updated, got %+v", svc.ActiveMind())
	}
	listed, err := svc.ListMinds(ctx)
	if err != nil || len(listed) != 1 || listed[0].RootDir != "/virtual/relocated/Work" {
		t.Fatalf("expected relocated mind in ListMinds, got %+v (err=%v)", listed, err)
	}
}
