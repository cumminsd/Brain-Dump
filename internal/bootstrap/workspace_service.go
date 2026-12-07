package bootstrap

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	stdsync "sync"
	"time"

	"github.com/darin/braindump/internal/ai"
	"github.com/darin/braindump/internal/assets"
	"github.com/darin/braindump/internal/events"
	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/migrate"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/plugins"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/recorder"
	"github.com/darin/braindump/internal/refactor"
	"github.com/darin/braindump/internal/semantic"
	"github.com/darin/braindump/internal/todos"
	"github.com/darin/braindump/internal/transcriber"
	"github.com/darin/braindump/internal/weblinks"
)

// ExplorerFile represents a file or directory entry returned to the frontend explorer.
type ExplorerFile struct {
	Path              string   `json:"path"`
	Name              string   `json:"name"`
	IsDir             bool     `json:"isDir"`
	IsProtectedEvents bool     `json:"isProtectedEvents,omitempty"`
	Title             string   `json:"title,omitempty"`
	Aliases           []string `json:"aliases,omitempty"`
}

// WorkspaceState summarizes the active Mind, available Minds, and top-level explorer items.
type WorkspaceState struct {
	ActiveMind *mind.MindSummary  `json:"activeMind"`
	Minds      []mind.MindSummary `json:"minds"`
	Files      []ExplorerFile     `json:"files"`
}

// NoteDocument is the serialized Markdown document payload for editor tabs.
type NoteDocument struct {
	RelPath string `json:"relPath"`
	Title   string `json:"title"`
	Content string `json:"content"`
	IsEvent bool   `json:"isEvent"`
}

// SearchHit represents a note or event match returned by SearchNotes.
type SearchHit struct {
	Path       string  `json:"path"`
	Title      string  `json:"title"`
	LineNumber int     `json:"lineNumber"`
	Snippet    string  `json:"snippet"`
	MatchType  string  `json:"matchType,omitempty"`
	Similarity float64 `json:"similarity,omitempty"`
}

// ObsidianMigrator abstracts the Obsidian migration pipeline for WorkspaceService.
type ObsidianMigrator interface {
	Scan(ctx context.Context, sourceDir, targetMindName string) (migrate.DryRunReport, error)
	Execute(ctx context.Context, sourceDir string, dstFS ports.MindFS, targetMindName string, opts migrate.ExecuteOptions) (migrate.ExecuteResult, error)
}

// MediaDeps groups injectable dependencies for audio recording, transcription, and AI workflows.
type MediaDeps struct {
	CaptureDriver      recorder.AudioCaptureDriver
	CommandRunner      transcriber.CommandRunner
	HTTPClient         ai.HTTPDoer
	WebFetcher         weblinks.PageFetcher
	TranscriberFactory TranscriberFactory
	AIProviderFactory  AIProviderFactory
}

// WorkspaceService exposes Mind, Note, Event, Daily Note, Todo, and Search operations to Wails.
type WorkspaceService struct {
	mindSvc              *mind.Service
	eventSvc             *events.Service
	refactorSvc          *refactor.Service
	migrateSvc           ObsidianMigrator
	secrets              ports.SecretStore
	remoteFactory        RemoteStoreFactory
	clock                ports.Clock
	bus                  ports.WindowEventBus
	defaultMindsDir      string
	logger               *slog.Logger
	mediaMu              stdsync.Mutex
	pluginMu             stdsync.Mutex
	activeRecorder       *recorder.Service
	activeRecorderMind   string
	captureDriver        recorder.AudioCaptureDriver
	commandRunner        transcriber.CommandRunner
	httpClient           ai.HTTPDoer
	webFetcher           weblinks.PageFetcher
	transcriberServices  map[string]*transcriber.Service
	pluginServices       map[string]*plugins.Service
	indexerMu            stdsync.Mutex
	indexers             map[string]*index.Indexer
	embeddingProvider    semantic.EmbeddingProvider
	embeddingSyncMu      stdsync.Mutex
	embeddingSyncRunning map[string]chan struct{}
	embeddingSyncCancel  map[string]context.CancelFunc
	embeddingSyncWg      stdsync.WaitGroup
	modelsDir            string
	modelCatalog         []semantic.ModelSpec
	modelHTTPClient      *http.Client
	transcriberFactory   TranscriberFactory
	aiProviderFactory    AIProviderFactory
	prunerMu             stdsync.Mutex
	pruner               *assets.Pruner
	prunerMindID         string
	prunerCancel         context.CancelFunc
	s3RegionEndpoint     string
	s3RegionClient       *http.Client
}

// NewWorkspaceService constructs a WorkspaceService from wired domain services with default media adapters.
func NewWorkspaceService(
	mindSvc *mind.Service,
	eventSvc *events.Service,
	refactorSvc *refactor.Service,
	migrateSvc ObsidianMigrator,
	secrets ports.SecretStore,
	remoteFactory RemoteStoreFactory,
	clock ports.Clock,
	bus ports.WindowEventBus,
	defaultMindsDir string,
	logger *slog.Logger,
) (*WorkspaceService, error) {
	return NewWorkspaceServiceWithMedia(
		mindSvc,
		eventSvc,
		refactorSvc,
		migrateSvc,
		secrets,
		remoteFactory,
		clock,
		bus,
		defaultMindsDir,
		logger,
		MediaDeps{},
	)
}

// NewWorkspaceServiceWithMedia constructs a WorkspaceService with explicit media/AI dependencies.
func NewWorkspaceServiceWithMedia(
	mindSvc *mind.Service,
	eventSvc *events.Service,
	refactorSvc *refactor.Service,
	migrateSvc ObsidianMigrator,
	secrets ports.SecretStore,
	remoteFactory RemoteStoreFactory,
	clock ports.Clock,
	bus ports.WindowEventBus,
	defaultMindsDir string,
	logger *slog.Logger,
	media MediaDeps,
) (*WorkspaceService, error) {
	if mindSvc == nil {
		return nil, errors.New("mindSvc dependency is required")
	}
	if eventSvc == nil {
		return nil, errors.New("eventSvc dependency is required")
	}
	if refactorSvc == nil {
		return nil, errors.New("refactorSvc dependency is required")
	}
	if migrateSvc == nil {
		return nil, errors.New("migrateSvc dependency is required")
	}
	if secrets == nil {
		return nil, errors.New("secrets dependency is required")
	}
	if remoteFactory == nil {
		return nil, errors.New("remoteFactory dependency is required")
	}
	if clock == nil {
		return nil, errors.New("clock dependency is required")
	}
	if bus == nil {
		return nil, errors.New("bus dependency is required")
	}
	if strings.TrimSpace(defaultMindsDir) == "" {
		return nil, errors.New("defaultMindsDir is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	if media.CaptureDriver == nil {
		media.CaptureDriver = recorder.NewOSCaptureDriver()
	}
	if media.CommandRunner == nil {
		media.CommandRunner = transcriber.ExecCommandRunner{}
	}
	if media.HTTPClient == nil {
		media.HTTPClient = &http.Client{Timeout: defaultMediaHTTPTimeout}
	}
	return &WorkspaceService{
		mindSvc:             mindSvc,
		eventSvc:            eventSvc,
		refactorSvc:         refactorSvc,
		migrateSvc:          migrateSvc,
		secrets:             secrets,
		remoteFactory:       remoteFactory,
		clock:               clock,
		bus:                 bus,
		defaultMindsDir:     defaultMindsDir,
		logger:              logger,
		captureDriver:       media.CaptureDriver,
		commandRunner:       media.CommandRunner,
		httpClient:          media.HTTPClient,
		webFetcher:          media.WebFetcher,
		transcriberServices: make(map[string]*transcriber.Service),
		pluginServices:      make(map[string]*plugins.Service),
		indexers:            make(map[string]*index.Indexer),
		transcriberFactory:  media.TranscriberFactory,
		aiProviderFactory:   media.AIProviderFactory,
	}, nil
}

func (s *WorkspaceService) requireActiveMind(ctx context.Context) (*mind.Mind, error) {
	if active := s.mindSvc.ActiveMind(); active != nil {
		s.syncAssetPruner(active)
		return active, nil
	}
	minds, err := s.mindSvc.ListMinds(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range minds {
		if m.Active {
			opened, openErr := s.mindSvc.SwitchMindByID(ctx, m.MindID)
			if openErr == nil {
				s.syncAssetPruner(opened)
			}
			return opened, openErr
		}
	}
	return nil, errors.New("no active Mind; create or open a Mind first")
}

// GetWorkspaceState returns the current Mind summary, known Minds, and Mind files.
func (s *WorkspaceService) GetWorkspaceState(ctx context.Context) (WorkspaceState, error) {
	minds, err := s.mindSvc.ListMinds(ctx)
	if err != nil {
		return WorkspaceState{}, err
	}
	active := s.mindSvc.ActiveMind()
	if active == nil && len(minds) > 0 {
		targetID := minds[0].MindID
		for _, m := range minds {
			if m.Active {
				targetID = m.MindID
				break
			}
		}
		opened, openErr := s.mindSvc.SwitchMindByID(ctx, targetID)
		if openErr != nil {
			s.logger.Error("auto-open active mind failed", "mindId", targetID, "error", openErr)
			return WorkspaceState{}, openErr
		}
		active = opened
		minds, err = s.mindSvc.ListMinds(ctx)
		if err != nil {
			s.logger.Error("list minds failed after switch", "mindId", targetID, "error", err)
			return WorkspaceState{}, err
		}
	}

	var activeSummary *mind.MindSummary
	var files []ExplorerFile
	if active != nil {
		s.syncAssetPruner(active)
		s.triggerBackgroundEmbeddingSync(active)
		activeSummary = &mind.MindSummary{
			MindID:  active.Manifest.MindID,
			Name:    active.Manifest.Name,
			RootDir: active.RootDir,
			Active:  true,
		}
		files, err = s.listFilesForMind(ctx, active)
		if err != nil {
			return WorkspaceState{}, err
		}
	}
	return WorkspaceState{
		ActiveMind: activeSummary,
		Minds:      minds,
		Files:      files,
	}, nil
}

// CreateMind creates a new Mind with the given name, activates it, and returns the updated WorkspaceState.
func (s *WorkspaceService) CreateMind(ctx context.Context, name string) (WorkspaceState, error) {
	created, err := s.createMindRecord(ctx, name)
	if err != nil {
		return WorkspaceState{}, err
	}
	if _, err := s.mindSvc.SwitchMindByID(ctx, created.Manifest.MindID); err != nil {
		return WorkspaceState{}, err
	}
	return s.GetWorkspaceState(ctx)
}

func (s *WorkspaceService) createMindRecord(ctx context.Context, name string) (*mind.Mind, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil, errors.New("mind name cannot be empty")
	}
	if strings.TrimSpace(s.defaultMindsDir) == "" {
		return nil, errors.New("defaultMindsDir is not configured")
	}
	dirName := strings.ReplaceAll(trimmed, "/", "-")
	dirName = strings.ReplaceAll(dirName, "\\", "-")
	if dirName == "." || dirName == ".." || strings.Contains(dirName, "..") {
		return nil, errors.New("invalid mind name")
	}
	rootDir := filepath.Join(s.defaultMindsDir, dirName)
	rel, relErr := filepath.Rel(filepath.Clean(s.defaultMindsDir), filepath.Clean(rootDir))
	if relErr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, errors.New("mind directory escapes defaultMindsDir")
	}
	return s.mindSvc.CreateMind(ctx, mind.CreateMindRequest{
		RootDir: rootDir,
		Name:    trimmed,
	})
}

// SwitchMind activates an existing Mind by ID and returns the updated WorkspaceState.
func (s *WorkspaceService) SwitchMind(ctx context.Context, mindID string) (WorkspaceState, error) {
	trimmedID := strings.TrimSpace(mindID)
	if active := s.mindSvc.ActiveMind(); active != nil && active.Manifest.MindID != trimmedID {
		s.syncActiveMindIfEnabled(ctx)
	}
	if _, err := s.mindSvc.SwitchMindByID(ctx, trimmedID); err != nil {
		return WorkspaceState{}, err
	}
	return s.GetWorkspaceState(ctx)
}

// RenameMind renames an existing Mind by ID and returns the updated WorkspaceState.
func (s *WorkspaceService) RenameMind(ctx context.Context, mindID, newName string) (WorkspaceState, error) {
	if _, err := s.mindSvc.RenameMindByID(ctx, mindID, newName); err != nil {
		return WorkspaceState{}, err
	}
	return s.GetWorkspaceState(ctx)
}

// DeleteMind unregisters an existing Mind, removes its directory on disk, and returns the updated WorkspaceState.
func (s *WorkspaceService) DeleteMind(ctx context.Context, mindID string) (WorkspaceState, error) {
	trimmedID := strings.TrimSpace(mindID)
	if trimmedID == "" {
		return WorkspaceState{}, errors.New("mindId cannot be empty")
	}
	minds, err := s.mindSvc.ListMinds(ctx)
	if err != nil {
		return WorkspaceState{}, err
	}
	var targetRoot string
	for _, m := range minds {
		if m.MindID == trimmedID {
			targetRoot = m.RootDir
			break
		}
	}
	if err := s.mindSvc.DeleteMindByID(ctx, trimmedID); err != nil {
		return WorkspaceState{}, err
	}
	s.closeIndexer(trimmedID)
	if targetRoot != "" {
		if rmErr := os.RemoveAll(targetRoot); rmErr != nil {
			s.logger.Warn("failed removing deleted mind directory", "mindId", trimmedID, "rootDir", targetRoot, "err", rmErr)
		}
	}
	return s.GetWorkspaceState(ctx)
}

// ListFiles returns visible files and folders in the active Mind (excluding .braindump/).
func (s *WorkspaceService) ListFiles(ctx context.Context) ([]ExplorerFile, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return nil, err
	}
	return s.listFilesForMind(ctx, active)
}

func (s *WorkspaceService) listFilesForMind(ctx context.Context, active *mind.Mind) ([]ExplorerFile, error) {
	entries, err := active.FS.ListFiles(ctx)
	if err != nil {
		return nil, err
	}
	seenDirs := map[string]bool{
		"events": true,
	}
	out := []ExplorerFile{
		{
			Path:              "events",
			Name:              "events",
			IsDir:             true,
			IsProtectedEvents: true,
		},
	}
	for _, entry := range entries {
		clean := path.Clean(strings.ReplaceAll(entry.RelPath, "\\", "/"))
		if clean == "." || strings.HasPrefix(clean, ".braindump") {
			continue
		}
		dir := path.Dir(clean)
		for dir != "." && dir != "" && !seenDirs[dir] {
			seenDirs[dir] = true
			out = append(out, ExplorerFile{
				Path:  dir,
				Name:  path.Base(dir),
				IsDir: true,
			})
			dir = path.Dir(dir)
		}
		var aliases []string
		var title string
		if strings.HasSuffix(strings.ToLower(clean), ".md") {
			if raw, readErr := active.FS.ReadFile(ctx, clean); readErr == nil {
				if strings.HasPrefix(clean, "events/") {
					title = events.ExtractEventTitle(clean, string(raw))
				} else {
					aliases = extractFrontmatterAliases(string(raw))
				}
			} else {
				s.logger.Warn("failed reading note for metadata extraction", "relPath", clean, "error", readErr)
			}
		}
		out = append(out, ExplorerFile{
			Path:    clean,
			Name:    path.Base(clean),
			IsDir:   false,
			Title:   title,
			Aliases: aliases,
		})
	}
	if dirs, dirErr := active.FS.ListDirs(ctx); dirErr == nil {
		for _, d := range dirs {
			cleanDir := path.Clean(strings.ReplaceAll(d, "\\", "/"))
			if cleanDir == "." || strings.HasPrefix(cleanDir, ".braindump") || seenDirs[cleanDir] {
				continue
			}
			seenDirs[cleanDir] = true
			out = append(out, ExplorerFile{
				Path:  cleanDir,
				Name:  path.Base(cleanDir),
				IsDir: true,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

// ReadNote loads a note or event file from the active Mind, reconciling any stale ## Events footer on Notes.
func (s *WorkspaceService) ReadNote(ctx context.Context, relPath string) (NoteDocument, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return NoteDocument{}, err
	}
	clean, err := normalizeMarkdownRelPath(relPath)
	if err != nil {
		return NoteDocument{}, err
	}
	isEvent := strings.HasPrefix(clean, "events/")
	if !isEvent {
		if idx, idxErr := s.ensureIndexer(ctx, active); idxErr == nil {
			_, _ = idx.IndexAll(ctx)
			if evRecs, listErr := idx.ListEventsForNote(ctx, clean); listErr == nil {
				linkedRefs := make([]events.LinkedEventRef, 0, len(evRecs))
				for _, rec := range evRecs {
					occurredAt, parseErr := time.Parse(time.RFC3339, rec.OccurredAtISO)
					if parseErr != nil {
						occurredAt, _ = time.ParseInLocation("2006-01-02T15:04:05", rec.OccurredAtISO, time.Local)
					}
					linkedRefs = append(linkedRefs, events.LinkedEventRef{
						RelPath:    rec.Path,
						OccurredAt: occurredAt,
						Title:      rec.Title,
					})
				}
				if verified, vErr := s.eventSvc.VerifyOnOpen(ctx, active.FS, clean, linkedRefs); vErr == nil {
					if verified.Repaired {
						_, _ = idx.IndexFile(ctx, clean)
					}
					return NoteDocument{
						RelPath: clean,
						Title:   strings.TrimSuffix(path.Base(clean), ".md"),
						Content: verified.Content,
						IsEvent: false,
					}, nil
				}
			}
		}
	}
	raw, err := active.FS.ReadFile(ctx, clean)
	if err != nil {
		return NoteDocument{}, err
	}
	return NoteDocument{
		RelPath: clean,
		Title:   strings.TrimSuffix(path.Base(clean), ".md"),
		Content: string(raw),
		IsEvent: isEvent,
	}, nil
}

func (s *WorkspaceService) ensureIndexer(ctx context.Context, active *mind.Mind) (*index.Indexer, error) {
	if active == nil {
		return nil, errors.New("active mind is required")
	}
	mindID := active.Manifest.MindID
	s.indexerMu.Lock()
	if s.indexers == nil {
		s.indexers = make(map[string]*index.Indexer)
	}
	if existing, ok := s.indexers[mindID]; ok {
		s.indexerMu.Unlock()
		return existing, nil
	}
	s.indexerMu.Unlock()

	dbPath := ":memory:"
	if active.RootDir != "" {
		if st, err := os.Stat(active.RootDir); err == nil && st.IsDir() {
			dbPath = filepath.Join(active.RootDir, ".braindump", "index.sqlite")
		}
	}
	store, err := index.OpenStore(ctx, dbPath)
	if err != nil {
		return nil, err
	}
	idx, err := index.NewIndexer(index.IndexerDeps{
		Store:    store,
		MindFS:   active.FS,
		Clock:    s.clock,
		EventBus: s.bus,
	})
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	if _, err := idx.IndexAll(ctx); err != nil {
		_ = store.Close()
		return nil, err
	}

	s.indexerMu.Lock()
	if existing, ok := s.indexers[mindID]; ok {
		s.indexerMu.Unlock()
		_ = store.Close()
		return existing, nil
	}
	s.indexers[mindID] = idx
	s.indexerMu.Unlock()
	return idx, nil
}

func (s *WorkspaceService) closeIndexer(mindID string) {
	s.stopBackgroundEmbeddingSync(mindID)
	s.indexerMu.Lock()
	idx, ok := s.indexers[mindID]
	if ok {
		delete(s.indexers, mindID)
	}
	s.indexerMu.Unlock()
	if ok && idx != nil && idx.Store() != nil {
		_ = idx.Store().Close()
	}
}

// SetEmbeddingProvider configures an optional pure-Go EmbeddingProvider for hybrid semantic search.
//
//wails:ignore
func (s *WorkspaceService) SetEmbeddingProvider(provider semantic.EmbeddingProvider) {
	s.stopAllBackgroundEmbeddingSyncs()
	s.indexerMu.Lock()
	s.embeddingProvider = provider
	s.indexerMu.Unlock()
	if provider != nil {
		if active := s.mindSvc.ActiveMind(); active != nil {
			s.triggerBackgroundEmbeddingSync(active)
		} else {
			s.emitSemanticIndexState("indexed", provider.ModelID())
		}
	} else {
		s.emitSemanticIndexState("disabled", "")
	}
}

func (s *WorkspaceService) emitSemanticIndexState(state, modelID string, progress ...int) {
	if s.bus == nil {
		return
	}
	payload := map[string]any{
		"state":   state,
		"modelId": modelID,
	}
	if len(progress) >= 2 {
		payload["completed"] = progress[0]
		payload["total"] = progress[1]
	}
	s.bus.Emit("semantic:index", payload)
}

func (s *WorkspaceService) triggerBackgroundEmbeddingSync(active *mind.Mind) <-chan struct{} {
	if active == nil {
		return nil
	}
	s.indexerMu.Lock()
	emb := s.embeddingProvider
	s.indexerMu.Unlock()
	if emb == nil {
		return nil
	}
	mindID := active.Manifest.MindID

	s.embeddingSyncMu.Lock()
	if s.embeddingSyncRunning == nil {
		s.embeddingSyncRunning = make(map[string]chan struct{})
		s.embeddingSyncCancel = make(map[string]context.CancelFunc)
	}
	if ch, ok := s.embeddingSyncRunning[mindID]; ok {
		s.embeddingSyncMu.Unlock()
		return ch
	}
	syncCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.embeddingSyncRunning[mindID] = done
	s.embeddingSyncCancel[mindID] = cancel
	s.embeddingSyncWg.Add(1)
	s.embeddingSyncMu.Unlock()

	modelID := emb.ModelID()

	go func() {
		defer func() {
			cancel()
			s.embeddingSyncMu.Lock()
			if s.embeddingSyncRunning != nil && s.embeddingSyncRunning[mindID] == done {
				delete(s.embeddingSyncRunning, mindID)
				delete(s.embeddingSyncCancel, mindID)
			}
			s.embeddingSyncMu.Unlock()
			s.indexerMu.Lock()
			currentEmb := s.embeddingProvider
			s.indexerMu.Unlock()
			if currentEmb != nil {
				s.emitSemanticIndexState("indexed", currentEmb.ModelID())
			} else {
				s.emitSemanticIndexState("disabled", "")
			}
			close(done)
			s.embeddingSyncWg.Done()
		}()
		idx, err := s.ensureIndexer(syncCtx, active)
		if err != nil {
			return
		}
		if _, idxErr := idx.IndexAll(syncCtx); idxErr != nil && !errors.Is(idxErr, context.Canceled) {
			s.logger.Warn("background index refresh failed", "error", idxErr)
		}
		if _, err := idx.SyncEmbeddingsWithProgress(syncCtx, emb, func(completed, total int) {
			s.emitSemanticIndexState("indexing", modelID, completed, total)
		}); err != nil && !errors.Is(err, context.Canceled) {
			s.logger.Warn("background semantic embedding sync failed", "error", err)
		}
	}()
	return done
}

func (s *WorkspaceService) stopBackgroundEmbeddingSync(mindID string) {
	s.embeddingSyncMu.Lock()
	cancel := s.embeddingSyncCancel[mindID]
	done := s.embeddingSyncRunning[mindID]
	delete(s.embeddingSyncCancel, mindID)
	delete(s.embeddingSyncRunning, mindID)
	s.embeddingSyncMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (s *WorkspaceService) stopAllBackgroundEmbeddingSyncs() {
	s.embeddingSyncMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(s.embeddingSyncCancel))
	for _, cancel := range s.embeddingSyncCancel {
		if cancel != nil {
			cancels = append(cancels, cancel)
		}
	}
	s.embeddingSyncCancel = nil
	s.embeddingSyncRunning = nil
	s.embeddingSyncMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	s.embeddingSyncWg.Wait()
}

// ConfigureSemanticModels configures the data-only models directory and optional HTTP client/catalog for model installation.
//
//wails:ignore
func (s *WorkspaceService) ConfigureSemanticModels(modelsDir string, client *http.Client, catalog []semantic.ModelSpec) {
	s.indexerMu.Lock()
	s.modelsDir = strings.TrimSpace(modelsDir)
	s.modelHTTPClient = client
	if len(catalog) > 0 {
		s.modelCatalog = append([]semantic.ModelSpec(nil), catalog...)
	}
	s.indexerMu.Unlock()
}

// SemanticModelDTO describes a built-in semantic search model and its local install/active state.
type SemanticModelDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Dimensions  int    `json:"dimensions"`
	SizeMB      int    `json:"sizeMb"`
	Installed   bool   `json:"installed"`
	Active      bool   `json:"active"`
}

// SemanticSearchStatus summarizes the active local semantic search model and available catalog.
type SemanticSearchStatus struct {
	ActiveModelID string             `json:"activeModelId"`
	ModelsDir     string             `json:"modelsDir"`
	Indexing      bool               `json:"indexing"`
	Models        []SemanticModelDTO `json:"models"`
}

func (s *WorkspaceService) currentModelCatalogLocked() []semantic.ModelSpec {
	if len(s.modelCatalog) > 0 {
		return s.modelCatalog
	}
	return semantic.BuiltInModelCatalog()
}

// GetSemanticSearchStatus returns the current active semantic model and available catalog.
func (s *WorkspaceService) GetSemanticSearchStatus() SemanticSearchStatus {
	s.indexerMu.Lock()
	modelsDir := s.modelsDir
	var activeID string
	if s.embeddingProvider != nil {
		activeID = s.embeddingProvider.ModelID()
	}
	catalog := append([]semantic.ModelSpec(nil), s.currentModelCatalogLocked()...)
	s.indexerMu.Unlock()

	models := make([]SemanticModelDTO, 0, len(catalog))
	for _, spec := range catalog {
		installed := semantic.IsModelInstalled(modelsDir, spec.ID)
		models = append(models, SemanticModelDTO{
			ID:          spec.ID,
			Name:        spec.Name,
			Description: spec.Description,
			Dimensions:  spec.Dimensions,
			SizeMB:      spec.SizeMB,
			Installed:   installed,
			Active:      activeID != "" && activeID == spec.ID,
		})
	}
	s.embeddingSyncMu.Lock()
	indexing := len(s.embeddingSyncRunning) > 0
	s.embeddingSyncMu.Unlock()

	return SemanticSearchStatus{
		ActiveModelID: activeID,
		ModelsDir:     modelsDir,
		Indexing:      indexing,
		Models:        models,
	}
}

// InstallSemanticModel downloads a data-only model into modelsDir, loads it in pure Go, and activates it.
func (s *WorkspaceService) InstallSemanticModel(ctx context.Context, modelID string) (SemanticSearchStatus, error) {
	s.indexerMu.Lock()
	modelsDir := s.modelsDir
	client := s.modelHTTPClient
	catalog := append([]semantic.ModelSpec(nil), s.currentModelCatalogLocked()...)
	s.indexerMu.Unlock()

	if modelsDir == "" {
		return SemanticSearchStatus{}, errors.New("models directory is not configured")
	}
	trimmedID := strings.TrimSpace(modelID)
	var found semantic.ModelSpec
	var ok bool
	for _, spec := range catalog {
		if spec.ID == trimmedID {
			found = spec
			ok = true
			break
		}
	}
	if !ok {
		return SemanticSearchStatus{}, fmt.Errorf("unknown semantic model %q", modelID)
	}

	destDir, err := semantic.DownloadModelFiles(ctx, client, modelsDir, found)
	if err != nil {
		return SemanticSearchStatus{}, err
	}
	model, err := semantic.LoadSafetensorsModel(destDir, found.ID)
	if err != nil {
		return SemanticSearchStatus{}, err
	}
	_ = os.WriteFile(filepath.Join(modelsDir, "active.txt"), []byte(found.ID+"\n"), 0o644)
	s.SetEmbeddingProvider(model)
	return s.GetSemanticSearchStatus(), nil
}

// SelectSemanticModel activates an installed local model (or disables semantic search when modelID is empty).
func (s *WorkspaceService) SelectSemanticModel(_ context.Context, modelID string) (SemanticSearchStatus, error) {
	s.indexerMu.Lock()
	modelsDir := s.modelsDir
	s.indexerMu.Unlock()

	trimmedID := strings.TrimSpace(modelID)
	if trimmedID == "" {
		if modelsDir != "" {
			_ = os.MkdirAll(modelsDir, 0o750)
			_ = os.WriteFile(filepath.Join(modelsDir, "active.txt"), []byte(""), 0o644)
		}
		s.SetEmbeddingProvider(nil)
		return s.GetSemanticSearchStatus(), nil
	}
	if modelsDir == "" || !semantic.IsModelInstalled(modelsDir, trimmedID) {
		return SemanticSearchStatus{}, fmt.Errorf("semantic model %q is not installed", trimmedID)
	}
	model, err := semantic.LoadSafetensorsModel(filepath.Join(modelsDir, trimmedID), trimmedID)
	if err != nil {
		return SemanticSearchStatus{}, err
	}
	_ = os.WriteFile(filepath.Join(modelsDir, "active.txt"), []byte(trimmedID+"\n"), 0o644)
	s.SetEmbeddingProvider(model)
	return s.GetSemanticSearchStatus(), nil
}

// ImportedAssetDTO describes a saved attachment routed into assets/<category>/.
type ImportedAssetDTO struct {
	RelPath       string `json:"relPath"`
	Category      string `json:"category"`
	Created       bool   `json:"created"`
	LinkMarkdown  string `json:"linkMarkdown"`
	EmbedMarkdown string `json:"embedMarkdown"`
}

// ImportAsset decodes base64 attachment bytes and routes them into the active Mind's assets/<category>/ folder.
func (s *WorkspaceService) ImportAsset(ctx context.Context, filename string, base64Data string) (ImportedAssetDTO, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return ImportedAssetDTO{}, err
	}
	raw, err := base64.StdEncoding.DecodeString(base64Data)
	if err != nil {
		return ImportedAssetDTO{}, fmt.Errorf("invalid base64 asset data: %w", err)
	}
	router, err := assets.NewRouter(active.FS, s.clock)
	if err != nil {
		return ImportedAssetDTO{}, err
	}
	res, err := router.Route(ctx, filename, raw)
	if err != nil {
		return ImportedAssetDTO{}, err
	}
	return ImportedAssetDTO{
		RelPath:       res.RelPath,
		Category:      string(res.Category),
		Created:       res.Created,
		LinkMarkdown:  res.LinkMarkdown,
		EmbedMarkdown: res.EmbedMarkdown,
	}, nil
}

// ImportLocalFiles reads local OS file paths and routes them into the active Mind's assets/<category>/ folders.
func (s *WorkspaceService) ImportLocalFiles(ctx context.Context, paths []string) ([]ImportedAssetDTO, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return nil, err
	}
	router, err := assets.NewRouter(active.FS, s.clock)
	if err != nil {
		return nil, err
	}
	results := make([]ImportedAssetDTO, 0, len(paths))
	for _, localPath := range paths {
		raw, err := os.ReadFile(localPath)
		if err != nil {
			return nil, fmt.Errorf("read dropped file %s: %w", filepath.Base(localPath), err)
		}
		res, err := router.Route(ctx, filepath.Base(localPath), raw)
		if err != nil {
			return nil, err
		}
		results = append(results, ImportedAssetDTO{
			RelPath:       res.RelPath,
			Category:      string(res.Category),
			Created:       res.Created,
			LinkMarkdown:  res.LinkMarkdown,
			EmbedMarkdown: res.EmbedMarkdown,
		})
	}
	return results, nil
}

// DirtyBuffers implements assets.ActiveBufferProvider for orphan asset pruning.
func (s *WorkspaceService) DirtyBuffers(_ context.Context) ([]assets.DirtyBuffer, error) {
	return nil, nil
}

const defaultAssetPruneInterval = 5 * time.Minute

func (s *WorkspaceService) syncAssetPruner(active *mind.Mind) {
	if active == nil {
		s.stopAssetPruner()
		return
	}
	s.prunerMu.Lock()
	if s.prunerMindID == active.Manifest.MindID && s.prunerCancel != nil {
		s.prunerMu.Unlock()
		return
	}
	prevCancel := s.prunerCancel
	s.prunerCancel = nil
	s.pruner = nil
	s.prunerMindID = ""

	pruner, err := assets.NewPruner(assets.PrunerDeps{
		FS:       active.FS,
		Clock:    s.clock,
		Buffers:  s,
		Recorder: s,
		EventBus: s.bus,
	})
	if err != nil {
		s.prunerMu.Unlock()
		if prevCancel != nil {
			prevCancel()
		}
		s.logger.Warn("failed to initialize asset pruner", "mindId", active.Manifest.MindID, "error", err)
		return
	}
	prunerCtx, cancel := context.WithCancel(context.Background())
	s.pruner = pruner
	s.prunerMindID = active.Manifest.MindID
	s.prunerCancel = cancel
	s.prunerMu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}

	go func() {
		if runErr := pruner.StartScheduler(prunerCtx, defaultAssetPruneInterval); runErr != nil {
			s.logger.Warn("asset pruner scheduler exited with error", "error", runErr)
		}
	}()
}

func (s *WorkspaceService) stopAssetPruner() {
	s.prunerMu.Lock()
	cancel := s.prunerCancel
	s.prunerCancel = nil
	s.pruner = nil
	s.prunerMindID = ""
	s.prunerMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// PruneAssetsNow runs a single orphan asset prune pass on the active Mind.
func (s *WorkspaceService) PruneAssetsNow(ctx context.Context) (assets.PruneResult, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return assets.PruneResult{}, err
	}
	s.syncAssetPruner(active)
	s.prunerMu.Lock()
	pruner := s.pruner
	s.prunerMu.Unlock()
	if pruner == nil {
		return assets.PruneResult{}, errors.New("asset pruner is not initialized")
	}
	return pruner.PruneOnce(ctx)
}

// ReadAssetBase64 reads an asset under assets/ and returns its base64-encoded contents.
func (s *WorkspaceService) ReadAssetBase64(ctx context.Context, relPath string) (string, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return "", err
	}
	clean := path.Clean(strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/"))
	if !strings.HasPrefix(clean, "assets/") || strings.Contains(clean, "..") {
		return "", fmt.Errorf("invalid asset path %q", relPath)
	}
	raw, err := active.FS.ReadFile(ctx, clean)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(raw), nil
}

// CreateNote creates a new Markdown note (if it does not already exist) and returns its document.
func (s *WorkspaceService) CreateNote(ctx context.Context, relPath string) (NoteDocument, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return NoteDocument{}, err
	}
	clean, err := normalizeMarkdownRelPath(relPath)
	if err != nil {
		return NoteDocument{}, err
	}
	if strings.HasPrefix(clean, "events/") {
		return NoteDocument{}, errors.New("events must be created via QuickCapture or CreateEvent")
	}
	if existing, readErr := active.FS.ReadFile(ctx, clean); readErr == nil {
		return NoteDocument{
			RelPath: clean,
			Title:   strings.TrimSuffix(path.Base(clean), ".md"),
			Content: string(existing),
			IsEvent: false,
		}, nil
	} else if !errors.Is(readErr, ports.ErrFileNotFound) {
		return NoteDocument{}, readErr
	}
	title := strings.TrimSuffix(path.Base(clean), ".md")
	initial := fmt.Sprintf("# %s\n\n", title)
	if err := active.FS.WriteFileAtomic(ctx, clean, []byte(initial), ports.WriteScopeUser); err != nil {
		return NoteDocument{}, err
	}
	return NoteDocument{
		RelPath: clean,
		Title:   title,
		Content: initial,
		IsEvent: false,
	}, nil
}

// SaveNote writes Markdown content atomically to the active Mind.
func (s *WorkspaceService) SaveNote(ctx context.Context, relPath string, content string) error {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return err
	}
	clean, err := normalizeMarkdownRelPath(relPath)
	if err != nil {
		return err
	}
	scope := ports.WriteScopeUser
	var oldEventBytes []byte
	isEvent := strings.HasPrefix(clean, "events/")
	if isEvent {
		// Allow editing an existing event's content while keeping creation/renaming guarded.
		var statErr error
		oldEventBytes, statErr = active.FS.ReadFile(ctx, clean)
		if statErr != nil {
			return errors.New("events must be created via QuickCapture or CreateEvent")
		}
		scope = ports.WriteScopeEventEngine
	}
	if err := active.FS.WriteFileAtomic(ctx, clean, []byte(content), scope); err != nil {
		return err
	}
	if isEvent {
		return s.eventSvc.ReconcileEventEdits(ctx, active.FS, clean, string(oldEventBytes), content, func(raw string) string {
			stem := strings.TrimSuffix(raw, ".md")
			if target, rErr := s.ResolveWikiLink(ctx, stem); rErr == nil && target != "" {
				return target
			}
			return raw
		})
	}
	return nil
}

// RenameNote renames or moves a note while rewriting incoming WikiLinks.
func (s *WorkspaceService) RenameNote(ctx context.Context, oldPath string, newPath string) error {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return err
	}
	cleanOld, err := normalizeMarkdownRelPath(oldPath)
	if err != nil {
		return err
	}
	cleanNew, err := normalizeMarkdownRelPath(newPath)
	if err != nil {
		return err
	}
	_, err = s.refactorSvc.MoveOrRename(ctx, active.FS, cleanOld, cleanNew)
	return err
}

// MoveFile moves or renames any user file or folder while rewriting incoming WikiLinks.
func (s *WorkspaceService) MoveFile(ctx context.Context, oldPath string, newPath string) error {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return err
	}
	oldTrimmed := strings.ReplaceAll(strings.TrimSpace(oldPath), "\\", "/")
	newTrimmed := strings.ReplaceAll(strings.TrimSpace(newPath), "\\", "/")
	cleanOld, err := ports.NormalizeMindPath(oldTrimmed, ports.WriteScopeUser, true)
	if err != nil {
		return err
	}
	cleanNew, err := ports.NormalizeMindPath(newTrimmed, ports.WriteScopeUser, true)
	if err != nil {
		return err
	}
	if strings.HasSuffix(oldTrimmed, "/") {
		cleanOld += "/"
	}
	if strings.HasSuffix(newTrimmed, "/") {
		cleanNew += "/"
	}
	_, moveErr := s.refactorSvc.MoveOrRename(ctx, active.FS, cleanOld, cleanNew)
	if moveErr == nil {
		return nil
	}
	oldDir := strings.TrimSuffix(cleanOld, "/")
	newDir := strings.TrimSuffix(cleanNew, "/")
	if dirs, dirErr := active.FS.ListDirs(ctx); dirErr == nil {
		for _, d := range dirs {
			if d == oldDir {
				if err := active.FS.CreateDir(ctx, newDir, ports.WriteScopeUser); err != nil {
					return err
				}
				return active.FS.RemoveDir(ctx, oldDir, ports.WriteScopeUser)
			}
		}
	}
	return moveErr
}

// CreateFolder creates a user directory inside the active Mind.
func (s *WorkspaceService) CreateFolder(ctx context.Context, relDir string) error {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return err
	}
	clean, err := ports.NormalizeMindPath(relDir, ports.WriteScopeUser, true)
	if err != nil {
		return err
	}
	return active.FS.CreateDir(ctx, clean, ports.WriteScopeUser)
}

// DeleteFolder removes a user directory, its files, and incoming WikiLinks to any deleted notes.
func (s *WorkspaceService) DeleteFolder(ctx context.Context, relDir string) error {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return err
	}
	clean, err := ports.NormalizeMindPath(relDir, ports.WriteScopeUser, true)
	if err != nil {
		return err
	}
	entries, err := active.FS.ListFiles(ctx)
	if err != nil {
		return err
	}
	prefix := clean + "/"
	for _, entry := range entries {
		norm := path.Clean(strings.ReplaceAll(entry.RelPath, "\\", "/"))
		if !strings.HasPrefix(norm, prefix) {
			continue
		}
		if err := active.FS.Remove(ctx, norm, ports.WriteScopeUser); err != nil && !errors.Is(err, ports.ErrFileNotFound) {
			return err
		}
		if strings.HasSuffix(strings.ToLower(norm), ".md") && s.refactorSvc != nil {
			if _, linkErr := s.refactorSvc.RemoveIncomingLinks(ctx, active.FS, norm); linkErr != nil {
				return linkErr
			}
		}
	}
	return active.FS.RemoveDir(ctx, clean, ports.WriteScopeUser)
}

// DeleteNote removes a user note from the active Mind and cleans up incoming links (events/ cannot be deleted directly here).
func (s *WorkspaceService) DeleteNote(ctx context.Context, relPath string) error {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return err
	}
	clean, err := normalizeMarkdownRelPath(relPath)
	if err != nil {
		return err
	}
	if err := active.FS.Remove(ctx, clean, ports.WriteScopeUser); err != nil {
		return err
	}
	if s.refactorSvc != nil {
		if _, linkErr := s.refactorSvc.RemoveIncomingLinks(ctx, active.FS, clean); linkErr != nil {
			return linkErr
		}
	}
	return nil
}

// DeleteFile removes a Note or Event from the active Mind and cleans up incoming links Mind-wide.
func (s *WorkspaceService) DeleteFile(ctx context.Context, relPath string) error {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return err
	}
	clean := path.Clean(strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/"))
	if strings.HasPrefix(clean, "events/") {
		_, err := s.eventSvc.DeleteEvent(ctx, active.FS, clean)
		return err
	}
	return s.DeleteNote(ctx, clean)
}

// QuickCapture creates a timestamped Event from a quick capture entry.
func (s *WorkspaceService) QuickCapture(ctx context.Context, text string, linkedNotes []string) (events.EventRecord, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return events.EventRecord{}, err
	}
	resolved := make([]string, 0, len(linkedNotes))
	for _, raw := range linkedNotes {
		if target, rErr := s.ResolveWikiLink(ctx, raw); rErr == nil && target != "" {
			resolved = append(resolved, target)
		} else {
			if rErr != nil {
				s.logger.Warn("wiki link resolution fallback in QuickCapture", "target", raw, "error", rErr)
			}
			resolved = append(resolved, raw)
		}
	}
	return s.eventSvc.QuickCaptureEvent(ctx, active.FS, text, resolved)
}

// CreateEvent creates a structured Event at the requested timestamp (or now if empty).
func (s *WorkspaceService) CreateEvent(
	ctx context.Context,
	title string,
	occurredAtISO string,
	linkedNotes []string,
	body string,
) (events.EventRecord, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return events.EventRecord{}, err
	}
	occurredAt := s.clock.Now()
	if strings.TrimSpace(occurredAtISO) != "" {
		parsed, parseErr := time.Parse(time.RFC3339, occurredAtISO)
		if parseErr != nil {
			return events.EventRecord{}, fmt.Errorf("invalid occurredAtISO: %w", parseErr)
		}
		occurredAt = parsed
	}
	return s.eventSvc.CreateEvent(ctx, active.FS, events.CreateEventRequest{
		Title:      title,
		OccurredAt: occurredAt,
		Links:      linkedNotes,
		Body:       body,
	})
}

// GetDailyNote compiles the chronological Daily Note for YYYY-MM-DD.
func (s *WorkspaceService) GetDailyNote(ctx context.Context, dateYYYYMMDD string) (events.DailyNote, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return events.DailyNote{}, err
	}
	return s.eventSvc.CompileDailyNote(ctx, active.FS, dateYYYYMMDD)
}

// RescheduleEvent atomically reschedules an Event to newOccurredAtISO (RFC3339).
func (s *WorkspaceService) RescheduleEvent(
	ctx context.Context,
	oldEventPath string,
	newOccurredAtISO string,
) (events.RescheduleResult, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return events.RescheduleResult{}, err
	}
	parsed, parseErr := time.Parse(time.RFC3339, strings.TrimSpace(newOccurredAtISO))
	if parseErr != nil {
		parsedLocal, localErr := time.ParseInLocation("2006-01-02T15:04:05", strings.TrimSpace(newOccurredAtISO), time.Local)
		if localErr != nil {
			return events.RescheduleResult{}, fmt.Errorf("invalid newOccurredAtISO: %w", parseErr)
		}
		parsed = parsedLocal
	}
	cleanPath, err := normalizeMarkdownRelPath(oldEventPath)
	if err != nil {
		return events.RescheduleResult{}, err
	}
	if !strings.HasPrefix(cleanPath, "events/") {
		return events.RescheduleResult{}, events.ErrInvalidEventPath
	}
	return s.eventSvc.RescheduleEvent(ctx, active.FS, cleanPath, parsed)
}

// ListTodos returns todos across the active Mind filtered by mode ("open", "completed", "all").
func (s *WorkspaceService) ListTodos(ctx context.Context, filterMode string) ([]todos.Todo, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return nil, err
	}
	filter := todos.QueryFilter{Completed: todos.FilterAll}
	switch strings.ToLower(strings.TrimSpace(filterMode)) {
	case "open":
		filter.Completed = todos.FilterOpen
	case "completed", "done":
		filter.Completed = todos.FilterDone
	}
	return todos.QueryTodos(ctx, active.FS, filter)
}

// ToggleTodo atomically toggles a todo checkbox on disk.
func (s *WorkspaceService) ToggleTodo(
	ctx context.Context,
	relPath string,
	lineNumber int,
	lineFingerprint string,
	checked bool,
) (todos.Todo, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return todos.Todo{}, err
	}
	clean, err := normalizeMarkdownRelPath(relPath)
	if err != nil {
		return todos.Todo{}, err
	}
	todoSvc, err := todos.NewService(active.FS, s.clock, s.bus)
	if err != nil {
		return todos.Todo{}, err
	}
	return todoSvc.ToggleTodo(ctx, todos.ToggleRequest{
		SourcePath:      clean,
		LineNumber:      lineNumber,
		LineFingerprint: lineFingerprint,
		Completed:       checked,
	})
}

// SearchNotes performs a case-insensitive search across Markdown filenames and contents.
func (s *WorkspaceService) SearchNotes(ctx context.Context, query string) ([]SearchHit, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil, nil
	}
	if idx, idxErr := s.ensureIndexer(ctx, active); idxErr == nil {
		if _, indexErr := idx.IndexAll(ctx); indexErr != nil {
			s.logger.Warn("search index refresh failed", "error", indexErr)
		}
		ftsHits, ftsErr := idx.SearchFTS(ctx, query, 50)

		s.indexerMu.Lock()
		emb := s.embeddingProvider
		s.indexerMu.Unlock()

		if emb != nil {
			if done := s.triggerBackgroundEmbeddingSync(active); done != nil {
				timer := time.NewTimer(100 * time.Millisecond)
				select {
				case <-done:
				case <-timer.C:
				case <-ctx.Done():
				}
				timer.Stop()
			}
			semHits, semErr := idx.SearchSemantic(ctx, emb, query, 25)
			if semErr != nil {
				s.logger.Warn("semantic search failed", "error", semErr)
			}
			var lexHits []semantic.LexicalHit
			if ftsErr == nil {
				lexHits = make([]semantic.LexicalHit, 0, len(ftsHits))
				for _, h := range ftsHits {
					lexHits = append(lexHits, semantic.LexicalHit{
						Path:    h.Path,
						Title:   h.Title,
						Snippet: h.Snippet,
					})
				}
			}
			if len(lexHits) > 0 || len(semHits) > 0 {
				fused := semantic.ReciprocalRankFusion(lexHits, semHits, 50)
				out := make([]SearchHit, 0, len(fused))
				for _, r := range fused {
					title := r.Title
					if title == "" {
						title = strings.TrimSuffix(path.Base(r.Path), ".md")
					}
					out = append(out, SearchHit{
						Path:       r.Path,
						Title:      title,
						LineNumber: 1,
						Snippet:    strings.ReplaceAll(strings.ReplaceAll(r.Snippet, "<mark>", ""), "</mark>", ""),
						MatchType:  r.MatchType,
						Similarity: r.Similarity,
					})
				}
				return out, nil
			}
		} else if ftsErr == nil && len(ftsHits) > 0 {
			out := make([]SearchHit, 0, len(ftsHits))
			for _, h := range ftsHits {
				out = append(out, SearchHit{
					Path:       h.Path,
					Title:      h.Title,
					LineNumber: 1,
					Snippet:    strings.ReplaceAll(strings.ReplaceAll(h.Snippet, "<mark>", ""), "</mark>", ""),
					MatchType:  "lexical",
				})
			}
			return out, nil
		}
	}
	entries, err := active.FS.ListFiles(ctx)
	if err != nil {
		return nil, err
	}
	var hits []SearchHit
	for _, entry := range entries {
		clean := path.Clean(strings.ReplaceAll(entry.RelPath, "\\", "/"))
		if strings.HasPrefix(clean, ".braindump") || !strings.HasSuffix(strings.ToLower(clean), ".md") {
			continue
		}
		raw, readErr := active.FS.ReadFile(ctx, clean)
		if readErr != nil {
			s.logger.Warn("failed reading note during search", "relPath", clean, "error", readErr)
			continue
		}
		lines := strings.Split(string(raw), "\n")
		matchedLine := 0
		snippet := ""
		for idx, line := range lines {
			if strings.Contains(strings.ToLower(line), q) {
				matchedLine = idx + 1
				snippet = strings.TrimSpace(line)
				break
			}
		}
		if matchedLine > 0 || strings.Contains(strings.ToLower(clean), q) {
			if matchedLine == 0 {
				matchedLine = 1
				if len(lines) > 0 {
					snippet = strings.TrimSpace(lines[0])
				}
			}
			hits = append(hits, SearchHit{
				Path:       clean,
				Title:      strings.TrimSuffix(path.Base(clean), ".md"),
				LineNumber: matchedLine,
				Snippet:    snippet,
			})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		return hits[i].Path < hits[j].Path
	})
	return hits, nil
}

// ResolveWikiLink resolves a [[WikiLink]] target by exact path, filename stem, or YAML frontmatter alias/aliases.
func (s *WorkspaceService) ResolveWikiLink(ctx context.Context, target string) (string, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return "", err
	}
	cleanTarget := strings.TrimSpace(target)
	if idx := strings.IndexByte(cleanTarget, '|'); idx >= 0 {
		cleanTarget = strings.TrimSpace(cleanTarget[:idx])
	}
	if idx := strings.IndexByte(cleanTarget, '#'); idx >= 0 {
		cleanTarget = strings.TrimSpace(cleanTarget[:idx])
	}
	if cleanTarget == "" {
		return "", errors.New("empty wiki link target")
	}

	normTarget, err := normalizeMarkdownRelPath(cleanTarget)
	if err != nil {
		return "", err
	}
	entries, err := active.FS.ListFiles(ctx)
	if err != nil {
		return "", err
	}

	// 1. Exact path match (case-insensitive)
	for _, e := range entries {
		clean := path.Clean(strings.ReplaceAll(e.RelPath, "\\", "/"))
		if strings.EqualFold(clean, normTarget) {
			return clean, nil
		}
	}

	// 2. Filename stem match (case-insensitive)
	wantStem := strings.TrimSuffix(path.Base(normTarget), ".md")
	for _, e := range entries {
		clean := path.Clean(strings.ReplaceAll(e.RelPath, "\\", "/"))
		if strings.HasPrefix(clean, ".braindump") || !strings.HasSuffix(strings.ToLower(clean), ".md") {
			continue
		}
		stem := strings.TrimSuffix(path.Base(clean), ".md")
		if strings.EqualFold(stem, wantStem) {
			return clean, nil
		}
	}

	// 3. Frontmatter alias / aliases match
	for _, e := range entries {
		clean := path.Clean(strings.ReplaceAll(e.RelPath, "\\", "/"))
		if strings.HasPrefix(clean, ".braindump") || !strings.HasSuffix(strings.ToLower(clean), ".md") {
			continue
		}
		raw, readErr := active.FS.ReadFile(ctx, clean)
		if readErr != nil {
			s.logger.Warn("failed reading note during search", "relPath", clean, "error", readErr)
			continue
		}
		for _, alias := range extractFrontmatterAliases(string(raw)) {
			if strings.EqualFold(alias, cleanTarget) {
				return clean, nil
			}
		}
	}

	return normTarget, nil
}

func extractFrontmatterAliases(raw string) []string {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(norm, "---\n") {
		return nil
	}
	end := strings.Index(norm[4:], "\n---")
	if end < 0 {
		return nil
	}
	fm := norm[4 : 4+end]
	var aliases []string
	inList := false
	for _, line := range strings.Split(fm, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if inList && strings.HasPrefix(trimmed, "-") {
			item := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "-")), `"'`)
			if item != "" {
				aliases = append(aliases, item)
			}
			continue
		}
		inList = false
		colon := strings.IndexByte(trimmed, ':')
		if colon <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(trimmed[:colon]))
		val := strings.TrimSpace(trimmed[colon+1:])
		if key != "alias" && key != "aliases" {
			continue
		}
		if val == "" {
			inList = true
			continue
		}
		if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
			for _, part := range strings.Split(val[1:len(val)-1], ",") {
				item := strings.Trim(strings.TrimSpace(part), `"'`)
				if item != "" {
					aliases = append(aliases, item)
				}
			}
			continue
		}
		item := strings.Trim(val, `"'`)
		if item != "" {
			aliases = append(aliases, item)
		}
	}
	return aliases
}

func normalizeMarkdownRelPath(rel string) (string, error) {
	trimmed := strings.TrimSpace(strings.ReplaceAll(rel, "\\", "/"))
	if trimmed == "" || trimmed == "." {
		return "", errors.New("note path cannot be empty")
	}
	clean := path.Clean(strings.TrimPrefix(trimmed, "/"))
	if clean == "." || clean == "" || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", ports.ErrPathOutsideMind
	}
	if clean == ".braindump" || strings.HasPrefix(clean, ".braindump/") {
		return "", errors.New("access to .braindump/ internal directory is forbidden")
	}
	if !strings.HasSuffix(strings.ToLower(clean), ".md") {
		if strings.Contains(path.Base(clean), ".") {
			return "", errors.New("only .md note paths are permitted")
		}
		clean += ".md"
	}
	return clean, nil
}

// MigrationPreviewReport is the JSON-friendly summary of an Obsidian vault dry-run scan.
type MigrationPreviewReport struct {
	SourceRoot         string                `json:"sourceRoot"`
	TargetMindName     string                `json:"targetMindName"`
	DailyNotesScanned  int                   `json:"dailyNotesScanned"`
	NotesScanned       int                   `json:"notesScanned"`
	PlannedEventsCount int                   `json:"plannedEventsCount"`
	PlannedNotesCount  int                   `json:"plannedNotesCount"`
	PlannedAssetsCount int                   `json:"plannedAssetsCount"`
	UnreferencedAssets []string              `json:"unreferencedAssets"`
	ScratchItems       []migrate.ScratchItem `json:"scratchItems"`
	Warnings           []string              `json:"warnings"`
}

// MigrationExecutionResult is the JSON-friendly outcome of executing an Obsidian migration.
type MigrationExecutionResult struct {
	MindID        string                     `json:"mindId"`
	MindName      string                     `json:"mindName"`
	MindRoot      string                     `json:"mindRoot"`
	EventsWritten int                        `json:"eventsWritten"`
	NotesWritten  int                        `json:"notesWritten"`
	AssetsCopied  int                        `json:"assetsCopied"`
	Verification  migrate.VerificationReport `json:"verification"`
}

// PreviewObsidianMigration scans a source Obsidian vault read-only without mutating anything.
func (s *WorkspaceService) PreviewObsidianMigration(ctx context.Context, sourceDir, mindName string) (MigrationPreviewReport, error) {
	started := s.clock.Now()
	report, err := s.migrateSvc.Scan(ctx, sourceDir, mindName)
	if err != nil {
		s.logger.Error("obsidian migration preview failed", "sourceDir", sourceDir, "mindName", mindName, "err", err)
		return MigrationPreviewReport{}, err
	}
	s.logger.Info("obsidian migration preview completed",
		"mindName", mindName,
		"dailyNotes", report.DailyNotesScanned,
		"notes", report.NotesScanned,
		"plannedEvents", len(report.PlannedEvents),
		"plannedAssets", len(report.PlannedAssets),
		"warnings", len(report.Warnings),
		"durationMs", s.clock.Now().Sub(started).Milliseconds(),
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

// ExecuteObsidianMigration creates a new Mind, migrates the Obsidian vault into it, and verifies integrity.
func (s *WorkspaceService) ExecuteObsidianMigration(ctx context.Context, sourceDir, mindName string, scratchDecisions map[string]string) (MigrationExecutionResult, error) {
	started := s.clock.Now()
	decisions := make(map[string]migrate.ScratchAction, len(scratchDecisions))
	for id, rawAction := range scratchDecisions {
		parsed, err := migrate.ParseScratchAction(rawAction)
		if err != nil {
			s.logger.Error("invalid obsidian migration scratch action", "id", id, "action", rawAction, "err", err)
			return MigrationExecutionResult{}, err
		}
		decisions[id] = parsed
	}

	var prevActiveID string
	if prev := s.mindSvc.ActiveMind(); prev != nil {
		prevActiveID = prev.Manifest.MindID
	}

	created, err := s.createMindRecord(ctx, mindName)
	if err != nil {
		s.logger.Error("obsidian migration failed creating mind", "mindName", mindName, "err", err)
		return MigrationExecutionResult{}, err
	}

	rollbackMind := func() {
		if created.RootDir != "" {
			if rmErr := os.RemoveAll(created.RootDir); rmErr != nil {
				s.logger.Warn("failed removing rolled-back migration mind dir", "rootDir", created.RootDir, "err", rmErr)
			}
		}
		if prevActiveID != "" {
			if _, swErr := s.mindSvc.SwitchMindByID(ctx, prevActiveID); swErr != nil {
				s.logger.Warn("failed restoring previous active mind after migration rollback", "prevActiveID", prevActiveID, "err", swErr)
			}
		}
	}

	res, err := s.migrateSvc.Execute(ctx, sourceDir, created.FS, created.Manifest.Name, migrate.ExecuteOptions{
		ScratchDecisions: decisions,
		Location:         s.clock.Now().Location(),
		OnProgress: func(ev migrate.ProgressEvent) {
			if s.bus != nil {
				s.bus.Emit("migration:progress", ev)
			}
		},
	})
	if err != nil {
		s.logger.Error("obsidian migration execution failed; rolling back", "mindName", created.Manifest.Name, "err", err)
		rollbackMind()
		return MigrationExecutionResult{}, err
	}
	if _, swErr := s.mindSvc.SwitchMindByID(ctx, created.Manifest.MindID); swErr != nil {
		s.logger.Warn("failed activating newly migrated mind", "mindId", created.Manifest.MindID, "err", swErr)
	}
	if !res.Verification.Passed {
		s.logger.Warn("obsidian migration completed with verification failures",
			"mindName", created.Manifest.Name,
			"brokenLinks", len(res.Verification.BrokenLinks),
			"checksumMismatches", len(res.Verification.ChecksumMismatches),
			"failureReasons", res.Verification.FailureReasons,
		)
	} else {
		s.logger.Info("obsidian migration completed",
			"mindName", created.Manifest.Name,
			"eventsWritten", res.EventsWritten,
			"notesWritten", res.NotesWritten,
			"assetsCopied", res.AssetsCopied,
			"durationMs", s.clock.Now().Sub(started).Milliseconds(),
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
