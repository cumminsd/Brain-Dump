package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	stdsync "sync"
	"time"

	"github.com/darin/braindump/internal/adapters/system"
	"github.com/darin/braindump/internal/ai"
	"github.com/darin/braindump/internal/assets"
	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/durability/history"
	"github.com/darin/braindump/internal/durability/trash"
	"github.com/darin/braindump/internal/durability/wal"
	"github.com/darin/braindump/internal/events"
	"github.com/darin/braindump/internal/health"
	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/mdmeta"
	"github.com/darin/braindump/internal/migrate"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/recorder"
	"github.com/darin/braindump/internal/refactor"
	"github.com/darin/braindump/internal/semantic"
	"github.com/darin/braindump/internal/todos"
	"github.com/darin/braindump/internal/transcriber"
	"github.com/darin/braindump/internal/weblinks"
)

const (
	// TopicNoteSaved is emitted when a note or event file is saved atomically.
	TopicNoteSaved = "workspace.note.saved"
	// TopicFilesChanged is emitted when the Mind's file/folder tree changes.
	TopicFilesChanged = "workspace.files.changed"
)

// NoteSavedEvent carries the updated Markdown content for live cross-window buffer sync.
type NoteSavedEvent struct {
	MindID  string `json:"mindId"`
	RelPath string `json:"relPath"`
	Content string `json:"content"`
}

// ExplorerFile represents a file or directory entry returned to the frontend explorer.
type ExplorerFile struct {
	Path              string   `json:"path"`
	Name              string   `json:"name"`
	IsDir             bool     `json:"isDir"`
	IsProtectedEvents bool     `json:"isProtectedEvents,omitempty"`
	Title             string   `json:"title,omitempty"`
	Category          string   `json:"category,omitempty"`
	EventDate         string   `json:"eventDate,omitempty"`
	EventTime         string   `json:"eventTime,omitempty"`
	Aliases           []string `json:"aliases,omitempty"`
}

// WorkspaceState summarizes the active Mind, available Minds, and top-level explorer items.
type WorkspaceState struct {
	ActiveMind      *mind.MindSummary  `json:"activeMind"`
	Minds           []mind.MindSummary `json:"minds"`
	Files           []ExplorerFile     `json:"files"`
	MindsDir        string             `json:"mindsDir"`
	MindsDirMissing bool               `json:"mindsDirMissing,omitempty"`
}

// NoteDocument is the serialized Markdown document payload for editor tabs.
type NoteDocument struct {
	RelPath   string `json:"relPath"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	IsEvent   bool   `json:"isEvent"`
	IsVirtual bool   `json:"isVirtual,omitempty"`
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
	S3RegionEndpoint   string
	S3RegionClient     *http.Client
}

// WorkspaceService exposes Mind, Note, Event, Daily Note, Todo, and Search operations to Wails.
type WorkspaceService struct {
	mindSvc             *mind.Service
	eventSvc            *events.Service
	refactorSvc         *refactor.Service
	migrateSvc          ObsidianMigrator
	secrets             ports.SecretStore
	remoteFactory       RemoteStoreFactory
	clock               ports.Clock
	bus                 ports.WindowEventBus
	defaultMindsDir     string
	logger              *slog.Logger
	appSettings         *config.AppSettingsStore
	mediaMu             stdsync.Mutex
	activeRecorder      *recorder.Service
	activeRecorderMind  string
	captureDriver       recorder.AudioCaptureDriver
	commandRunner       transcriber.CommandRunner
	httpClient          ai.HTTPDoer
	webFetcher          weblinks.PageFetcher
	transcriberServices map[string]*transcriber.Service
	plugins             *pluginDelegate
	search              *searchDelegate
	assets              *assetDelegate
	migration           *migrationDelegate
	transcriberFactory  TranscriberFactory
	aiProviderFactory   AIProviderFactory
	fileOpenerFactory   func(mindRootDir string) (assets.ExternalFileOpener, error)
	s3RegionEndpoint    string
	s3RegionClient      *http.Client
	syncLocksMu         stdsync.Mutex
	syncLocks           map[string]*stdsync.Mutex
	historyMu           stdsync.Mutex
	historyServices     map[string]*history.Service
	trashMu             stdsync.Mutex
	startupMu           stdsync.Mutex
	startupReport       StartupValidationReport
	trashServices       map[string]*trash.Service
	bgSyncWg            stdsync.WaitGroup
	activityMu          stdsync.Mutex
	activitySeq         uint64
	activeActivities    []activityEntry
	walMu               stdsync.Mutex
	walJournals         map[string]*wal.Journal
}

type activityEntry struct {
	id      uint64
	message string
}

// TrashItemDTO represents a soft-deleted file recoverable from .braindump/trash/.
type TrashItemDTO struct {
	ID           string `json:"id"`
	OriginalPath string `json:"originalPath"`
	Kind         string `json:"kind"`
	SizeBytes    int64  `json:"sizeBytes"`
	DeletedAt    string `json:"deletedAt"`
	PurgeAfter   string `json:"purgeAfter"`
}

// BacklinkDTO represents an incoming WikiLink/Markdown reference to a note or event.
type BacklinkDTO struct {
	SourcePath  string `json:"sourcePath"`
	SourceTitle string `json:"sourceTitle"`
	LineNumber  int    `json:"lineNumber"`
	Snippet     string `json:"snippet"`
}

// HistorySnapshotDTO represents a 30-day local version history snapshot for a file.
type HistorySnapshotDTO struct {
	SnapshotID string `json:"snapshotId"`
	CreatedAt  string `json:"createdAt"`
	SHA256     string `json:"sha256"`
	Summary    string `json:"summary,omitempty"`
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
	searchDel := newSearchDelegate(clock, bus, logger)
	s3RegionClient := media.S3RegionClient
	if s3RegionClient == nil {
		s3RegionClient = newSafeS3RegionClient()
	}
	svc := &WorkspaceService{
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
		plugins:             newPluginDelegate(clock, bus, logger, searchDel),
		search:              searchDel,
		migration:           newMigrationDelegate(migrateSvc, mindSvc, clock, bus, logger),
		transcriberFactory:  media.TranscriberFactory,
		aiProviderFactory:   media.AIProviderFactory,
		s3RegionEndpoint:    strings.TrimRight(strings.TrimSpace(media.S3RegionEndpoint), "/"),
		s3RegionClient:      s3RegionClient,
		syncLocks:           make(map[string]*stdsync.Mutex),
		historyServices:     make(map[string]*history.Service),
		trashServices:       make(map[string]*trash.Service),
	}
	svc.assets = newAssetDelegate(clock, bus, logger, searchDel, svc)
	return svc, nil
}

const slowActivityThreshold = 250 * time.Millisecond

// BeginDelayedActivity schedules an "app:activity" status popup if an operation takes longer than delay.
//
//wails:ignore
func (s *WorkspaceService) BeginDelayedActivity(message string, delay time.Duration) func() {
	if s == nil || s.bus == nil || strings.TrimSpace(message) == "" {
		return func() {}
	}
	var mu stdsync.Mutex
	stopped := false
	shown := false
	started := time.Now()
	s.activityMu.Lock()
	s.activitySeq++
	id := s.activitySeq
	s.activityMu.Unlock()

	timer := time.AfterFunc(delay, func() {
		mu.Lock()
		if stopped {
			mu.Unlock()
			return
		}
		shown = true
		mu.Unlock()
		if s.logger != nil {
			s.logger.Info("background wait started", "message", message)
		}
		s.activityMu.Lock()
		s.activeActivities = append(s.activeActivities, activityEntry{id: id, message: message})
		s.activityMu.Unlock()
		s.bus.Emit("app:activity", map[string]any{
			"active":  true,
			"message": message,
		})
	})
	return func() {
		mu.Lock()
		stopped = true
		wasShown := shown
		mu.Unlock()
		timer.Stop()
		if wasShown {
			if s.logger != nil {
				s.logger.Info("background wait completed", "message", message, "durationMs", time.Since(started).Milliseconds())
			}
			s.activityMu.Lock()
			for i := len(s.activeActivities) - 1; i >= 0; i-- {
				if s.activeActivities[i].id == id {
					s.activeActivities = append(s.activeActivities[:i], s.activeActivities[i+1:]...)
					break
				}
			}
			var remainingMsg string
			if n := len(s.activeActivities); n > 0 {
				remainingMsg = s.activeActivities[n-1].message
			}
			s.activityMu.Unlock()
			if remainingMsg != "" {
				s.bus.Emit("app:activity", map[string]any{
					"active":  true,
					"message": remainingMsg,
				})
			} else {
				s.bus.Emit("app:activity", map[string]any{
					"active":  false,
					"message": "",
				})
			}
		}
	}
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
	mindsDir, configured, dirErr := s.mindSvc.GetMindsDir(ctx)
	if dirErr != nil {
		return WorkspaceState{}, dirErr
	}
	mindsDirMissing := false
	if configured {
		if _, statErr := os.Stat(mindsDir); errors.Is(statErr, os.ErrNotExist) {
			mindsDirMissing = true
		}
	}

	minds, err := s.mindSvc.ListMinds(ctx)
	if err != nil {
		return WorkspaceState{}, err
	}
	active := s.mindSvc.ActiveMind()
	if active == nil && len(minds) > 0 {
		targetIdx := 0
		for i, m := range minds {
			if m.Active {
				targetIdx = i
				break
			}
		}
		target := minds[targetIdx]
		opened, openErr := s.mindSvc.SwitchMind(ctx, target.RootDir)
		if openErr != nil {
			s.logger.Error("auto-open active mind failed", "mindId", target.MindID, "error", openErr)
			return WorkspaceState{}, openErr
		}
		active = opened
		for i := range minds {
			minds[i].Active = minds[i].MindID == opened.Manifest.MindID
		}
	}

	var activeSummary *mind.MindSummary
	var files []ExplorerFile
	if active != nil {
		s.syncAssetPruner(active)
		s.search.warmupIndexer(active)
		s.search.triggerBackgroundEmbeddingSync(active)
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
		ActiveMind:      activeSummary,
		Minds:           minds,
		Files:           files,
		MindsDir:        mindsDir,
		MindsDirMissing: mindsDirMissing,
	}, nil
}

// CreateMind creates a new Mind with the given name, activates it, and returns the updated WorkspaceState.
func (s *WorkspaceService) CreateMind(ctx context.Context, name string) (WorkspaceState, error) {
	var prevMindID string
	if active := s.mindSvc.ActiveMind(); active != nil {
		prevMindID = active.Manifest.MindID
	}
	created, err := s.createMindRecord(ctx, name)
	if err != nil {
		return WorkspaceState{}, err
	}
	if _, err := s.mindSvc.SwitchMindByID(ctx, created.Manifest.MindID); err != nil {
		return WorkspaceState{}, err
	}
	if prevMindID != "" && prevMindID != created.Manifest.MindID {
		s.search.closeIndexer(prevMindID)
	}
	return s.GetWorkspaceState(ctx)
}

func (s *WorkspaceService) createMindRecord(ctx context.Context, name string) (*mind.Mind, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil, errors.New("mind name cannot be empty")
	}
	mindsDir, _, dirErr := s.mindSvc.GetMindsDir(ctx)
	if dirErr != nil {
		return nil, dirErr
	}
	if strings.TrimSpace(mindsDir) == "" {
		return nil, errors.New("defaultMindsDir is not configured")
	}
	dirName := strings.ReplaceAll(trimmed, "/", "-")
	dirName = strings.ReplaceAll(dirName, "\\", "-")
	if dirName == "." || dirName == ".." || strings.Contains(dirName, "..") {
		return nil, errors.New("invalid mind name")
	}
	rootDir := filepath.Join(mindsDir, dirName)
	rel, relErr := filepath.Rel(filepath.Clean(mindsDir), filepath.Clean(rootDir))
	if relErr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, errors.New("mind directory escapes defaultMindsDir")
	}
	created, err := s.mindSvc.CreateMind(ctx, mind.CreateMindRequest{
		RootDir: rootDir,
		Name:    trimmed,
	})
	if err != nil {
		return nil, err
	}
	if _, setErr := s.mindSvc.SetMindsDir(ctx, mindsDir); setErr != nil {
		s.logger.Warn("failed persisting mindsDir on mind creation", "mindsDir", mindsDir, "error", setErr)
	}
	return created, nil
}

// SwitchMind activates an existing Mind by ID and returns the updated WorkspaceState.
func (s *WorkspaceService) SwitchMind(ctx context.Context, mindID string) (WorkspaceState, error) {
	trimmedID := strings.TrimSpace(mindID)
	var prevMindID string
	if active := s.mindSvc.ActiveMind(); active != nil && active.Manifest.MindID != trimmedID {
		prevMindID = active.Manifest.MindID
		s.syncMindAsync(ctx, active)
	}
	if _, err := s.mindSvc.SwitchMindByID(ctx, trimmedID); err != nil {
		return WorkspaceState{}, err
	}
	if prevMindID != "" {
		s.search.closeIndexer(prevMindID)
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
	s.deleteMindSecrets(ctx, trimmedID, targetRoot)
	if err := s.mindSvc.DeleteMindByID(ctx, trimmedID); err != nil {
		return WorkspaceState{}, err
	}
	s.assets.stopPruner()
	s.search.closeIndexer(trimmedID)
	// Wait for any in-flight syncMindAsync on trimmedID to finish before deleting its root directory.
	unlock := s.lockMindSync(trimmedID)
	unlock()
	s.deleteMindSyncLock(trimmedID)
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
	var indexedByPath map[string]index.FileRecord
	if idx := s.search.getCachedIndexer(active.Manifest.MindID); idx != nil {
		if recs, listErr := idx.ListIndexedFiles(ctx); listErr == nil {
			indexedByPath = make(map[string]index.FileRecord, len(recs))
			for _, r := range recs {
				indexedByPath[r.Path] = r
			}
		}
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
		var category string
		if strings.HasSuffix(strings.ToLower(clean), ".md") {
			if rec, ok := indexedByPath[clean]; ok && (entry.ModTime.UnixNano() == 0 || (rec.MtimeUnixNs == entry.ModTime.UnixNano() && rec.SizeBytes == entry.SizeBytes)) {
				if strings.HasPrefix(clean, "events/") {
					title = rec.Title
					category = rec.Category
				} else {
					aliases = rec.Aliases
				}
			} else if indexedByPath != nil {
				// Only read individual missing/stale files from disk once the index cache is warm;
				// during cold startup warmup, avoid synchronously reading 10,000+ files on disk.
				if raw, readErr := active.FS.ReadFile(ctx, clean); readErr == nil {
					if strings.HasPrefix(clean, "events/") {
						rawStr := string(raw)
						title = events.ExtractEventTitle(clean, rawStr)
						category = mdmeta.ParseFrontmatter(rawStr).Frontmatter.Category
					} else {
						aliases = mdmeta.ParseFrontmatter(string(raw)).Frontmatter.Aliases
					}
				} else {
					s.logger.Warn("failed reading note for metadata extraction", "relPath", clean, "error", readErr)
				}
			}
		}
		var eventDate string
		var eventTime string
		if strings.HasPrefix(clean, "events/") && strings.HasSuffix(strings.ToLower(clean), ".md") {
			if ts, ok := mdmeta.ParseEventTimestampFromPath(clean); ok {
				eventDate = ts.Format("2006-01-02")
				eventTime = ts.Format("15:04")
			}
			if category != "" {
				category = mdmeta.NormalizeEventCategory(category)
			}
		}
		out = append(out, ExplorerFile{
			Path:      clean,
			Name:      path.Base(clean),
			IsDir:     false,
			Title:     title,
			Category:  category,
			EventDate: eventDate,
			EventTime: eventTime,
			Aliases:   aliases,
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
	var idx *index.Indexer
	var linkedRefs []events.LinkedEventRef
	if !isEvent {
		ensured, idxErr := s.search.ensureIndexer(ctx, active)
		if idxErr != nil {
			s.logger.Warn("read note indexer unavailable; skipping footer verification", "path", clean, "error", idxErr)
		} else {
			idx = ensured
			evRecs, listErr := idx.ListEventsForNote(ctx, clean)
			if listErr != nil {
				s.logger.Warn("read note event lookup failed", "path", clean, "error", listErr)
			} else {
				sfs, hasStat := active.FS.(interface {
					Stat(context.Context, string) (ports.FileEntry, error)
				})
				linkedRefs = make([]events.LinkedEventRef, 0, len(evRecs))
				for _, rec := range evRecs {
					if hasStat {
						if _, statErr := sfs.Stat(ctx, rec.Path); errors.Is(statErr, ports.ErrFileNotFound) {
							_, _ = idx.RemoveFile(ctx, rec.Path)
							continue
						}
					}
					occurredAt, _ := mdmeta.ParseTimestampInLocation(rec.OccurredAtISO, time.Local)
					linkedRefs = append(linkedRefs, events.LinkedEventRef{
						RelPath:    rec.Path,
						OccurredAt: occurredAt,
						Title:      rec.Title,
					})
				}
				if verified, vErr := s.eventSvc.VerifyOnOpen(ctx, active.FS, clean, linkedRefs); vErr == nil {
					if verified.Repaired {
						if _, reindexErr := idx.IndexFile(ctx, clean); reindexErr != nil {
							s.logger.Warn("read note reindex after footer repair failed", "path", clean, "error", reindexErr)
						}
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
		if errors.Is(err, ports.ErrFileNotFound) && !isEvent && idx != nil {
			hasLinks := len(linkedRefs) > 0
			if !hasLinks {
				if backlinks, blErr := idx.GetIncomingLinks(ctx, clean); blErr == nil && len(backlinks) > 0 {
					hasLinks = true
				}
			}
			if hasLinks {
				title := strings.TrimSuffix(path.Base(clean), ".md")
				content := s.eventSvc.ReconcileNoteFooter("# "+title+"\n", linkedRefs)
				return NoteDocument{
					RelPath:   clean,
					Title:     title,
					Content:   content,
					IsEvent:   false,
					IsVirtual: true,
				}, nil
			}
		}
		return NoteDocument{}, err
	}
	return NoteDocument{
		RelPath: clean,
		Title:   strings.TrimSuffix(path.Base(clean), ".md"),
		Content: string(raw),
		IsEvent: isEvent,
	}, nil
}

// SetEmbeddingProvider configures an optional pure-Go EmbeddingProvider for hybrid semantic search.
//
//wails:ignore
func (s *WorkspaceService) SetEmbeddingProvider(provider semantic.EmbeddingProvider) {
	var active *mind.Mind
	if s.mindSvc != nil {
		active = s.mindSvc.ActiveMind()
	}
	s.search.setEmbeddingProvider(provider, active)
}

// SetAppSettingsStore overrides the device-local AppSettingsStore (<AppDataDir>/settings.json).
//
//wails:ignore
func (s *WorkspaceService) SetAppSettingsStore(store *config.AppSettingsStore) {
	s.mediaMu.Lock()
	s.appSettings = store
	s.mediaMu.Unlock()
	if s.search != nil {
		s.search.setAppSettingsStore(store)
	}
}

func (s *WorkspaceService) ensureAppSettingsStore() *config.AppSettingsStore {
	s.mediaMu.Lock()
	store := s.appSettings
	if store == nil && s.search != nil && strings.TrimSpace(s.search.modelsDir) != "" {
		store = config.NewAppSettingsStore(filepath.Dir(s.search.modelsDir))
		s.appSettings = store
		s.search.setAppSettingsStore(store)
	}
	s.mediaMu.Unlock()
	return store
}

// GetAppSettings returns global settings stored in <MindsRoot>/.braindump/settings.json
// with nonexistent host-specific paths cleared back to defaults.
func (s *WorkspaceService) GetAppSettings(_ context.Context) (config.AppSettings, error) {
	store := s.ensureAppSettingsStore()
	if store == nil {
		return config.AppSettings{}, nil
	}
	loaded, err := store.Load()
	if err != nil {
		return config.AppSettings{}, err
	}
	if strings.TrimSpace(loaded.ThemeMode) == "" && loaded.Preferences != nil && strings.TrimSpace(loaded.Preferences.ThemeMode) != "" {
		loaded.ThemeMode = loaded.Preferences.ThemeMode
	}
	return config.SanitizeAppSettingsHostPaths(loaded), nil
}

// SaveThemeMode persists the global theme mode ("system", "dark", or "light") into <AppDataDir>/settings.json.
func (s *WorkspaceService) SaveThemeMode(_ context.Context, themeMode string) (config.AppSettings, error) {
	mode := strings.ToLower(strings.TrimSpace(themeMode))
	switch mode {
	case "system", "dark", "light":
	default:
		mode = "system"
	}
	store := s.ensureAppSettingsStore()
	if store == nil {
		return config.AppSettings{ThemeMode: mode}, nil
	}
	return store.Update(func(cfg *config.AppSettings) {
		cfg.ThemeMode = mode
		if cfg.Preferences != nil {
			p := *cfg.Preferences
			p.ThemeMode = mode
			cfg.Preferences = &p
		}
	})
}

const mindPreferencesFile = ".braindump/preferences.json"

// GetMindPreferences returns per-Mind UI preferences from .braindump/preferences.json.
// If the file does not exist yet, it seeds from legacy global AppSettings.Preferences if available.
func (s *WorkspaceService) GetMindPreferences(ctx context.Context) (config.UIPreferences, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return config.UIPreferences{}, err
	}
	raw, readErr := active.FS.ReadFile(ctx, mindPreferencesFile)
	if readErr != nil {
		if !errors.Is(readErr, ports.ErrFileNotFound) {
			return config.UIPreferences{}, readErr
		}
		if store := s.ensureAppSettingsStore(); store != nil {
			if appCfg, loadErr := store.Load(); loadErr == nil && appCfg.Preferences != nil {
				migrated := *appCfg.Preferences
				migrated.ExternalAppOverrides = config.SanitizeExternalAppOverrides(migrated.ExternalAppOverrides)
				return migrated, nil
			}
		}
		return config.UIPreferences{}, nil
	}
	var prefs config.UIPreferences
	if uErr := json.Unmarshal(raw, &prefs); uErr != nil {
		return config.UIPreferences{}, fmt.Errorf("decode %s: %w", mindPreferencesFile, uErr)
	}
	prefs.ExternalAppOverrides = config.SanitizeExternalAppOverrides(prefs.ExternalAppOverrides)
	return prefs, nil
}

// SaveMindPreferences persists per-Mind UI preferences into .braindump/preferences.json.
func (s *WorkspaceService) SaveMindPreferences(ctx context.Context, prefs config.UIPreferences) (config.UIPreferences, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return config.UIPreferences{}, err
	}
	raw, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return config.UIPreferences{}, err
	}
	raw = append(raw, '\n')
	if err := active.FS.WriteFileAtomic(ctx, mindPreferencesFile, raw, ports.WriteScopeSystem); err != nil {
		return config.UIPreferences{}, err
	}
	return prefs, nil
}

// SaveUIPreferences persists global UI preferences into <AppDataDir>/settings.json.
func (s *WorkspaceService) SaveUIPreferences(_ context.Context, prefs config.UIPreferences) (config.AppSettings, error) {
	store := s.ensureAppSettingsStore()
	if store == nil {
		return config.AppSettings{Preferences: &prefs}, nil
	}
	return store.Update(func(cfg *config.AppSettings) {
		p := prefs
		cfg.Preferences = &p
		if strings.TrimSpace(p.ThemeMode) != "" {
			cfg.ThemeMode = p.ThemeMode
		}
	})
}

// SaveLastPDFExportDir persists the last PDF export directory into <AppDataDir>/settings.json.
func (s *WorkspaceService) SaveLastPDFExportDir(_ context.Context, dir string) (config.AppSettings, error) {
	clean := strings.TrimSpace(dir)
	store := s.ensureAppSettingsStore()
	if store == nil {
		return config.AppSettings{LastPDFExportDir: clean}, nil
	}
	return store.Update(func(cfg *config.AppSettings) {
		cfg.LastPDFExportDir = clean
	})
}

// ConfigureSemanticModels configures the data-only models directory and optional HTTP client/catalog for model installation.
//
//wails:ignore
func (s *WorkspaceService) ConfigureSemanticModels(modelsDir string, client *http.Client, catalog []semantic.ModelSpec) {
	store := s.ensureAppSettingsStore()
	if store == nil && strings.TrimSpace(modelsDir) != "" {
		store = config.NewAppSettingsStore(filepath.Dir(modelsDir))
		s.SetAppSettingsStore(store)
	}
	if store != nil && strings.TrimSpace(modelsDir) != "" {
		if _, err := store.MigrateLegacyActiveModels(modelsDir); err != nil && s.logger != nil {
			s.logger.Warn("failed migrating legacy model active.txt files", "modelsDir", modelsDir, "error", err)
		}
	}
	s.search.configureSemanticModels(modelsDir, client, catalog)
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

// GetSemanticSearchStatus returns the current active semantic model and available catalog.
func (s *WorkspaceService) GetSemanticSearchStatus() SemanticSearchStatus {
	return s.search.getSemanticSearchStatus()
}

// InstallSemanticModel downloads a data-only model into modelsDir, loads it in pure Go, and activates it.
func (s *WorkspaceService) InstallSemanticModel(ctx context.Context, modelID string) (SemanticSearchStatus, error) {
	var active *mind.Mind
	if s.mindSvc != nil {
		active = s.mindSvc.ActiveMind()
	}
	return s.search.installSemanticModel(ctx, modelID, active)
}

// SelectSemanticModel activates an installed local model (or disables semantic search when modelID is empty).
func (s *WorkspaceService) SelectSemanticModel(_ context.Context, modelID string) (SemanticSearchStatus, error) {
	var active *mind.Mind
	if s.mindSvc != nil {
		active = s.mindSvc.ActiveMind()
	}
	return s.search.selectSemanticModel(modelID, active)
}

// RemoveSemanticModel deletes an installed local semantic model from disk and clears its cached embeddings.
func (s *WorkspaceService) RemoveSemanticModel(ctx context.Context, modelID string) (SemanticSearchStatus, error) {
	var active *mind.Mind
	if s.mindSvc != nil {
		active = s.mindSvc.ActiveMind()
	}
	return s.search.removeSemanticModel(ctx, modelID, active)
}

// RebuildSemanticIndex clears cached semantic embeddings for the active Mind and triggers a fresh background index pass.
func (s *WorkspaceService) RebuildSemanticIndex(ctx context.Context) (SemanticSearchStatus, error) {
	var active *mind.Mind
	if s.mindSvc != nil {
		active = s.mindSvc.ActiveMind()
	}
	return s.search.rebuildSemanticIndex(ctx, active)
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
	return s.assets.importAsset(ctx, active, filename, base64Data)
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
	return s.assets.importLocalFiles(ctx, active, paths)
}

const maxDirtyBufferBytes = 16 * 1024 * 1024

// SetDirtyBuffer records or clears an unsaved editor buffer for the active Mind so
// orphan asset pruning protects assets referenced by in-progress edits and WAL protects against crashes.
func (s *WorkspaceService) SetDirtyBuffer(ctx context.Context, relPath string, content string, dirty bool) error {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return err
	}
	clean, err := normalizeMarkdownRelPath(relPath)
	if err != nil {
		return err
	}
	if strings.HasPrefix(clean, "assets/") {
		return errors.New("assets/ cannot be edited as markdown buffers")
	}
	if dirty {
		if len(content) > maxDirtyBufferBytes {
			return fmt.Errorf("dirty buffer exceeds maximum allowed size (%d bytes)", maxDirtyBufferBytes)
		}
		if strings.HasPrefix(clean, "events/") {
			if _, statErr := active.FS.ReadFile(ctx, clean); statErr != nil {
				return errors.New("events must be created via QuickCapture or CreateEvent")
			}
		}
	}
	s.assets.setDirtyBuffer(active.Manifest.MindID, clean, content, dirty)
	if dirty {
		if journal, walErr := s.ensureWALJournal(active); walErr == nil {
			if _, recErr := journal.RecordBuffer(ctx, clean, []byte(content)); recErr != nil {
				s.logger.Warn("WAL record dirty buffer failed", "mindId", active.Manifest.MindID, "path", clean, "error", recErr)
			}
		} else {
			s.logger.Warn("WAL init failed for dirty buffer", "mindId", active.Manifest.MindID, "error", walErr)
		}
	}
	return nil
}

func (s *WorkspaceService) setDirtyBufferForMind(mindID, cleanRelPath, content string, dirty bool) {
	s.assets.setDirtyBuffer(mindID, cleanRelPath, content, dirty)
}

// DirtyBuffers implements assets.ActiveBufferProvider for orphan asset pruning.
func (s *WorkspaceService) DirtyBuffers(ctx context.Context) ([]assets.DirtyBuffer, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return nil, err
	}
	return s.assets.dirtyBuffersForMind(active.Manifest.MindID), nil
}

func (s *WorkspaceService) syncAssetPruner(active *mind.Mind) {
	s.assets.syncPruner(active, s)
}

func (s *WorkspaceService) stopAssetPruner() {
	s.assets.stopPruner()
}

// PruneAssetsNow runs a single orphan asset prune pass on the active Mind.
func (s *WorkspaceService) PruneAssetsNow(ctx context.Context) (assets.PruneResult, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return assets.PruneResult{}, err
	}
	return s.assets.pruneNow(ctx, active, s)
}

// ReadAssetBase64 reads an asset under assets/ and returns its base64-encoded contents.
func (s *WorkspaceService) ReadAssetBase64(ctx context.Context, relPath string) (string, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return "", err
	}
	return s.assets.readAssetBase64(ctx, active, relPath)
}

// ReadHTMLAssetBytes reads a Mind-relative .html/.htm file for sandboxed iframe preview serving.
//
//wails:ignore
func (s *WorkspaceService) ReadHTMLAssetBytes(ctx context.Context, relPath string) ([]byte, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return nil, err
	}
	clean, err := ports.NormalizeMindPath(relPath, ports.WriteScopeUser, false)
	if err != nil {
		return nil, err
	}
	ext := strings.ToLower(path.Ext(clean))
	if ext != ".html" && ext != ".htm" {
		return nil, fmt.Errorf("unsupported html asset extension %q", ext)
	}
	return active.FS.ReadFile(ctx, clean)
}

// ReadAudioAssetBytes reads a Mind-relative audio asset under assets/ for HTTP streaming/range playback.
//
//wails:ignore
func (s *WorkspaceService) ReadAudioAssetBytes(ctx context.Context, relPath string) ([]byte, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(strings.ReplaceAll(relPath, "\\", "/"))
	clean := path.Clean(strings.TrimPrefix(trimmed, "/"))
	if clean == "." || clean == "" || clean == ".." || strings.HasPrefix(clean, "../") {
		return nil, ports.ErrPathOutsideMind
	}
	if !strings.HasPrefix(clean, "assets/") {
		return nil, errors.New("only assets/ files may be read via ReadAudioAssetBytes")
	}
	switch strings.ToLower(path.Ext(clean)) {
	case ".flac", ".wav", ".mp3", ".ogg", ".opus", ".m4a", ".aac", ".webm":
	default:
		return nil, fmt.Errorf("unsupported audio asset extension %q", path.Ext(clean))
	}
	return active.FS.ReadFile(ctx, clean)
}

// SetExternalFileOpenerFactory overrides the OS file opener factory (intended for DI tests).
//
//wails:ignore
func (s *WorkspaceService) SetExternalFileOpenerFactory(f func(mindRootDir string) (assets.ExternalFileOpener, error)) {
	s.fileOpenerFactory = f
}

// ListInstalledExternalApps discovers installed desktop applications on the local machine.
func (s *WorkspaceService) ListInstalledExternalApps(_ context.Context) ([]system.InstalledApp, error) {
	return system.ListInstalledApps()
}

// OpenAssetInExternalApp opens an allowlisted Mind asset in the OS default application
// (or a machine-local custom application configured in Preferences).
func (s *WorkspaceService) OpenAssetInExternalApp(ctx context.Context, relPath string) error {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return err
	}
	factory := s.fileOpenerFactory
	if factory == nil {
		factory = func(root string) (assets.ExternalFileOpener, error) {
			return system.NewOSExternalFileOpener(root)
		}
	}
	opener, err := factory(active.RootDir)
	if err != nil {
		return err
	}
	svc, err := assets.NewExternalOpenService(active.FS, opener)
	if err != nil {
		return err
	}
	appOverride := s.externalAppOverrideForPath(relPath)
	if err := svc.OpenWithApp(ctx, relPath, appOverride); err != nil {
		s.logger.Error("open asset in external app failed", "mindId", active.Manifest.MindID, "path", relPath, "error", err)
		return err
	}
	return nil
}

func externalAppCategoryForExt(ext string) string {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".pdf":
		return "pdf"
	case ".docx", ".doc":
		return "word"
	case ".xlsx", ".xls", ".csv":
		return "excel"
	case ".pptx", ".ppt":
		return "powerpoint"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return "images"
	case ".opus", ".wav", ".mp3", ".m4a", ".flac":
		return "audio"
	case ".html", ".htm":
		return "html"
	default:
		return ""
	}
}

func (s *WorkspaceService) externalAppOverrideForPath(relPath string) string {
	store := s.ensureAppSettingsStore()
	if store == nil {
		return ""
	}
	cfg, err := store.Load()
	if err != nil || cfg.Preferences == nil || len(cfg.Preferences.ExternalAppOverrides) == 0 {
		return ""
	}
	overrides := cfg.Preferences.ExternalAppOverrides
	ext := strings.ToLower(path.Ext(strings.TrimRight(strings.TrimSpace(relPath), ". ")))
	if appPath := strings.TrimSpace(overrides[ext]); appPath != "" {
		return appPath
	}
	if cat := externalAppCategoryForExt(ext); cat != "" {
		if appPath := strings.TrimSpace(overrides[cat]); appPath != "" {
			return appPath
		}
	}
	return ""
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
		s.logger.Error("create note read failed", "mindId", active.Manifest.MindID, "path", clean, "error", readErr)
		return NoteDocument{}, readErr
	}
	title := strings.TrimSuffix(path.Base(clean), ".md")
	initial := fmt.Sprintf("# %s\n\n", title)
	if err := active.FS.WriteFileAtomic(ctx, clean, []byte(initial), ports.WriteScopeUser); err != nil {
		s.logger.Error("create note write failed", "mindId", active.Manifest.MindID, "path", clean, "error", err)
		return NoteDocument{}, err
	}
	s.search.indexFiles(ctx, active, clean)
	s.clearPendingDeletes(ctx, active, clean)
	s.bus.Emit(TopicFilesChanged, map[string]any{"mindId": active.Manifest.MindID})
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
	payload := []byte(content)
	var walJournal *wal.Journal
	if journal, walErr := s.ensureWALJournal(active); walErr == nil {
		walJournal = journal
		if _, recErr := walJournal.RecordBuffer(ctx, clean, payload); recErr != nil {
			s.logger.Warn("WAL pre-save record failed", "mindId", active.Manifest.MindID, "path", clean, "error", recErr)
		}
	} else {
		s.logger.Warn("WAL init failed before save", "mindId", active.Manifest.MindID, "error", walErr)
	}
	if err := active.FS.WriteFileAtomic(ctx, clean, payload, scope); err != nil {
		s.logger.Error("save note write failed", "mindId", active.Manifest.MindID, "path", clean, "error", err)
		return err
	}
	if walJournal != nil {
		sum := sha256.Sum256(payload)
		if _, ackErr := walJournal.AckSaved(ctx, clean, hex.EncodeToString(sum[:])); ackErr != nil {
			s.logger.Warn("WAL ack after save failed", "mindId", active.Manifest.MindID, "path", clean, "error", ackErr)
		}
	}
	if histSvc, histErr := s.ensureHistoryService(active); histErr == nil {
		if _, _, snapErr := histSvc.CaptureSnapshot(ctx, clean, []byte(content)); snapErr != nil {
			s.logger.Warn("capture file history snapshot failed", "mindId", active.Manifest.MindID, "path", clean, "error", snapErr)
		}
	} else {
		s.logger.Warn("init file history service failed", "mindId", active.Manifest.MindID, "error", histErr)
	}
	s.setDirtyBufferForMind(active.Manifest.MindID, clean, "", false)
	if isEvent {
		modifiedNotes, recErr := s.eventSvc.ReconcileEventEdits(ctx, active.FS, clean, string(oldEventBytes), content, func(raw string) string {
			stem := strings.TrimSuffix(raw, ".md")
			if target, rErr := s.ResolveWikiLink(ctx, stem); rErr == nil && target != "" {
				return target
			}
			return raw
		})
		if recErr != nil {
			s.logger.Error("reconcile event edits failed", "mindId", active.Manifest.MindID, "path", clean, "error", recErr)
			return recErr
		}
		toIndex := append([]string{clean}, modifiedNotes...)
		s.search.indexFiles(ctx, active, toIndex...)
	} else {
		s.search.indexFiles(ctx, active, clean)
	}
	s.clearPendingDeletes(ctx, active, clean)
	s.bus.Emit(TopicNoteSaved, NoteSavedEvent{
		MindID:  active.Manifest.MindID,
		RelPath: clean,
		Content: content,
	})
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
	stopActivity := s.BeginDelayedActivity("Renaming note and updating WikiLinks...", slowActivityThreshold)
	defer stopActivity()
	moved, err := s.refactorSvc.MoveOrRename(ctx, active.FS, cleanOld, cleanNew)
	if err != nil {
		s.logger.Error("rename note failed", "mindId", active.Manifest.MindID, "oldPath", cleanOld, "newPath", cleanNew, "error", err)
		return err
	}
	s.search.removeFiles(ctx, active, cleanOld)
	toIndex := append([]string{cleanNew}, moved.RewrittenFiles...)
	s.search.indexFiles(ctx, active, toIndex...)
	return nil
}

// MergeNotes merges sourcePath into targetPath, rewrites incoming WikiLinks, and updates the index.
func (s *WorkspaceService) MergeNotes(ctx context.Context, sourcePath string, targetPath string) error {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return err
	}
	cleanSrc, err := normalizeMarkdownRelPath(sourcePath)
	if err != nil {
		return err
	}
	cleanDst, err := normalizeMarkdownRelPath(targetPath)
	if err != nil {
		return err
	}
	stopActivity := s.BeginDelayedActivity("Merging notes and updating WikiLinks...", slowActivityThreshold)
	defer stopActivity()
	moved, err := s.refactorSvc.MergeNotes(ctx, active.FS, cleanSrc, cleanDst)
	if err != nil {
		s.logger.Error("merge notes failed", "mindId", active.Manifest.MindID, "sourcePath", cleanSrc, "targetPath", cleanDst, "error", err)
		return err
	}
	s.search.removeFiles(ctx, active, cleanSrc)
	toIndex := append([]string{cleanDst}, moved.RewrittenFiles...)
	s.search.indexFiles(ctx, active, toIndex...)
	if _, err := s.ReadNote(ctx, cleanDst); err != nil {
		s.logger.Warn("post-merge footer verification failed", "path", cleanDst, "error", err)
	}
	return nil
}

// RewriteLinkTarget rewrites all incoming links targeting oldTargetPath across the active Mind
// to point to newTargetPath without requiring oldTargetPath to exist on disk.
func (s *WorkspaceService) RewriteLinkTarget(ctx context.Context, oldTargetPath string, newTargetPath string) error {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return err
	}
	cleanSrc, err := normalizeMarkdownRelPath(oldTargetPath)
	if err != nil {
		return err
	}
	cleanDst, err := normalizeMarkdownRelPath(newTargetPath)
	if err != nil {
		return err
	}
	stopActivity := s.BeginDelayedActivity("Rewriting WikiLinks across Mind...", slowActivityThreshold)
	defer stopActivity()
	moved, err := s.refactorSvc.RewriteLinkTarget(ctx, active.FS, cleanSrc, cleanDst)
	if err != nil {
		s.logger.Error("rewrite link target failed", "mindId", active.Manifest.MindID, "oldTargetPath", cleanSrc, "newTargetPath", cleanDst, "error", err)
		return err
	}
	toIndex := append([]string{cleanDst}, moved.RewrittenFiles...)
	s.search.indexFiles(ctx, active, toIndex...)
	if _, err := s.ReadNote(ctx, cleanDst); err != nil {
		s.logger.Warn("post-rewrite footer verification failed", "path", cleanDst, "error", err)
	}
	return nil
}

// RunMindHealthChecks runs all registered Mind health checks against the active Mind's SQLite index.
func (s *WorkspaceService) RunMindHealthChecks(ctx context.Context) (health.Report, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return health.Report{}, err
	}
	idx, err := s.search.ensureIndexer(ctx, active)
	if err != nil {
		return health.Report{}, err
	}
	return health.NewDefaultRunner().Run(ctx, healthIndexAdapter{idx: idx})
}

// GetStartupWarnings returns the most recent background startup validity report.
func (s *WorkspaceService) GetStartupWarnings(_ context.Context) (StartupValidationReport, error) {
	s.startupMu.Lock()
	defer s.startupMu.Unlock()
	if s.startupReport.Issues == nil {
		return StartupValidationReport{Issues: []StartupIssue{}}, nil
	}
	copied := make([]StartupIssue, len(s.startupReport.Issues))
	copy(copied, s.startupReport.Issues)
	return StartupValidationReport{Issues: copied}, nil
}

// RunStartupChecksAsync executes startup validity checks in the background without blocking startup,
// caches any warnings, logs them, and emits TopicStartupWarnings if issues are detected.
func (s *WorkspaceService) RunStartupChecksAsync(ctx context.Context, appDataDir string) {
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		var activeRoot string
		var idxStore *index.Store
		if active := s.mindSvc.ActiveMind(); active != nil {
			activeRoot = active.RootDir
			if idx, err := s.search.ensureIndexer(ctx, active); err == nil && idx != nil {
				idxStore = idx.Store()
			}
		}
		report := RunStartupValidityChecks(ctx, StartupCheckInput{
			AppDataDir:        appDataDir,
			DefaultMindsDir:   s.defaultMindsDir,
			ActiveMindRootDir: activeRoot,
			IndexStore:        idxStore,
			SecretStore:       s.secrets,
		})

		s.startupMu.Lock()
		s.startupReport = report
		s.startupMu.Unlock()

		if len(report.Issues) > 0 {
			for _, issue := range report.Issues {
				if s.logger != nil {
					s.logger.Warn("startup validity issue detected",
						"code", issue.Code,
						"title", issue.Title,
						"path", issue.Path,
						"message", issue.Message,
					)
				}
			}
			if s.bus != nil {
				s.bus.Emit(TopicStartupWarnings, report)
			}
		}
	}()
}

type healthIndexAdapter struct {
	idx *index.Indexer
}

func (a healthIndexAdapter) ListNotePaths(ctx context.Context) ([]string, error) {
	return a.idx.ListNotePaths(ctx)
}

func (a healthIndexAdapter) ListUnresolvedLinkRefs(ctx context.Context) ([]health.UnresolvedLinkRef, error) {
	refs, err := a.idx.ListUnresolvedLinkRefs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]health.UnresolvedLinkRef, 0, len(refs))
	for _, r := range refs {
		out = append(out, health.UnresolvedLinkRef{
			TargetPath:  r.TargetPath,
			Count:       r.Count,
			SamplePaths: r.SamplePaths,
		})
	}
	return out, nil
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
	stopActivity := s.BeginDelayedActivity("Moving file and updating WikiLinks...", slowActivityThreshold)
	defer stopActivity()
	moved, moveErr := s.refactorSvc.MoveOrRename(ctx, active.FS, cleanOld, cleanNew)
	if moveErr == nil {
		if strings.HasSuffix(cleanOld, "/") {
			if idx, idxErr := s.search.ensureIndexer(ctx, active); idxErr == nil {
				_, _ = idx.IndexAll(ctx)
			}
		} else {
			s.search.removeFiles(ctx, active, moved.OldPath)
			toIndex := append([]string{moved.NewPath}, moved.RewrittenFiles...)
			s.search.indexFiles(ctx, active, toIndex...)
		}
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
	if err := active.FS.CreateDir(ctx, clean, ports.WriteScopeUser); err != nil {
		return err
	}
	s.bus.Emit(TopicFilesChanged, map[string]any{"mindId": active.Manifest.MindID})
	return nil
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
	trashSvc, trashErr := s.ensureTrashService(active)
	prefix := clean + "/"
	var removedPaths []string
	var removedMdPaths []string
	var rewrittenPaths []string
	for _, entry := range entries {
		norm := path.Clean(strings.ReplaceAll(entry.RelPath, "\\", "/"))
		if !strings.HasPrefix(norm, prefix) {
			continue
		}
		if trashErr == nil {
			if _, delErr := trashSvc.SoftDelete(ctx, norm); delErr != nil && !errors.Is(delErr, ports.ErrFileNotFound) {
				return delErr
			}
		} else if err := active.FS.Remove(ctx, norm, ports.WriteScopeUser); err != nil && !errors.Is(err, ports.ErrFileNotFound) {
			return err
		}
		removedPaths = append(removedPaths, norm)
		if strings.HasSuffix(strings.ToLower(norm), ".md") {
			removedMdPaths = append(removedMdPaths, norm)
		}
	}
	if len(removedMdPaths) > 0 && s.refactorSvc != nil {
		rewritten, linkErr := s.refactorSvc.RemoveIncomingLinksBatch(ctx, active.FS, removedMdPaths)
		if linkErr != nil {
			return linkErr
		}
		rewrittenPaths = append(rewrittenPaths, rewritten...)
	}
	if err := active.FS.RemoveDir(ctx, clean, ports.WriteScopeUser); err != nil {
		return err
	}
	s.search.removeFiles(ctx, active, removedPaths...)
	s.search.indexFiles(ctx, active, rewrittenPaths...)
	s.recordPendingDeletes(ctx, active, removedPaths...)
	s.bus.Emit(TopicFilesChanged, map[string]any{"mindId": active.Manifest.MindID})
	return nil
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
	if strings.HasPrefix(clean, "events/") {
		return ports.ErrProtectedEventsDir
	}
	trashSvc, trashErr := s.ensureTrashService(active)
	if trashErr == nil {
		if _, err := trashSvc.SoftDelete(ctx, clean); err != nil {
			s.logger.Error("soft-delete note failed", "mindId", active.Manifest.MindID, "path", clean, "error", err)
			return err
		}
	} else if err := active.FS.Remove(ctx, clean, ports.WriteScopeUser); err != nil {
		s.logger.Error("delete note failed", "mindId", active.Manifest.MindID, "path", clean, "error", err)
		return err
	}
	var rewrittenPaths []string
	if s.refactorSvc != nil {
		rewritten, linkErr := s.refactorSvc.RemoveIncomingLinks(ctx, active.FS, clean)
		if linkErr != nil {
			s.logger.Error("remove incoming links failed", "mindId", active.Manifest.MindID, "path", clean, "error", linkErr)
			return linkErr
		}
		rewrittenPaths = rewritten
	}
	s.search.removeFiles(ctx, active, clean)
	s.search.indexFiles(ctx, active, rewrittenPaths...)
	s.recordPendingDeletes(ctx, active, clean)
	s.bus.Emit(TopicFilesChanged, map[string]any{"mindId": active.Manifest.MindID})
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
		rewritten, err := s.eventSvc.DeleteEvent(ctx, active.FS, clean)
		if err != nil {
			s.logger.Error("delete event failed", "mindId", active.Manifest.MindID, "path", clean, "error", err)
			return err
		}
		s.search.removeFiles(ctx, active, clean)
		s.search.indexFiles(ctx, active, rewritten...)
		s.recordPendingDeletes(ctx, active, clean)
		s.bus.Emit(TopicFilesChanged, map[string]any{"mindId": active.Manifest.MindID})
		return nil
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
	rec, err := s.eventSvc.QuickCaptureEvent(ctx, active.FS, text, resolved)
	if err != nil {
		s.logger.Error("quick capture failed", "mindId", active.Manifest.MindID, "error", err)
		return events.EventRecord{}, err
	}
	toIndex := append([]string{rec.RelPath}, rec.Links...)
	s.search.indexFiles(ctx, active, toIndex...)
	return rec, nil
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
		occurredAt = parsed.In(occurredAt.Location())
	}
	rec, err := s.eventSvc.CreateEvent(ctx, active.FS, events.CreateEventRequest{
		Title:      title,
		OccurredAt: occurredAt,
		Links:      linkedNotes,
		Body:       body,
	})
	if err != nil {
		return events.EventRecord{}, err
	}
	toIndex := append([]string{rec.RelPath}, rec.Links...)
	s.search.indexFiles(ctx, active, toIndex...)
	return rec, nil
}

// GetDailyNote compiles the chronological Daily Note for YYYY-MM-DD.
func (s *WorkspaceService) GetDailyNote(ctx context.Context, dateYYYYMMDD string) (events.DailyNote, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return events.DailyNote{}, err
	}
	if idx, idxErr := s.search.ensureIndexer(ctx, active); idxErr != nil {
		s.logger.Warn("daily note indexer unavailable; falling back to markdown scan", "error", idxErr)
	} else {
		s.eventSvc.SetIndexQuerier(idx)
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
	parsed, parseErr := mdmeta.ParseTimestampInLocation(newOccurredAtISO, time.Local)
	if parseErr != nil {
		return events.RescheduleResult{}, fmt.Errorf("invalid newOccurredAtISO: %w", parseErr)
	}
	cleanPath, err := normalizeMarkdownRelPath(oldEventPath)
	if err != nil {
		return events.RescheduleResult{}, err
	}
	if !strings.HasPrefix(cleanPath, "events/") {
		return events.RescheduleResult{}, events.ErrInvalidEventPath
	}
	stopIdxActivity := s.BeginDelayedActivity("Waiting for Mind indexing before rescheduling event...", slowActivityThreshold)
	if idx, idxErr := s.search.ensureIndexer(ctx, active); idxErr != nil {
		s.logger.Warn("reschedule indexer unavailable; falling back to markdown scan", "error", idxErr)
	} else {
		s.eventSvc.SetIndexQuerier(idx)
	}
	stopIdxActivity()

	stopRescheduleActivity := s.BeginDelayedActivity("Rescheduling event and updating linked notes...", slowActivityThreshold)
	res, err := s.eventSvc.RescheduleEvent(ctx, active.FS, cleanPath, parsed)
	stopRescheduleActivity()
	if err != nil {
		return events.RescheduleResult{}, err
	}
	if res.OldPath != "" && res.OldPath != res.NewPath {
		s.search.removeFiles(ctx, active, res.OldPath)
	}
	if res.OldAudioPath != "" && res.OldAudioPath != res.NewAudioPath {
		s.search.removeFiles(ctx, active, res.OldAudioPath)
	}
	toIndex := append([]string{res.NewPath, res.NewAudioPath}, res.RewrittenFiles...)
	s.search.indexFiles(ctx, active, toIndex...)
	return res, nil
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
	var todoQuerier todos.TodoIndexQuerier
	stopTodoActivity := s.BeginDelayedActivity("Waiting for Mind indexing to load todos...", slowActivityThreshold)
	if idx, idxErr := s.search.ensureIndexer(ctx, active); idxErr != nil {
		s.logger.Warn("todo indexer unavailable; falling back to markdown scan", "error", idxErr)
	} else {
		todoQuerier = idx
	}
	stopTodoActivity()
	todoSvc, err := todos.NewServiceWithIndex(active.FS, s.clock, s.bus, todoQuerier)
	if err != nil {
		return nil, err
	}
	return todoSvc.QueryTodos(ctx, filter)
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
	toggled, err := todoSvc.ToggleTodo(ctx, todos.ToggleRequest{
		SourcePath:      clean,
		LineNumber:      lineNumber,
		LineFingerprint: lineFingerprint,
		Completed:       checked,
	})
	if err != nil {
		return todos.Todo{}, err
	}
	s.publishTodoFileChange(ctx, active, clean)
	return toggled, nil
}

// UpdateTodoProperties atomically updates inline [key:: value] properties (priority, category, due, etc.) on disk.
func (s *WorkspaceService) UpdateTodoProperties(
	ctx context.Context,
	relPath string,
	lineNumber int,
	lineFingerprint string,
	setProps map[string]string,
	removeKeys []string,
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
	updated, err := todoSvc.UpdateTodoProperties(ctx, todos.UpdatePropertiesRequest{
		SourcePath:      clean,
		LineNumber:      lineNumber,
		LineFingerprint: lineFingerprint,
		Set:             setProps,
		Remove:          removeKeys,
	})
	if err != nil {
		return todos.Todo{}, err
	}
	s.publishTodoFileChange(ctx, active, clean)
	return updated, nil
}

// CreateStandaloneTodo appends a new todo item to todos.md at the Mind root so todos can be created outside notes/events.
func (s *WorkspaceService) CreateStandaloneTodo(
	ctx context.Context,
	text string,
	category string,
	priority string,
	dueDate string,
) (todos.Todo, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return todos.Todo{}, err
	}
	cleanText := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "\r", " "), "\n", " "))
	if cleanText == "" {
		return todos.Todo{}, todos.ErrInvalidTodoInput
	}

	var b strings.Builder
	b.WriteString("- [ ] ")
	b.WriteString(cleanText)
	if cat := strings.TrimSpace(category); cat != "" {
		b.WriteString(" [category:: ")
		b.WriteString(cat)
		b.WriteString("]")
	}
	if pri := strings.TrimSpace(priority); pri != "" {
		b.WriteString(" [priority:: ")
		b.WriteString(pri)
		b.WriteString("]")
	}
	if due := strings.TrimSpace(dueDate); due != "" {
		b.WriteString(" [due:: ")
		b.WriteString(due)
		b.WriteString("]")
	}
	newLine := b.String()

	const standalonePath = "todos.md"
	var nextContent string
	existing, readErr := active.FS.ReadFile(ctx, standalonePath)
	if readErr != nil {
		if !errors.Is(readErr, ports.ErrFileNotFound) {
			return todos.Todo{}, readErr
		}
		nextContent = "# Todos\n\n" + newLine + "\n"
	} else {
		cur := strings.ReplaceAll(string(existing), "\r\n", "\n")
		if cur != "" && !strings.HasSuffix(cur, "\n") {
			cur += "\n"
		}
		nextContent = cur + newLine + "\n"
	}

	if err := active.FS.WriteFileAtomic(ctx, standalonePath, []byte(nextContent), ports.WriteScopeUser); err != nil {
		return todos.Todo{}, err
	}
	s.publishTodoFileChange(ctx, active, standalonePath)

	parsed, err := todos.ParseDocument(standalonePath, []byte(nextContent))
	if err != nil {
		return todos.Todo{}, err
	}
	if len(parsed) == 0 {
		return todos.Todo{}, todos.ErrTodoNotFound
	}
	return parsed[len(parsed)-1], nil
}

func (s *WorkspaceService) publishTodoFileChange(ctx context.Context, active *mind.Mind, cleanRelPath string) {
	s.search.indexFiles(ctx, active, cleanRelPath)
	if raw, readErr := active.FS.ReadFile(ctx, cleanRelPath); readErr == nil {
		s.bus.Emit(TopicNoteSaved, NoteSavedEvent{
			MindID:  active.Manifest.MindID,
			RelPath: cleanRelPath,
			Content: string(raw),
		})
	}
}

// ListVirtualNotes returns unresolved Markdown note targets referenced by existing links.
func (s *WorkspaceService) ListVirtualNotes(ctx context.Context) ([]string, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return nil, err
	}
	idx, err := s.search.ensureIndexer(ctx, active)
	if err != nil {
		return nil, err
	}
	return idx.SearchUnresolvedLinkTargets(ctx, "", 5000)
}

// SearchNotes performs a case-insensitive search across Markdown filenames and contents.
func (s *WorkspaceService) SearchNotes(ctx context.Context, query string) ([]SearchHit, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return nil, err
	}
	return s.search.searchNotes(ctx, active, query)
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
	wantStem := strings.TrimSuffix(path.Base(normTarget), ".md")

	if idx := s.search.getCachedIndexer(active.Manifest.MindID); idx != nil {
		if recs, listErr := idx.ListIndexedFiles(ctx); listErr == nil {
			for _, rec := range recs {
				if strings.EqualFold(rec.Path, normTarget) {
					return rec.Path, nil
				}
			}
			for _, rec := range recs {
				if !strings.HasSuffix(strings.ToLower(rec.Path), ".md") {
					continue
				}
				stem := strings.TrimSuffix(path.Base(rec.Path), ".md")
				if strings.EqualFold(stem, wantStem) {
					return rec.Path, nil
				}
			}
			for _, rec := range recs {
				for _, alias := range rec.Aliases {
					if strings.EqualFold(alias, cleanTarget) {
						return rec.Path, nil
					}
				}
			}
			return normTarget, nil
		}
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
		for _, alias := range mdmeta.ParseFrontmatter(string(raw)).Frontmatter.Aliases {
			if strings.EqualFold(alias, cleanTarget) {
				return clean, nil
			}
		}
	}

	return normTarget, nil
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
	return s.migration.preview(ctx, sourceDir, mindName)
}

// ExecuteObsidianMigration creates a new Mind, migrates the Obsidian vault into it, and verifies integrity.
func (s *WorkspaceService) ExecuteObsidianMigration(ctx context.Context, sourceDir, mindName string, scratchDecisions map[string]string) (MigrationExecutionResult, error) {
	return s.migration.execute(ctx, sourceDir, mindName, scratchDecisions, s.createMindRecord)
}

func (s *WorkspaceService) ensureWALJournal(active *mind.Mind) (*wal.Journal, error) {
	s.walMu.Lock()
	defer s.walMu.Unlock()
	if s.walJournals == nil {
		s.walJournals = make(map[string]*wal.Journal)
	}
	if j, ok := s.walJournals[active.Manifest.MindID]; ok {
		return j, nil
	}
	j, err := wal.NewJournal(active.FS, s.clock)
	if err != nil {
		return nil, err
	}
	s.walJournals[active.Manifest.MindID] = j
	return j, nil
}

func (s *WorkspaceService) ensureHistoryService(active *mind.Mind) (*history.Service, error) {
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	if svc, ok := s.historyServices[active.Manifest.MindID]; ok {
		return svc, nil
	}
	svc, err := history.NewService(active.FS, s.clock)
	if err != nil {
		return nil, err
	}
	s.historyServices[active.Manifest.MindID] = svc
	return svc, nil
}

func (s *WorkspaceService) closeAllHistoryServices() error {
	s.walMu.Lock()
	clear(s.walJournals)
	s.walMu.Unlock()

	s.historyMu.Lock()
	services := make([]*history.Service, 0, len(s.historyServices))
	for id, svc := range s.historyServices {
		services = append(services, svc)
		delete(s.historyServices, id)
	}
	s.historyMu.Unlock()
	var errs []error
	for _, svc := range services {
		if err := svc.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// GetBacklinks returns incoming WikiLink/Markdown references to relPath from SQLite.
func (s *WorkspaceService) GetBacklinks(ctx context.Context, relPath string) ([]BacklinkDTO, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return nil, err
	}
	clean, err := normalizeMarkdownRelPath(relPath)
	if err != nil {
		return nil, err
	}
	idx, err := s.search.ensureIndexer(ctx, active)
	if err != nil {
		return nil, err
	}
	links, err := idx.GetIncomingLinks(ctx, clean)
	if err != nil {
		return nil, err
	}
	lineCache := make(map[string][]string)
	out := make([]BacklinkDTO, 0, len(links))
	for _, link := range links {
		lines, ok := lineCache[link.SourcePath]
		if !ok {
			raw, readErr := active.FS.ReadFile(ctx, link.SourcePath)
			if readErr == nil {
				lines = strings.Split(string(raw), "\n")
			}
			lineCache[link.SourcePath] = lines
		}
		snippet := link.SourcePath
		if link.LineNumber > 0 && link.LineNumber <= len(lines) {
			trimmed := strings.TrimSpace(lines[link.LineNumber-1])
			if trimmed != "" {
				snippet = trimmed
			}
		}
		base := path.Base(link.SourcePath)
		title := strings.TrimSuffix(base, ".md")
		out = append(out, BacklinkDTO{
			SourcePath:  link.SourcePath,
			SourceTitle: title,
			LineNumber:  link.LineNumber,
			Snippet:     snippet,
		})
	}
	return out, nil
}

// ListFileHistory returns 30-day zstd-compressed version history snapshots for relPath, newest first.
func (s *WorkspaceService) ListFileHistory(ctx context.Context, relPath string) ([]HistorySnapshotDTO, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return nil, err
	}
	clean, err := normalizeMarkdownRelPath(relPath)
	if err != nil {
		return nil, err
	}
	histSvc, err := s.ensureHistoryService(active)
	if err != nil {
		return nil, err
	}
	snaps, err := histSvc.ListSnapshots(ctx, clean)
	if err != nil {
		return nil, err
	}
	out := make([]HistorySnapshotDTO, 0, len(snaps))
	for _, snap := range snaps {
		out = append(out, HistorySnapshotDTO{
			SnapshotID: snap.ID,
			CreatedAt:  snap.CreatedAt.UTC().Format(time.RFC3339),
			SHA256:     snap.SHA256,
			Summary:    fmt.Sprintf("%d bytes", snap.SizeBytes),
		})
	}
	return out, nil
}

// RestoreFileHistory restores relPath to the given snapshotID and returns the restored content.
func (s *WorkspaceService) RestoreFileHistory(ctx context.Context, relPath, snapshotID string) (string, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return "", err
	}
	clean, err := normalizeMarkdownRelPath(relPath)
	if err != nil {
		return "", err
	}
	histSvc, err := s.ensureHistoryService(active)
	if err != nil {
		return "", err
	}
	_, content, err := histSvc.RestoreSnapshot(ctx, strings.TrimSpace(snapshotID))
	if err != nil {
		return "", err
	}
	if err := s.SaveNote(ctx, clean, string(content)); err != nil {
		return "", err
	}
	return string(content), nil
}

func (s *WorkspaceService) ensureTrashService(active *mind.Mind) (*trash.Service, error) {
	s.trashMu.Lock()
	defer s.trashMu.Unlock()
	if svc, ok := s.trashServices[active.Manifest.MindID]; ok {
		return svc, nil
	}
	svc, err := trash.NewService(active.FS, s.clock, nil)
	if err != nil {
		return nil, err
	}
	s.trashServices[active.Manifest.MindID] = svc
	return svc, nil
}

// ListTrash returns all recoverable soft-deleted files in .braindump/trash/.
func (s *WorkspaceService) ListTrash(ctx context.Context) ([]TrashItemDTO, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return nil, err
	}
	trashSvc, err := s.ensureTrashService(active)
	if err != nil {
		return nil, err
	}
	items, err := trashSvc.ListTrash(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]TrashItemDTO, 0, len(items))
	for _, it := range items {
		out = append(out, TrashItemDTO{
			ID:           it.ID,
			OriginalPath: it.OriginalPath,
			Kind:         string(it.ItemKind),
			SizeBytes:    it.SizeBytes,
			DeletedAt:    it.TrashedAt.UTC().Format(time.RFC3339),
			PurgeAfter:   it.PurgeAfter.UTC().Format(time.RFC3339),
		})
	}
	return out, nil
}

// RestoreFromTrash restores a soft-deleted file from .braindump/trash/ back to its original path.
func (s *WorkspaceService) RestoreFromTrash(ctx context.Context, trashID string) (string, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return "", err
	}
	trashSvc, err := s.ensureTrashService(active)
	if err != nil {
		return "", err
	}
	restored, err := trashSvc.Restore(ctx, strings.TrimSpace(trashID))
	if err != nil {
		return "", err
	}
	s.search.indexFiles(ctx, active, restored.OriginalPath)
	s.clearPendingDeletes(ctx, active, restored.OriginalPath)
	s.bus.Emit(TopicFilesChanged, map[string]any{"mindId": active.Manifest.MindID})
	return restored.OriginalPath, nil
}

// SetMindsDir updates the configured Minds root directory and optionally moves existing Minds into it.
func (s *WorkspaceService) SetMindsDir(ctx context.Context, newDir string, moveExisting bool) (WorkspaceState, error) {
	trimmed := strings.TrimSpace(newDir)
	if trimmed == "" {
		return WorkspaceState{}, errors.New("minds directory cannot be empty")
	}
	cleanNewDir := filepath.Clean(trimmed)

	oldDir, _, err := s.mindSvc.GetMindsDir(ctx)
	if err != nil {
		return WorkspaceState{}, err
	}
	cleanOldDir := filepath.Clean(oldDir)
	if cleanNewDir == cleanOldDir {
		if _, err := s.mindSvc.SetMindsDir(ctx, cleanNewDir); err != nil {
			return WorkspaceState{}, err
		}
		return s.GetWorkspaceState(ctx)
	}

	if moveExisting {
		s.mediaMu.Lock()
		recActive := s.activeRecorder != nil && s.activeRecorder.Status().Active
		s.mediaMu.Unlock()
		if recActive {
			return WorkspaceState{}, errors.New("cannot move Minds while recording is active")
		}

		minds, listErr := s.mindSvc.ListMinds(ctx)
		if listErr != nil {
			return WorkspaceState{}, listErr
		}
		var toMove []mind.MindSummary
		for _, m := range minds {
			if filepath.Clean(filepath.Dir(m.RootDir)) == cleanOldDir {
				toMove = append(toMove, m)
			}
		}

		if len(toMove) > 0 {
			// Guard against moving a Mind while a sync pass is actively running.
			var unlocks []func()
			unlockAll := func() {
				for _, fn := range unlocks {
					fn()
				}
			}
			for _, m := range toMove {
				unlock, ok := s.tryLockMindSync(m.MindID)
				if !ok {
					unlockAll()
					return WorkspaceState{}, fmt.Errorf("cannot move Mind %q while sync is in progress", m.Name)
				}
				unlocks = append(unlocks, unlock)
			}
			defer unlockAll()

			// Close open SQLite/history/plugin handles before moving directories on disk.
			s.stopAssetPruner()
			s.search.stopAllBackgroundEmbeddingSyncs()
			if pluginErr := s.plugins.closeAll(ctx); pluginErr != nil && s.logger != nil {
				s.logger.Warn("failed closing plugins before moving minds directory", "error", pluginErr)
			}
			if err := s.search.closeAll(); err != nil {
				return WorkspaceState{}, err
			}
			if err := s.closeAllHistoryServices(); err != nil {
				return WorkspaceState{}, err
			}
			s.trashMu.Lock()
			clear(s.trashServices)
			s.trashMu.Unlock()
			s.mediaMu.Lock()
			clear(s.transcriberServices)
			s.mediaMu.Unlock()

			if err := os.MkdirAll(cleanNewDir, 0o750); err != nil {
				return WorkspaceState{}, fmt.Errorf("create target minds directory: %w", err)
			}

			movedRoots := make(map[string]string, len(toMove))
			for _, m := range toMove {
				oldRoot := filepath.Clean(m.RootDir)
				newRoot := filepath.Join(cleanNewDir, filepath.Base(oldRoot))
				if _, statErr := os.Stat(newRoot); statErr == nil {
					return WorkspaceState{}, fmt.Errorf("target Mind directory already exists: %s", newRoot)
				}
				if err := moveDir(oldRoot, newRoot); err != nil {
					return WorkspaceState{}, fmt.Errorf("move Mind %q: %w", m.Name, err)
				}
				movedRoots[m.MindID] = newRoot
			}
			if err := s.mindSvc.RelocateMindRoots(ctx, movedRoots); err != nil {
				return WorkspaceState{}, err
			}
		}
	}

	if _, err := s.mindSvc.SetMindsDir(ctx, cleanNewDir); err != nil {
		return WorkspaceState{}, err
	}
	return s.GetWorkspaceState(ctx)
}

// LocateMindsDir points Brain Dump to an existing Minds directory that was moved outside the app.
func (s *WorkspaceService) LocateMindsDir(ctx context.Context, locatedDir string) (WorkspaceState, error) {
	trimmed := strings.TrimSpace(locatedDir)
	if trimmed == "" {
		return WorkspaceState{}, errors.New("located minds directory cannot be empty")
	}
	cleanDir := filepath.Clean(trimmed)
	info, err := os.Stat(cleanDir)
	if err != nil {
		return WorkspaceState{}, fmt.Errorf("locate minds directory: %w", err)
	}
	if !info.IsDir() {
		return WorkspaceState{}, fmt.Errorf("selected path is not a directory: %s", cleanDir)
	}
	if _, err := s.mindSvc.SetMindsDir(ctx, cleanDir); err != nil {
		return WorkspaceState{}, err
	}
	return s.GetWorkspaceState(ctx)
}

func moveDir(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := copyDirRecursive(src, dst); err != nil {
		_ = os.RemoveAll(dst)
		return err
	}
	return os.RemoveAll(src)
}

func copyDirRecursive(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(src, path)
		if relErr != nil {
			return relErr
		}
		target := filepath.Join(dst, rel)
		info, infoErr := d.Info()
		if infoErr != nil {
			return infoErr
		}
		if d.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		if d.Type()&os.ModeSymlink != 0 {
			linkTarget, readErr := os.Readlink(path)
			if readErr != nil {
				return readErr
			}
			return os.Symlink(linkTarget, target)
		}
		in, openErr := os.Open(path)
		if openErr != nil {
			return openErr
		}
		defer in.Close()
		out, createErr := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if createErr != nil {
			return createErr
		}
		if _, copyErr := io.Copy(out, in); copyErr != nil {
			_ = out.Close()
			return copyErr
		}
		return out.Close()
	})
}
