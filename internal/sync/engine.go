package sync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"sort"
	"strings"
	stdsync "sync"
	"time"

	"github.com/darin/braindump/internal/crypto"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/sync/remote"
)

const (
	syncStateFile  = ".braindump/sync-state.json"
	syncBaseDir    = ".braindump/sync-base"
	maxSyncWorkers = 8
)

type localFileStat struct {
	ModTimeUnixNano int64  `json:"modTimeUnixNano"`
	SizeBytes       int64  `json:"sizeBytes"`
	SHA256          string `json:"sha256"`
}

type localSyncState struct {
	LastSyncedAt time.Time                `json:"lastSyncedAt"`
	KnownSHA256  map[string]string        `json:"knownSha256"`
	FileStats    map[string]localFileStat `json:"fileStats,omitempty"`
}

type encryptedFileMeta struct {
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"sizeBytes"`
}

// Engine coordinates Per-Mind sync between a local MindFS and a RemoteStore.
type Engine struct {
	fs     ports.MindFS
	km     *crypto.KeyManager
	clock  ports.Clock
	bus    ports.WindowEventBus
	logger *slog.Logger
	syncMu stdsync.Mutex
}

// NewEngine constructs a SyncEngine with fail-fast dependency validation.
func NewEngine(deps EngineDeps) (*Engine, error) {
	if deps.MindFS == nil {
		return nil, errors.New("sync: MindFS dependency is required")
	}
	if deps.KeyManager == nil {
		return nil, errors.New("sync: KeyManager dependency is required")
	}
	if deps.Clock == nil {
		return nil, errors.New("sync: Clock dependency is required")
	}
	if deps.EventBus == nil {
		return nil, errors.New("sync: EventBus dependency is required")
	}
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Engine{
		fs:     deps.MindFS,
		km:     deps.KeyManager,
		clock:  deps.Clock,
		bus:    deps.EventBus,
		logger: logger,
	}, nil
}

// SyncOnce performs one bidirectional sync pass against store.
func (e *Engine) SyncOnce(
	ctx context.Context,
	mindID string,
	e2eeEnabled bool,
	store remote.RemoteStore,
	pendingDeletes []string,
) (SyncResult, error) {
	return e.syncInternal(ctx, mindID, e2eeEnabled, store, pendingDeletes, nil, nil)
}

// ResolveConflicts applies explicit per-file conflict resolutions and completes sync.
func (e *Engine) ResolveConflicts(
	ctx context.Context,
	mindID string,
	e2eeEnabled bool,
	store remote.RemoteStore,
	resolutions map[string]ConflictResolution,
) (SyncResult, error) {
	return e.ResolveConflictsWithContent(ctx, mindID, e2eeEnabled, store, resolutions, nil)
}

// ResolveConflictsWithContent applies per-file conflict resolutions, including user-merged text content, and completes sync.
func (e *Engine) ResolveConflictsWithContent(
	ctx context.Context,
	mindID string,
	e2eeEnabled bool,
	store remote.RemoteStore,
	resolutions map[string]ConflictResolution,
	mergedContents map[string]string,
) (SyncResult, error) {
	for relPath, res := range resolutions {
		if res != ResolutionKeepLocal && res != ResolutionKeepRemote && res != ResolutionKeepBoth && res != ResolutionUseMerged {
			return SyncResult{}, fmt.Errorf("%w: %q for %s", ErrInvalidResolution, res, relPath)
		}
		if res == ResolutionUseMerged {
			if _, ok := mergedContents[relPath]; !ok {
				return SyncResult{}, fmt.Errorf("%w: missing merged content for %s", ErrInvalidResolution, relPath)
			}
		}
	}
	return e.syncInternal(ctx, mindID, e2eeEnabled, store, nil, resolutions, mergedContents)
}

func (e *Engine) failWithState(mindID string, state State, label string, err error) (SyncResult, error) {
	e.logger.Error("sync failed", "mindId", mindID, "state", state, "err", err)
	e.emitStatus(StatusEvent{
		MindID:       mindID,
		State:        state,
		Label:        label,
		ErrorMessage: err.Error(),
	})
	return SyncResult{State: state}, err
}

func (e *Engine) syncInternal(
	ctx context.Context,
	mindID string,
	e2eeEnabled bool,
	store remote.RemoteStore,
	pendingDeletes []string,
	resolutions map[string]ConflictResolution,
	mergedContents map[string]string,
) (SyncResult, error) {
	if store == nil {
		return SyncResult{}, errors.New("sync: RemoteStore is required")
	}
	e.syncMu.Lock()
	defer e.syncMu.Unlock()
	started := e.clock.Now()

	var cipher *crypto.Cipher
	if e2eeEnabled {
		masterKey, err := e.km.LoadMasterKey(ctx, mindID)
		if err != nil {
			return e.failWithState(mindID, StateAuthError, "Auth / Config Error", err)
		}
		cipher, err = crypto.NewCipher(masterKey)
		clear(masterKey)
		if err != nil {
			return e.failWithState(mindID, StateAuthError, "Auth / Config Error", err)
		}
	}

	e.emitStatus(StatusEvent{
		MindID: mindID,
		State:  StateSyncing,
		Label:  "Syncing...",
	})

	manifest, etag, err := store.GetManifest(ctx)
	if err != nil {
		return e.failWithState(mindID, StateOffline, "Offline", err)
	}

	// Prevent E2EE downgrade or mixing plaintext into an encrypted remote.
	if (len(manifest.Files) > 0 || manifest.MindID != "") && manifest.E2EEEnabled != e2eeEnabled {
		return e.failWithState(mindID, StateAuthError, "Auth / Config Error",
			fmt.Errorf("sync: remote E2EE state (%v) does not match Mind E2EE setting (%v)", manifest.E2EEEnabled, e2eeEnabled))
	}

	state, err := e.loadLocalState(ctx)
	if err != nil {
		return e.failWithState(mindID, StateAuthError, "Sync State Error", err)
	}

	type decodedEntry struct {
		remoteKey string
		entry     remote.RemoteFileEntry
		plainSHA  string
		plainSize int64
	}
	remoteByPlain := make(map[string]decodedEntry, len(manifest.Files))
	for rawKey, entry := range manifest.Files {
		plainPath := rawKey
		plainSHA := entry.SHA256
		plainSize := entry.SizeBytes
		if cipher != nil {
			decPath, decErr := cipher.DecryptString(rawKey)
			if decErr != nil {
				return e.failWithState(mindID, StateAuthError, "Auth / Config Error", fmt.Errorf("decrypt remote manifest path: %w", decErr))
			}
			plainPath = decPath
			if entry.EncryptedMeta != "" {
				decMetaJSON, metaErr := cipher.DecryptString(entry.EncryptedMeta)
				if metaErr != nil {
					return e.failWithState(mindID, StateAuthError, "Auth / Config Error", fmt.Errorf("decrypt remote file metadata: %w", metaErr))
				}
				var meta encryptedFileMeta
				if uErr := json.Unmarshal([]byte(decMetaJSON), &meta); uErr != nil {
					return e.failWithState(mindID, StateAuthError, "Auth / Config Error", fmt.Errorf("decode remote file metadata: %w", uErr))
				}
				plainSHA = meta.SHA256
				plainSize = meta.SizeBytes
			}
		}
		remoteByPlain[plainPath] = decodedEntry{
			remoteKey: rawKey,
			entry:     entry,
			plainSHA:  plainSHA,
			plainSize: plainSize,
		}
	}

	// Stream SHA-256 of local files without loading all binary assets into RAM simultaneously.
	localEntries, err := e.fs.ListFiles(ctx)
	if err != nil {
		return e.failWithState(mindID, StateAuthError, "Local Read Error", err)
	}
	type localFile struct {
		sha256  string
		modTime time.Time
		size    int64
	}
	localByPath := make(map[string]localFile)
	for _, entry := range localEntries {
		if entry.RelPath == ".braindump" || strings.HasPrefix(entry.RelPath, ".braindump/") {
			continue
		}
		if prev, ok := state.FileStats[entry.RelPath]; ok &&
			prev.SHA256 != "" &&
			prev.SizeBytes == entry.SizeBytes &&
			prev.ModTimeUnixNano == entry.ModTime.UnixNano() {
			localByPath[entry.RelPath] = localFile{
				sha256:  prev.SHA256,
				modTime: entry.ModTime,
				size:    entry.SizeBytes,
			}
			continue
		}
		sum, size, hashErr := e.hashLocalFile(ctx, entry.RelPath)
		if hashErr != nil {
			return e.failWithState(mindID, StateAuthError, "Local Read Error", hashErr)
		}
		localByPath[entry.RelPath] = localFile{
			sha256:  sum,
			modTime: entry.ModTime,
			size:    size,
		}
	}

	pendingDeleteSet := make(map[string]struct{}, len(pendingDeletes))
	for _, p := range pendingDeletes {
		clean := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"), "./")
		if clean != "" {
			pendingDeleteSet[clean] = struct{}{}
		}
	}

	allPathsSet := make(map[string]struct{})
	for p := range localByPath {
		allPathsSet[p] = struct{}{}
	}
	for p := range remoteByPlain {
		allPathsSet[p] = struct{}{}
	}
	for p := range pendingDeleteSet {
		allPathsSet[p] = struct{}{}
	}
	allPaths := make([]string, 0, len(allPathsSet))
	for p := range allPathsSet {
		allPaths = append(allPaths, p)
	}
	sort.Strings(allPaths)

	type plannedAction struct {
		kind       string // "upload", "download", "delete_remote", "delete_local", "keep_both", "write_and_upload", "noop"
		relPath    string
		loc        localFile
		rem        decodedEntry
		copyPath   string
		mergedData []byte
	}

	now := e.clock.Now().UTC()
	var actions []plannedAction
	var conflicts []ConflictItem

	// Phase 1: Plan all actions and detect ALL conflicts BEFORE mutating local disk or uploading.
	for _, relPath := range allPaths {
		loc, hasLocal := localByPath[relPath]
		rem, hasRemote := remoteByPlain[relPath]
		knownSHA := state.KnownSHA256[relPath]
		_, isExplicitDel := pendingDeleteSet[relPath]
		// Infer local deletion if file was previously synced and is now absent locally.
		isLocalDeleted := !hasLocal && (isExplicitDel || (knownSHA != "" && hasRemote && !rem.entry.Deleted && rem.plainSHA == knownSHA))

		if isLocalDeleted {
			if hasRemote && !rem.entry.Deleted {
				actions = append(actions, plannedAction{kind: "delete_remote", relPath: relPath, rem: rem})
			} else if hasRemote {
				actions = append(actions, plannedAction{kind: "noop", relPath: relPath, rem: rem})
			}
			continue
		}

		if hasRemote && rem.entry.Deleted {
			if !hasLocal {
				actions = append(actions, plannedAction{kind: "noop", relPath: relPath, rem: rem})
				continue
			}
			if loc.sha256 == knownSHA {
				actions = append(actions, plannedAction{kind: "delete_local", relPath: relPath, rem: rem})
				continue
			}
			// Deleted remotely AND modified locally -> conflict unless resolved.
			if res, hasRes := resolutions[relPath]; hasRes {
				switch res {
				case ResolutionKeepLocal:
					actions = append(actions, plannedAction{kind: "upload", relPath: relPath, loc: loc, rem: rem})
				case ResolutionKeepRemote:
					actions = append(actions, plannedAction{kind: "delete_local", relPath: relPath, rem: rem})
				case ResolutionKeepBoth:
					copyPath := uniqueConflictCopyPath(relPath, now, localByPath)
					actions = append(actions, plannedAction{kind: "delete_local_keep_copy", relPath: relPath, loc: loc, rem: rem, copyPath: copyPath})
				}
				continue
			}
			localPreview, _ := e.readPreview(ctx, relPath)
			conflicts = append(conflicts, ConflictItem{
				Path:            relPath,
				LocalUpdatedAt:  loc.modTime,
				RemoteUpdatedAt: rem.entry.UpdatedAt,
				LocalPreview:    localPreview,
				RemotePreview:   "[deleted remotely]",
			})
			continue
		}

		if hasLocal && !hasRemote {
			actions = append(actions, plannedAction{kind: "upload", relPath: relPath, loc: loc})
			continue
		}

		if !hasLocal && hasRemote && !rem.entry.Deleted {
			actions = append(actions, plannedAction{kind: "download", relPath: relPath, rem: rem})
			continue
		}

		if hasLocal && hasRemote && !rem.entry.Deleted {
			if loc.sha256 == rem.plainSHA {
				actions = append(actions, plannedAction{kind: "noop", relPath: relPath, loc: loc, rem: rem})
				continue
			}
			if knownSHA != "" && loc.sha256 == knownSHA && rem.plainSHA != knownSHA {
				actions = append(actions, plannedAction{kind: "download", relPath: relPath, rem: rem})
				continue
			}
			if knownSHA != "" && rem.plainSHA == knownSHA && loc.sha256 != knownSHA {
				actions = append(actions, plannedAction{kind: "upload", relPath: relPath, loc: loc, rem: rem})
				continue
			}

			if res, hasRes := resolutions[relPath]; hasRes {
				switch res {
				case ResolutionKeepLocal:
					actions = append(actions, plannedAction{kind: "upload", relPath: relPath, loc: loc, rem: rem})
				case ResolutionKeepRemote:
					actions = append(actions, plannedAction{kind: "download", relPath: relPath, rem: rem})
				case ResolutionKeepBoth:
					copyPath := uniqueConflictCopyPath(relPath, now, localByPath)
					actions = append(actions, plannedAction{kind: "keep_both", relPath: relPath, loc: loc, rem: rem, copyPath: copyPath})
				case ResolutionUseMerged:
					mergedText := mergedContents[relPath]
					actions = append(actions, plannedAction{kind: "write_and_upload", relPath: relPath, loc: loc, rem: rem, mergedData: []byte(mergedText)})
				}
				continue
			}

			localRaw, localReadErr := e.fs.ReadFile(ctx, relPath)
			localPreview := ""
			if localReadErr == nil {
				localPreview = previewText(localRaw, 400)
			}

			var remotePlain []byte
			var dlErr error
			remotePreview := "[unavailable]"
			remotePlain, dlErr = e.downloadRemoteFile(ctx, rem.entry.ObjectKey, rem.plainSHA, cipher, store)
			if dlErr != nil {
				e.logger.Warn("failed fetching remote conflict preview", "path", relPath, "err", dlErr)
				remotePreview = fmt.Sprintf("[preview unavailable: %v]", dlErr)
			} else {
				remotePreview = previewText(remotePlain, 400)
			}

			item := ConflictItem{
				Path:            relPath,
				LocalUpdatedAt:  loc.modTime,
				RemoteUpdatedAt: rem.entry.UpdatedAt,
				LocalPreview:    localPreview,
				RemotePreview:   remotePreview,
			}

			if localReadErr == nil && dlErr == nil && isMergeableText(relPath, localRaw) && isMergeableText(relPath, remotePlain) {
				item.LocalContent = string(localRaw)
				item.RemoteContent = string(remotePlain)
				baseText := ""
				if knownSHA != "" {
					if baseRaw, ok := e.loadBaseSnapshot(ctx, knownSHA); ok && isMergeableText(relPath, baseRaw) {
						baseText = string(baseRaw)
						item.BaseContent = baseText
						mergedText, hasConflict := ThreeWayMerge(baseText, item.LocalContent, item.RemoteContent)
						if !hasConflict {
							actions = append(actions, plannedAction{
								kind:       "write_and_upload",
								relPath:    relPath,
								loc:        loc,
								rem:        rem,
								mergedData: []byte(mergedText),
							})
							continue
						}
						item.MergedPreview = mergedText
					} else {
						mergedText, _ := ThreeWayMerge("", item.LocalContent, item.RemoteContent)
						item.MergedPreview = mergedText
					}
				} else {
					mergedText, _ := ThreeWayMerge("", item.LocalContent, item.RemoteContent)
					item.MergedPreview = mergedText
				}
			} else {
				item.IsBinary = true
			}

			conflicts = append(conflicts, item)
		}
	}

	if len(conflicts) > 0 {
		e.logger.Info("sync conflicts detected", "mindId", mindID, "conflicts", len(conflicts))
		e.emitStatus(StatusEvent{
			MindID:       mindID,
			State:        StateConflict,
			Label:        fmt.Sprintf("Conflict (%d)", len(conflicts)),
			PendingCount: len(conflicts),
		})
		return SyncResult{
			State:     StateConflict,
			Conflicts: conflicts,
		}, nil
	}

	// Count actionable transfers for k/N progress reporting.
	totalTransfers := 0
	for _, act := range actions {
		if act.kind != "noop" {
			totalTransfers++
		}
	}

	nextFiles := make(map[string]remote.RemoteFileEntry, len(actions))
	nextKnown := make(map[string]string, len(actions))
	var result SyncResult
	progress := 0

	emitProgress := func() {
		progress++
		e.emitStatus(StatusEvent{
			MindID:   mindID,
			State:    StateSyncing,
			Label:    fmt.Sprintf("Syncing (%d/%d)...", progress, totalTransfers),
			Progress: progress,
			Total:    totalTransfers,
		})
	}

	// Phase 2: Execute planned transfers.
	var stateMu stdsync.Mutex
	var progMu stdsync.Mutex
	emitProgressSafe := func() {
		progMu.Lock()
		defer progMu.Unlock()
		emitProgress()
	}

	var concurrentIdxs []int
	for idx, act := range actions {
		if act.kind == "upload" || act.kind == "download" {
			concurrentIdxs = append(concurrentIdxs, idx)
			continue
		}
		switch act.kind {
		case "noop":
			if act.rem.remoteKey != "" {
				nextFiles[act.rem.remoteKey] = act.rem.entry
			}
			if act.loc.sha256 != "" {
				nextKnown[act.relPath] = act.loc.sha256
				e.ensureBaseSnapshotFromDisk(ctx, act.relPath, act.loc.sha256)
			}

		case "delete_remote":
			act.rem.entry.Deleted = true
			act.rem.entry.UpdatedAt = now
			nextFiles[act.rem.remoteKey] = act.rem.entry
			result.Deleted++
			emitProgress()

		case "delete_local":
			if rmErr := e.fs.Remove(ctx, act.relPath, writeScopeForPath(act.relPath)); rmErr != nil && !errors.Is(rmErr, ports.ErrFileNotFound) {
				return e.failWithState(mindID, StateAuthError, "Local Delete Error", rmErr)
			}
			nextFiles[act.rem.remoteKey] = act.rem.entry
			result.Deleted++
			emitProgress()

		case "delete_local_keep_copy":
			raw, readErr := e.fs.ReadFile(ctx, act.relPath)
			if readErr != nil {
				return e.failWithState(mindID, StateAuthError, "Local Read Error", readErr)
			}
			if wErr := e.fs.WriteFileAtomic(ctx, act.copyPath, raw, writeScopeForPath(act.copyPath)); wErr != nil {
				return e.failWithState(mindID, StateAuthError, "Local Write Error", wErr)
			}
			copyEntry, copyKey, upErr := e.uploadLocalFile(ctx, act.copyPath, raw, act.loc.sha256, "", cipher, store, now)
			if upErr != nil {
				return e.failWithState(mindID, StateOffline, "Upload Failed", upErr)
			}
			nextFiles[copyKey] = copyEntry
			nextKnown[act.copyPath] = act.loc.sha256
			result.Uploaded++

			if rmErr := e.fs.Remove(ctx, act.relPath, writeScopeForPath(act.relPath)); rmErr != nil && !errors.Is(rmErr, ports.ErrFileNotFound) {
				return e.failWithState(mindID, StateAuthError, "Local Delete Error", rmErr)
			}
			nextFiles[act.rem.remoteKey] = act.rem.entry
			result.Deleted++
			emitProgress()

		case "upload", "download":
			// Handled concurrently in the bounded worker pool below.

		case "write_and_upload":
			if wErr := e.fs.WriteFileAtomic(ctx, act.relPath, act.mergedData, writeScopeForPath(act.relPath)); wErr != nil {
				return e.failWithState(mindID, StateAuthError, "Local Write Error", wErr)
			}
			mergedSHA := sha256Hex(act.mergedData)
			entry, rKey, upErr := e.uploadLocalFile(ctx, act.relPath, act.mergedData, mergedSHA, act.rem.remoteKey, cipher, store, now)
			if upErr != nil {
				return e.failWithState(mindID, StateOffline, "Upload Failed", upErr)
			}
			nextFiles[rKey] = entry
			nextKnown[act.relPath] = mergedSHA
			e.saveBaseSnapshot(ctx, act.relPath, mergedSHA, act.mergedData)
			result.Uploaded++
			emitProgressSafe()

		case "keep_both":
			raw, readErr := e.fs.ReadFile(ctx, act.relPath)
			if readErr != nil {
				return e.failWithState(mindID, StateAuthError, "Local Read Error", readErr)
			}
			if wErr := e.fs.WriteFileAtomic(ctx, act.copyPath, raw, writeScopeForPath(act.copyPath)); wErr != nil {
				return e.failWithState(mindID, StateAuthError, "Local Write Error", wErr)
			}
			copyEntry, copyKey, upErr := e.uploadLocalFile(ctx, act.copyPath, raw, act.loc.sha256, "", cipher, store, now)
			if upErr != nil {
				return e.failWithState(mindID, StateOffline, "Upload Failed", upErr)
			}
			nextFiles[copyKey] = copyEntry
			nextKnown[act.copyPath] = act.loc.sha256
			result.Uploaded++

			plain, dlErr := e.downloadRemoteFile(ctx, act.rem.entry.ObjectKey, act.rem.plainSHA, cipher, store)
			if dlErr != nil {
				return e.failWithState(mindID, StateOffline, "Download Failed", dlErr)
			}
			if wErr := e.fs.WriteFileAtomic(ctx, act.relPath, plain, writeScopeForPath(act.relPath)); wErr != nil {
				return e.failWithState(mindID, StateAuthError, "Local Write Error", wErr)
			}
			nextFiles[act.rem.remoteKey] = act.rem.entry
			nextKnown[act.relPath] = sha256Hex(plain)
			result.Downloaded++
			emitProgressSafe()
		}
	}

	if len(concurrentIdxs) > 0 {
		workCtx, cancelWork := context.WithCancel(ctx)
		defer cancelWork()

		jobs := make(chan int, len(concurrentIdxs))
		for _, idx := range concurrentIdxs {
			jobs <- idx
		}
		close(jobs)

		workers := maxSyncWorkers
		if len(concurrentIdxs) < workers {
			workers = len(concurrentIdxs)
		}

		var firstErrState State
		var firstErrLabel string
		var firstErr error
		var errOnce stdsync.Once
		recordErr := func(st State, label string, err error) {
			errOnce.Do(func() {
				firstErrState = st
				firstErrLabel = label
				firstErr = err
				cancelWork()
			})
		}

		var wg stdsync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range jobs {
					if workCtx.Err() != nil {
						return
					}
					act := actions[idx]
					switch act.kind {
					case "upload":
						raw, readErr := e.fs.ReadFile(workCtx, act.relPath)
						if readErr != nil {
							recordErr(StateAuthError, "Local Read Error", readErr)
							return
						}
						entry, rKey, upErr := e.uploadLocalFile(workCtx, act.relPath, raw, act.loc.sha256, act.rem.remoteKey, cipher, store, now)
						if upErr != nil {
							recordErr(StateOffline, "Upload Failed", upErr)
							return
						}
						e.saveBaseSnapshot(workCtx, act.relPath, act.loc.sha256, raw)
						stateMu.Lock()
						nextFiles[rKey] = entry
						nextKnown[act.relPath] = act.loc.sha256
						result.Uploaded++
						stateMu.Unlock()
						emitProgressSafe()

					case "download":
						plain, dlErr := e.downloadRemoteFile(workCtx, act.rem.entry.ObjectKey, act.rem.plainSHA, cipher, store)
						if dlErr != nil {
							recordErr(StateOffline, "Download Failed", dlErr)
							return
						}
						if wErr := e.fs.WriteFileAtomic(workCtx, act.relPath, plain, writeScopeForPath(act.relPath)); wErr != nil {
							recordErr(StateAuthError, "Local Write Error", wErr)
							return
						}
						plainSHA := sha256Hex(plain)
						e.saveBaseSnapshot(workCtx, act.relPath, plainSHA, plain)
						stateMu.Lock()
						nextFiles[act.rem.remoteKey] = act.rem.entry
						nextKnown[act.relPath] = plainSHA
						result.Downloaded++
						stateMu.Unlock()
						emitProgressSafe()
					}
				}
			}()
		}
		wg.Wait()
		if firstErr != nil {
			return e.failWithState(mindID, firstErrState, firstErrLabel, firstErr)
		}
	}

	var wrappedKey *crypto.WrappedKey
	if e2eeEnabled {
		if wk, wErr := e.km.LoadWrappedKey(ctx, mindID); wErr == nil {
			wrappedKey = &wk
		} else if manifest.WrappedKey != nil {
			wrappedKey = manifest.WrappedKey
		}
	}

	nextManifest := remote.RemoteManifest{
		Version:     1,
		MindID:      mindID,
		E2EEEnabled: e2eeEnabled,
		WrappedKey:  wrappedKey,
		UpdatedAt:   now,
		Files:       nextFiles,
	}
	if _, casErr := store.PutManifestCAS(ctx, nextManifest, etag); casErr != nil {
		if errors.Is(casErr, remote.ErrManifestConflict) {
			return e.failWithState(mindID, StateConflict, "Conflict (Manifest)", casErr)
		}
		return e.failWithState(mindID, StateOffline, "Sync Failed", casErr)
	}

	nextStats := make(map[string]localFileStat, len(nextKnown))
	missingStat := false
	for relPath, sha := range nextKnown {
		if loc, ok := localByPath[relPath]; ok && loc.sha256 == sha {
			nextStats[relPath] = localFileStat{
				ModTimeUnixNano: loc.modTime.UnixNano(),
				SizeBytes:       loc.size,
				SHA256:          sha,
			}
			continue
		}
		missingStat = true
	}
	if missingStat {
		if refreshed, listErr := e.fs.ListFiles(ctx); listErr == nil {
			for _, entry := range refreshed {
				if sha, ok := nextKnown[entry.RelPath]; ok {
					nextStats[entry.RelPath] = localFileStat{
						ModTimeUnixNano: entry.ModTime.UnixNano(),
						SizeBytes:       entry.SizeBytes,
						SHA256:          sha,
					}
				}
			}
		}
	}

	if saveErr := e.saveLocalState(ctx, localSyncState{
		LastSyncedAt: now,
		KnownSHA256:  nextKnown,
		FileStats:    nextStats,
	}); saveErr != nil {
		return e.failWithState(mindID, StateAuthError, "Sync State Error", saveErr)
	}
	e.pruneBaseSnapshots(ctx, localEntries, nextKnown)

	result.State = StateSynced
	result.LastSyncedAt = now
	e.logger.Info("sync completed",
		"mindId", mindID,
		"e2ee", e2eeEnabled,
		"uploaded", result.Uploaded,
		"downloaded", result.Downloaded,
		"deleted", result.Deleted,
		"durationMs", e.clock.Now().Sub(started).Milliseconds(),
	)
	e.emitStatus(StatusEvent{
		MindID:       mindID,
		State:        StateSynced,
		Label:        "Synced",
		LastSyncedAt: now,
	})
	return result, nil
}

func (e *Engine) hashLocalFile(ctx context.Context, relPath string) (string, int64, error) {
	rc, err := e.fs.OpenReader(ctx, relPath)
	if err != nil {
		return "", 0, err
	}
	defer rc.Close()
	h := sha256.New()
	n, err := io.Copy(h, rc)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func (e *Engine) readPreview(ctx context.Context, relPath string) (string, error) {
	rc, err := e.fs.OpenReader(ctx, relPath)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	buf := make([]byte, 1600)
	n, err := io.ReadFull(rc, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", err
	}
	return previewText(buf[:n], 400), nil
}

func (e *Engine) uploadLocalFile(
	ctx context.Context,
	relPath string,
	plain []byte,
	plainSHA string,
	existingRemoteKey string,
	cipher *crypto.Cipher,
	store remote.RemoteStore,
	now time.Time,
) (remote.RemoteFileEntry, string, error) {
	payload := plain
	objKey := "objects/" + plainSHA
	remoteKey := existingRemoteKey
	entry := remote.RemoteFileEntry{
		ObjectKey: objKey,
		SHA256:    plainSHA,
		SizeBytes: int64(len(plain)),
		UpdatedAt: now,
	}

	if cipher != nil {
		enc, err := cipher.Encrypt(plain)
		if err != nil {
			return remote.RemoteFileEntry{}, "", err
		}
		payload = enc
		objKey = "objects/" + sha256Hex(enc)
		if remoteKey == "" {
			encPath, err := cipher.EncryptString(relPath)
			if err != nil {
				return remote.RemoteFileEntry{}, "", err
			}
			remoteKey = encPath
		}
		metaBytes, mErr := json.Marshal(encryptedFileMeta{
			SHA256:    plainSHA,
			SizeBytes: int64(len(plain)),
		})
		if mErr != nil {
			return remote.RemoteFileEntry{}, "", mErr
		}
		encMeta, eErr := cipher.EncryptString(string(metaBytes))
		if eErr != nil {
			return remote.RemoteFileEntry{}, "", eErr
		}
		// Never leak plaintext SHA-256 or byte size in E2EE remote manifests.
		entry = remote.RemoteFileEntry{
			ObjectKey:     objKey,
			EncryptedMeta: encMeta,
			UpdatedAt:     now,
		}
	} else if remoteKey == "" {
		remoteKey = relPath
	}

	if err := store.PutObject(ctx, objKey, payload); err != nil {
		return remote.RemoteFileEntry{}, "", err
	}

	return entry, remoteKey, nil
}

func (e *Engine) downloadRemoteFile(
	ctx context.Context,
	objKey string,
	expectedPlainSHA string,
	cipher *crypto.Cipher,
	store remote.RemoteStore,
) ([]byte, error) {
	raw, err := store.GetObject(ctx, objKey)
	if err != nil {
		return nil, err
	}
	plain := raw
	if cipher != nil {
		dec, decErr := cipher.Decrypt(raw)
		if decErr != nil {
			return nil, fmt.Errorf("decrypt object %s: %w", objKey, decErr)
		}
		plain = dec
	}
	if expectedPlainSHA != "" && sha256Hex(plain) != expectedPlainSHA {
		return nil, fmt.Errorf("remote object %s SHA-256 mismatch", objKey)
	}
	return plain, nil
}

func (e *Engine) loadLocalState(ctx context.Context) (localSyncState, error) {
	raw, err := e.fs.ReadFile(ctx, syncStateFile)
	if err != nil {
		if errors.Is(err, ports.ErrFileNotFound) {
			return localSyncState{KnownSHA256: map[string]string{}}, nil
		}
		return localSyncState{}, err
	}
	var st localSyncState
	if err := json.Unmarshal(raw, &st); err != nil {
		return localSyncState{}, fmt.Errorf("decode %s: %w", syncStateFile, err)
	}
	if st.KnownSHA256 == nil {
		st.KnownSHA256 = map[string]string{}
	}
	return st, nil
}

func (e *Engine) saveLocalState(ctx context.Context, st localSyncState) error {
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return e.fs.WriteFileAtomic(ctx, syncStateFile, raw, ports.WriteScopeSystem)
}

func (e *Engine) loadBaseSnapshot(ctx context.Context, sha string) ([]byte, bool) {
	if sha == "" {
		return nil, false
	}
	raw, err := e.fs.ReadFile(ctx, path.Join(syncBaseDir, sha))
	if err != nil {
		return nil, false
	}
	return raw, true
}

func (e *Engine) saveBaseSnapshot(ctx context.Context, relPath, sha string, data []byte) {
	if sha == "" || !isMergeableText(relPath, data) {
		return
	}
	if _, ok := e.loadBaseSnapshot(ctx, sha); ok {
		return
	}
	basePath := path.Join(syncBaseDir, sha)
	if err := e.fs.WriteFileAtomic(ctx, basePath, data, ports.WriteScopeSystem); err != nil {
		e.logger.Warn("failed caching sync base snapshot", "path", relPath, "err", err)
	}
}

func (e *Engine) ensureBaseSnapshotFromDisk(ctx context.Context, relPath, sha string) {
	if sha == "" {
		return
	}
	if _, ok := e.loadBaseSnapshot(ctx, sha); ok {
		return
	}
	raw, err := e.fs.ReadFile(ctx, relPath)
	if err != nil {
		return
	}
	e.saveBaseSnapshot(ctx, relPath, sha, raw)
}

func (e *Engine) pruneBaseSnapshots(ctx context.Context, entries []ports.FileEntry, known map[string]string) {
	keep := make(map[string]struct{}, len(known))
	for _, sha := range known {
		if sha != "" {
			keep[sha] = struct{}{}
		}
	}
	prefix := syncBaseDir + "/"
	for _, entry := range entries {
		if !strings.HasPrefix(entry.RelPath, prefix) {
			continue
		}
		sha := strings.TrimPrefix(entry.RelPath, prefix)
		if sha == "" || strings.Contains(sha, "/") {
			continue
		}
		if _, ok := keep[sha]; ok {
			continue
		}
		if err := e.fs.Remove(ctx, entry.RelPath, ports.WriteScopeSystem); err != nil && !errors.Is(err, ports.ErrFileNotFound) {
			e.logger.Warn("failed pruning obsolete sync base snapshot", "path", entry.RelPath, "err", err)
		}
	}
}

func (e *Engine) emitStatus(ev StatusEvent) {
	e.bus.Emit("sync:status", ev)
}

func writeScopeForPath(relPath string) ports.WriteScope {
	if relPath == "events" || strings.HasPrefix(relPath, "events/") {
		return ports.WriteScopeEventEngine
	}
	return ports.WriteScopeUser
}

func uniqueConflictCopyPath[V any](relPath string, now time.Time, existing map[string]V) string {
	ext := path.Ext(relPath)
	stem := strings.TrimSuffix(relPath, ext)
	ts := now.UTC().Format("20060102T150405Z")
	candidate := fmt.Sprintf("%s.conflict-%s%s", stem, ts, ext)
	if _, ok := existing[candidate]; !ok {
		return candidate
	}
	for n := 2; ; n++ {
		candidate = fmt.Sprintf("%s.conflict-%s-%d%s", stem, ts, n, ext)
		if _, ok := existing[candidate]; !ok {
			return candidate
		}
	}
}

func previewText(b []byte, maxRunes int) string {
	if len(b) > maxRunes*4 {
		b = b[:maxRunes*4]
	}
	runes := []rune(string(b))
	if len(runes) <= maxRunes {
		return string(runes)
	}
	return string(runes[:maxRunes]) + "..."
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
