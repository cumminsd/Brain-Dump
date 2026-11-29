package trash

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/darin/braindump/internal/ports"
)

const (
	// DefaultRetention is the unified 7-day soft-delete retention window.
	DefaultRetention = 7 * 24 * time.Hour

	indexPath = ".braindump/trash/index.json"
	trashRoot = ".braindump/trash"
)

// ItemKind classifies soft-deleted Mind items.
type ItemKind string

const (
	KindNote  ItemKind = "note"
	KindEvent ItemKind = "event"
	KindAsset ItemKind = "asset"
)

var (
	// ErrInvalidDependency indicates a nil MindFS or Clock was supplied.
	ErrInvalidDependency = errors.New("trash: required dependency is nil")
	// ErrTrashItemNotFound indicates the requested trash entry does not exist.
	ErrTrashItemNotFound = errors.New("trash: item not found")
	// ErrRestoreTargetExists indicates originalPath already exists on disk.
	ErrRestoreTargetExists = errors.New("trash: original path already exists")
	// ErrReservedSystemPath indicates an attempt to soft-delete internal .braindump metadata.
	ErrReservedSystemPath = errors.New("trash: cannot soft-delete internal .braindump system path")
	// ErrCorruptTrashItem indicates the staged file in trash is missing or failed SHA-256 verification.
	ErrCorruptTrashItem = errors.New("trash: trashed file missing or corrupt")
)

// ReferenceCount reports incoming link counts from Events and Notes referencing a Note.
type ReferenceCount struct {
	Events int `json:"events"`
	Notes  int `json:"notes"`
}

// Total returns the combined count of incoming Event and Note references.
func (r ReferenceCount) Total() int {
	return r.Events + r.Notes
}

// WarningMessage formats a human-readable incoming-reference warning when Total() > 0.
func (r ReferenceCount) WarningMessage() string {
	if r.Total() == 0 {
		return ""
	}
	evtWord := "Events"
	if r.Events == 1 {
		evtWord = "Event"
	}
	noteWord := "Notes"
	if r.Notes == 1 {
		noteWord = "Note"
	}
	return fmt.Sprintf("Referenced by %d %s and %d %s", r.Events, evtWord, r.Notes, noteWord)
}

// ReferenceChecker queries incoming Event and Note references for targetPath prior to Note deletion.
type ReferenceChecker func(ctx context.Context, targetPath string) (ReferenceCount, error)

// TrashItem records metadata for a soft-deleted Note, Event, or Asset in .braindump/trash/.
type TrashItem struct {
	ID           string    `json:"id"`
	Seq          uint64    `json:"seq"`
	TrashPath    string    `json:"trashPath"`
	OriginalPath string    `json:"originalPath"`
	ItemKind     ItemKind  `json:"itemKind"`
	SHA256       string    `json:"sha256"`
	SizeBytes    int64     `json:"sizeBytes"`
	TrashedAt    time.Time `json:"trashedAt"`
	PurgeAfter   time.Time `json:"purgeAfter"`
}

// DeleteResult bundles the created TrashItem and any pre-delete incoming reference counts.
type DeleteResult struct {
	Item       TrashItem      `json:"item"`
	References ReferenceCount `json:"references"`
}

type trashIndex struct {
	Version int         `json:"version"`
	NextSeq uint64      `json:"nextSeq"`
	Items   []TrashItem `json:"items"`
}

// Service manages unified 7-day soft-deletion, restoration, and expiration under .braindump/trash/.
type Service struct {
	mu          sync.Mutex
	fs          ports.MindFS
	clock       ports.Clock
	refChecker  ReferenceChecker
	indexLoaded bool
	index       trashIndex
}

// NewService constructs a unified Trash Service with fail-fast dependency validation.
func NewService(fs ports.MindFS, clock ports.Clock, refChecker ReferenceChecker) (*Service, error) {
	if fs == nil || clock == nil {
		return nil, ErrInvalidDependency
	}
	return &Service{
		fs:         fs,
		clock:      clock,
		refChecker: refChecker,
	}, nil
}

func classifyMindPath(relPath string) (string, ItemKind, error) {
	clean, err := ports.NormalizeMindPath(relPath, ports.WriteScopeSystem, true)
	if err != nil {
		return "", "", err
	}
	if clean == ".braindump" || strings.HasPrefix(clean, ".braindump/") {
		return "", "", ErrReservedSystemPath
	}
	if clean == "events" || strings.HasPrefix(clean, "events/") {
		return clean, KindEvent, nil
	}
	if clean == "assets" || strings.HasPrefix(clean, "assets/") {
		return clean, KindAsset, nil
	}
	return clean, KindNote, nil
}

func kindSubdir(kind ItemKind) string {
	switch kind {
	case KindEvent:
		return "events"
	case KindAsset:
		return "assets"
	default:
		return "notes"
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// readerMindFS is implemented by MindFS adapters that can stream a file without loading it fully.
type readerMindFS interface {
	OpenReader(ctx context.Context, relPath string) (io.ReadCloser, error)
}

// hashFile returns the SHA-256 and size of relPath, streaming when the MindFS supports it so
// large binary assets are never held in memory.
func hashFile(ctx context.Context, fs ports.MindFS, relPath string) (string, int64, error) {
	if rfs, ok := fs.(readerMindFS); ok {
		rc, err := rfs.OpenReader(ctx, relPath)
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
	data, err := fs.ReadFile(ctx, relPath)
	if err != nil {
		return "", 0, err
	}
	return sha256Hex(data), int64(len(data)), nil
}

func (s *Service) ensureIndexLoadedLocked(ctx context.Context) error {
	if s.indexLoaded {
		return nil
	}
	raw, err := s.fs.ReadFile(ctx, indexPath)
	if err != nil {
		if errors.Is(err, ports.ErrFileNotFound) {
			s.index = trashIndex{Version: 1}
			s.indexLoaded = true
			return nil
		}
		return err
	}
	var idx trashIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		return fmt.Errorf("%w: invalid trash index json: %v", ErrCorruptTrashItem, err)
	}
	if idx.Version == 0 {
		idx.Version = 1
	}
	s.index = idx
	s.indexLoaded = true
	return nil
}

func (s *Service) saveIndexLocked(ctx context.Context) error {
	encoded, err := json.Marshal(s.index)
	if err != nil {
		return err
	}
	return s.fs.WriteFileAtomic(ctx, indexPath, encoded, ports.WriteScopeSystem)
}

// CheckReferences invokes the configured incoming-reference callback for Notes.
func (s *Service) CheckReferences(ctx context.Context, relPath string) (ReferenceCount, error) {
	clean, kind, err := classifyMindPath(relPath)
	if err != nil {
		return ReferenceCount{}, err
	}
	if kind != KindNote || s.refChecker == nil {
		return ReferenceCount{}, nil
	}
	return s.refChecker(ctx, clean)
}

// SoftDelete moves a Note, Event, or Asset into .braindump/trash/{notes,events,assets}/ for 7 days.
func (s *Service) SoftDelete(ctx context.Context, relPath string) (DeleteResult, error) {
	clean, kind, err := classifyMindPath(relPath)
	if err != nil {
		return DeleteResult{}, err
	}

	var refs ReferenceCount
	if kind == KindNote && s.refChecker != nil {
		refs, err = s.refChecker(ctx, clean)
		if err != nil {
			return DeleteResult{}, err
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureIndexLoadedLocked(ctx); err != nil {
		return DeleteResult{}, err
	}

	sha, size, err := hashFile(ctx, s.fs, clean)
	if err != nil {
		return DeleteResult{}, err
	}

	s.index.NextSeq++
	seq := s.index.NextSeq
	now := s.clock.Now().UTC()
	id := fmt.Sprintf("trash_%08d_%s", seq, sha[:10])
	baseName := path.Base(clean)
	trashPath := fmt.Sprintf("%s/%s/%s-%s", trashRoot, kindSubdir(kind), id, baseName)

	if err := s.fs.Rename(ctx, clean, trashPath, ports.WriteScopeSystem); err != nil {
		return DeleteResult{}, err
	}

	item := TrashItem{
		ID:           id,
		Seq:          seq,
		TrashPath:    trashPath,
		OriginalPath: clean,
		ItemKind:     kind,
		SHA256:       sha,
		SizeBytes:    size,
		TrashedAt:    now,
		PurgeAfter:   now.Add(DefaultRetention),
	}
	s.index.Items = append(s.index.Items, item)
	if err := s.saveIndexLocked(ctx); err != nil {
		return DeleteResult{}, err
	}

	return DeleteResult{
		Item:       item,
		References: refs,
	}, nil
}

// ListTrash returns all currently soft-deleted items ordered newest-first.
func (s *Service) ListTrash(ctx context.Context) ([]TrashItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureIndexLoadedLocked(ctx); err != nil {
		return nil, err
	}

	out := make([]TrashItem, len(s.index.Items))
	copy(out, s.index.Items)
	sort.Slice(out, func(i, j int) bool {
		if !out[i].TrashedAt.Equal(out[j].TrashedAt) {
			return out[i].TrashedAt.After(out[j].TrashedAt)
		}
		return out[i].Seq > out[j].Seq
	})
	return out, nil
}

// Restore moves a soft-deleted item back to its originalPath, using WriteScopeEventEngine
// when itemKind == "event".
func (s *Service) Restore(ctx context.Context, trashPathOrID string) (TrashItem, error) {
	key := strings.TrimSpace(trashPathOrID)
	if key == "" {
		return TrashItem{}, ErrTrashItemNotFound
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureIndexLoadedLocked(ctx); err != nil {
		return TrashItem{}, err
	}

	idx := -1
	for i, it := range s.index.Items {
		if it.TrashPath == key || it.ID == key {
			idx = i
			break
		}
	}
	if idx < 0 {
		return TrashItem{}, ErrTrashItemNotFound
	}

	item := s.index.Items[idx]

	// Fail fast if a new file already occupies originalPath to prevent silent data overwrite.
	if _, _, err := hashFile(ctx, s.fs, item.OriginalPath); err == nil {
		return TrashItem{}, ErrRestoreTargetExists
	} else if !errors.Is(err, ports.ErrFileNotFound) {
		return TrashItem{}, err
	}

	// Verify trashed file integrity prior to restoration.
	gotSHA, _, err := hashFile(ctx, s.fs, item.TrashPath)
	if err != nil {
		if errors.Is(err, ports.ErrFileNotFound) {
			return TrashItem{}, fmt.Errorf("%w: %s", ErrCorruptTrashItem, item.TrashPath)
		}
		return TrashItem{}, err
	}
	if gotSHA != item.SHA256 {
		return TrashItem{}, fmt.Errorf("%w: sha256 mismatch on %s", ErrCorruptTrashItem, item.TrashPath)
	}

	restoreScope := ports.WriteScopeUser
	if item.ItemKind == KindEvent {
		restoreScope = ports.WriteScopeEventEngine
	}

	if err := s.fs.Rename(ctx, item.TrashPath, item.OriginalPath, restoreScope); err != nil {
		return TrashItem{}, err
	}

	s.index.Items = append(s.index.Items[:idx], s.index.Items[idx+1:]...)
	if err := s.saveIndexLocked(ctx); err != nil {
		return TrashItem{}, err
	}
	return item, nil
}

// PurgeExpired permanently deletes items remaining in .braindump/trash/ past the 7-day window.
func (s *Service) PurgeExpired(ctx context.Context) (int, error) {
	now := s.clock.Now().UTC()

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureIndexLoadedLocked(ctx); err != nil {
		return 0, err
	}

	kept := make([]TrashItem, 0, len(s.index.Items))
	var expired []TrashItem
	for _, it := range s.index.Items {
		if !now.Before(it.PurgeAfter) {
			expired = append(expired, it)
		} else {
			kept = append(kept, it)
		}
	}
	if len(expired) == 0 {
		return 0, nil
	}

	for _, it := range expired {
		if err := s.fs.Remove(ctx, it.TrashPath, ports.WriteScopeSystem); err != nil && !errors.Is(err, ports.ErrFileNotFound) {
			return 0, err
		}
	}

	s.index.Items = kept
	if err := s.saveIndexLocked(ctx); err != nil {
		return 0, err
	}
	return len(expired), nil
}
