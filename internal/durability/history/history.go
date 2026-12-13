package history

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/klauspost/compress/zstd"
)

const (
	// DefaultRetention is the 30-day retention window for local file snapshots.
	DefaultRetention = 30 * 24 * time.Hour

	// maxSnapshotBytes caps the decompressed size accepted by ReadSnapshot and the zstd decoder.
	maxSnapshotBytes = 64 << 20

	legacyIndexPath = ".braindump/history/index.json"
	metaPath        = ".braindump/history/meta.json"
	pathShardsDir   = ".braindump/history/paths"
	idShardsDir     = ".braindump/history/ids"
	blobsDir        = ".braindump/history/blobs"
)

var (
	// ErrInvalidDependency indicates a nil MindFS or Clock was supplied.
	ErrInvalidDependency = errors.New("history: required dependency is nil")
	// ErrSnapshotNotFound indicates a requested snapshot ID does not exist.
	ErrSnapshotNotFound = errors.New("history: snapshot not found")
	// ErrCorruptSnapshot indicates a zstd snapshot blob failed decompression or SHA-256 verification.
	ErrCorruptSnapshot = errors.New("history: corrupt or tampered snapshot")
	// ErrReservedSystemPath indicates an attempt to snapshot internal .braindump metadata.
	ErrReservedSystemPath = errors.New("history: cannot snapshot internal .braindump system path")
)

// Snapshot describes a deduplicated, zstd-compressed historical point-in-time file version.
type Snapshot struct {
	ID              string    `json:"id"`
	Seq             uint64    `json:"seq"`
	Path            string    `json:"path"`
	SHA256          string    `json:"sha256"`
	BlobPath        string    `json:"blobPath"`
	SizeBytes       int64     `json:"sizeBytes"`
	CompressedBytes int64     `json:"compressedBytes"`
	CreatedAt       time.Time `json:"createdAt"`
	PurgeAfter      time.Time `json:"purgeAfter"`
}

type historyIndex struct {
	Version   int        `json:"version"`
	NextSeq   uint64     `json:"nextSeq"`
	Snapshots []Snapshot `json:"snapshots"`
}

type historyMeta struct {
	Version int    `json:"version"`
	NextSeq uint64 `json:"nextSeq"`
}

type pathShard struct {
	Path      string     `json:"path"`
	Snapshots []Snapshot `json:"snapshots"`
}

// Service manages 30-day zstd-compressed local file version history inside .braindump/history/.
type Service struct {
	mu         sync.Mutex
	fs         ports.MindFS
	clock      ports.Clock
	encoder    *zstd.Encoder
	decoder    *zstd.Decoder
	metaLoaded bool
	meta       historyMeta
	byPath     map[string][]Snapshot
	byID       map[string]Snapshot
	idBuckets  map[string]map[string]string
	closeOnce  sync.Once
	closeErr   error
}

// Close releases the zstd encoder and decoder worker pools. It is idempotent.
func (s *Service) Close() error {
	s.closeOnce.Do(func() {
		s.closeErr = s.encoder.Close()
		s.decoder.Close()
	})
	return s.closeErr
}

// NewService constructs a local version history Service with fail-fast dependency validation.
func NewService(fs ports.MindFS, clock ports.Clock) (*Service, error) {
	if fs == nil || clock == nil {
		return nil, ErrInvalidDependency
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		return nil, fmt.Errorf("init zstd encoder: %w", err)
	}
	dec, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(0), zstd.WithDecoderMaxMemory(maxSnapshotBytes))
	if err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("init zstd decoder: %w", err)
	}
	return &Service{
		fs:        fs,
		clock:     clock,
		encoder:   enc,
		decoder:   dec,
		byPath:    make(map[string][]Snapshot),
		byID:      make(map[string]Snapshot),
		idBuckets: make(map[string]map[string]string),
	}, nil
}

func validateHistoryPath(relPath string) (string, error) {
	clean, err := ports.NormalizeMindPath(relPath, ports.WriteScopeSystem, true)
	if err != nil {
		return "", err
	}
	if clean == ".braindump" || strings.HasPrefix(clean, ".braindump/") {
		return "", ErrReservedSystemPath
	}
	return clean, nil
}

func restoreWriteScope(cleanRel string) ports.WriteScope {
	if cleanRel == "events" || strings.HasPrefix(cleanRel, "events/") {
		return ports.WriteScopeEventEngine
	}
	return ports.WriteScopeUser
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func pathShardFile(cleanRel string) string {
	return fmt.Sprintf("%s/%s.json", pathShardsDir, sha256Hex([]byte(cleanRel)))
}

func idBucketKey(snapID string) string {
	return sha256Hex([]byte(snapID))[:2]
}

func idBucketFile(bucket string) string {
	return fmt.Sprintf("%s/%s.json", idShardsDir, bucket)
}

func (s *Service) saveMetaLocked(ctx context.Context) error {
	encoded, err := json.Marshal(s.meta)
	if err != nil {
		return err
	}
	return s.fs.WriteFileAtomic(ctx, metaPath, encoded, ports.WriteScopeSystem)
}

func (s *Service) savePathShardLocked(ctx context.Context, cleanRel string) error {
	snaps := s.byPath[cleanRel]
	if len(snaps) == 0 {
		err := s.fs.Remove(ctx, pathShardFile(cleanRel), ports.WriteScopeSystem)
		if errors.Is(err, ports.ErrFileNotFound) {
			return nil
		}
		return err
	}
	encoded, err := json.Marshal(pathShard{Path: cleanRel, Snapshots: snaps})
	if err != nil {
		return err
	}
	return s.fs.WriteFileAtomic(ctx, pathShardFile(cleanRel), encoded, ports.WriteScopeSystem)
}

func (s *Service) loadIDBucketLocked(ctx context.Context, bucket string) (map[string]string, error) {
	if m, ok := s.idBuckets[bucket]; ok {
		return m, nil
	}
	raw, err := s.fs.ReadFile(ctx, idBucketFile(bucket))
	if err != nil {
		if errors.Is(err, ports.ErrFileNotFound) {
			m := make(map[string]string)
			s.idBuckets[bucket] = m
			return m, nil
		}
		return nil, err
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("%w: invalid id bucket json: %v", ErrCorruptSnapshot, err)
	}
	if m == nil {
		m = make(map[string]string)
	}
	s.idBuckets[bucket] = m
	return m, nil
}

func (s *Service) saveIDBucketLocked(ctx context.Context, bucket string) error {
	m := s.idBuckets[bucket]
	if len(m) == 0 {
		err := s.fs.Remove(ctx, idBucketFile(bucket), ports.WriteScopeSystem)
		if errors.Is(err, ports.ErrFileNotFound) {
			return nil
		}
		return err
	}
	encoded, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return s.fs.WriteFileAtomic(ctx, idBucketFile(bucket), encoded, ports.WriteScopeSystem)
}

func (s *Service) loadPathShardLocked(ctx context.Context, cleanRel string) ([]Snapshot, error) {
	if snaps, ok := s.byPath[cleanRel]; ok {
		return snaps, nil
	}
	raw, err := s.fs.ReadFile(ctx, pathShardFile(cleanRel))
	if err != nil {
		if errors.Is(err, ports.ErrFileNotFound) {
			s.byPath[cleanRel] = nil
			return nil, nil
		}
		return nil, err
	}
	var shard pathShard
	if err := json.Unmarshal(raw, &shard); err != nil {
		return nil, fmt.Errorf("%w: invalid path shard json: %v", ErrCorruptSnapshot, err)
	}
	s.byPath[cleanRel] = shard.Snapshots
	for _, snap := range shard.Snapshots {
		s.byID[snap.ID] = snap
	}
	return shard.Snapshots, nil
}

func (s *Service) ensureMetaLoadedLocked(ctx context.Context) error {
	if s.metaLoaded {
		return nil
	}
	raw, err := s.fs.ReadFile(ctx, metaPath)
	if err == nil {
		var m historyMeta
		if err := json.Unmarshal(raw, &m); err != nil {
			return fmt.Errorf("%w: invalid history meta json: %v", ErrCorruptSnapshot, err)
		}
		if m.Version == 0 {
			m.Version = 2
		}
		s.meta = m
		s.metaLoaded = true
		return nil
	}
	if !errors.Is(err, ports.ErrFileNotFound) {
		return err
	}

	// Check for legacy flat index.json and migrate once.
	legacyRaw, legErr := s.fs.ReadFile(ctx, legacyIndexPath)
	if legErr == nil {
		var idx historyIndex
		if err := json.Unmarshal(legacyRaw, &idx); err != nil {
			return fmt.Errorf("%w: invalid legacy history index json: %v", ErrCorruptSnapshot, err)
		}
		s.meta = historyMeta{Version: 2, NextSeq: idx.NextSeq}
		touchedPaths := make(map[string]struct{})
		touchedBuckets := make(map[string]struct{})
		for _, snap := range idx.Snapshots {
			s.byPath[snap.Path] = append(s.byPath[snap.Path], snap)
			s.byID[snap.ID] = snap
			touchedPaths[snap.Path] = struct{}{}
			bucket := idBucketKey(snap.ID)
			m, err := s.loadIDBucketLocked(ctx, bucket)
			if err != nil {
				return err
			}
			m[snap.ID] = snap.Path
			touchedBuckets[bucket] = struct{}{}
		}
		for p := range touchedPaths {
			if err := s.savePathShardLocked(ctx, p); err != nil {
				return err
			}
		}
		for b := range touchedBuckets {
			if err := s.saveIDBucketLocked(ctx, b); err != nil {
				return err
			}
		}
		if err := s.saveMetaLocked(ctx); err != nil {
			return err
		}
		_ = s.fs.Remove(ctx, legacyIndexPath, ports.WriteScopeSystem)
		s.metaLoaded = true
		return nil
	}
	if !errors.Is(legErr, ports.ErrFileNotFound) {
		return legErr
	}

	s.meta = historyMeta{Version: 2}
	s.metaLoaded = true
	return nil
}

func sortSnapshotsNewestFirst(snaps []Snapshot) {
	sort.Slice(snaps, func(i, j int) bool {
		if !snaps[i].CreatedAt.Equal(snaps[j].CreatedAt) {
			return snaps[i].CreatedAt.After(snaps[j].CreatedAt)
		}
		return snaps[i].Seq > snaps[j].Seq
	})
}

func (s *Service) latestForPathLocked(ctx context.Context, cleanRel string) (Snapshot, bool, error) {
	snaps, err := s.loadPathShardLocked(ctx, cleanRel)
	if err != nil {
		return Snapshot{}, false, err
	}
	var found bool
	var latest Snapshot
	for _, snap := range snaps {
		if !found || snap.CreatedAt.After(latest.CreatedAt) || (snap.CreatedAt.Equal(latest.CreatedAt) && snap.Seq > latest.Seq) {
			latest = snap
			found = true
		}
	}
	return latest, found, nil
}

// CaptureSnapshot captures a zstd-compressed point-in-time snapshot unless the SHA-256
// matches the latest snapshot for relPath.
func (s *Service) CaptureSnapshot(ctx context.Context, relPath string, content []byte) (Snapshot, bool, error) {
	cleanRel, err := validateHistoryPath(relPath)
	if err != nil {
		return Snapshot{}, false, err
	}

	contentSHA := sha256Hex(content)

	s.mu.Lock()
	if err := s.ensureMetaLoadedLocked(ctx); err != nil {
		s.mu.Unlock()
		return Snapshot{}, false, err
	}
	latest, ok, err := s.latestForPathLocked(ctx, cleanRel)
	if err != nil {
		s.mu.Unlock()
		return Snapshot{}, false, err
	}
	if ok && latest.SHA256 == contentSHA {
		s.mu.Unlock()
		return latest, false, nil
	}
	s.meta.NextSeq++
	seq := s.meta.NextSeq
	now := s.clock.Now().UTC()
	s.mu.Unlock()

	compressed := s.encoder.EncodeAll(content, make([]byte, 0, len(content)/2+32))
	snapID := fmt.Sprintf("snap_%08d_%s", seq, contentSHA[:12])
	blobPath := fmt.Sprintf("%s/%s.zst", blobsDir, snapID)

	if err := s.fs.WriteFileAtomic(ctx, blobPath, compressed, ports.WriteScopeSystem); err != nil {
		return Snapshot{}, false, err
	}

	snap := Snapshot{
		ID:              snapID,
		Seq:             seq,
		Path:            cleanRel,
		SHA256:          contentSHA,
		BlobPath:        blobPath,
		SizeBytes:       int64(len(content)),
		CompressedBytes: int64(len(compressed)),
		CreatedAt:       now,
		PurgeAfter:      now.Add(DefaultRetention),
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	// Re-check deduplication in case a concurrent CaptureSnapshot for the same file raced.
	if latest, ok, err := s.latestForPathLocked(ctx, cleanRel); err != nil {
		return Snapshot{}, false, err
	} else if ok && latest.SHA256 == contentSHA {
		_ = s.fs.Remove(ctx, blobPath, ports.WriteScopeSystem)
		return latest, false, nil
	}

	s.byPath[cleanRel] = append(s.byPath[cleanRel], snap)
	s.byID[snap.ID] = snap

	if err := s.savePathShardLocked(ctx, cleanRel); err != nil {
		return Snapshot{}, false, err
	}
	bucket := idBucketKey(snap.ID)
	m, err := s.loadIDBucketLocked(ctx, bucket)
	if err != nil {
		return Snapshot{}, false, err
	}
	m[snap.ID] = cleanRel
	if err := s.saveIDBucketLocked(ctx, bucket); err != nil {
		return Snapshot{}, false, err
	}
	if err := s.saveMetaLocked(ctx); err != nil {
		return Snapshot{}, false, err
	}
	return snap, true, nil
}

// ListSnapshots returns all snapshots for relPath ordered newest-first.
func (s *Service) ListSnapshots(ctx context.Context, relPath string) ([]Snapshot, error) {
	cleanRel, err := validateHistoryPath(relPath)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureMetaLoadedLocked(ctx); err != nil {
		return nil, err
	}

	snaps, err := s.loadPathShardLocked(ctx, cleanRel)
	if err != nil {
		return nil, err
	}
	out := make([]Snapshot, len(snaps))
	copy(out, snaps)
	sortSnapshotsNewestFirst(out)
	return out, nil
}

// ReadSnapshot decompresses and verifies the SHA-256 integrity of snapshotID.
func (s *Service) ReadSnapshot(ctx context.Context, snapshotID string) ([]byte, Snapshot, error) {
	s.mu.Lock()
	if err := s.ensureMetaLoadedLocked(ctx); err != nil {
		s.mu.Unlock()
		return nil, Snapshot{}, err
	}

	target, found := s.byID[snapshotID]
	if !found {
		bucket := idBucketKey(snapshotID)
		m, err := s.loadIDBucketLocked(ctx, bucket)
		if err != nil {
			s.mu.Unlock()
			return nil, Snapshot{}, err
		}
		if cleanRel, ok := m[snapshotID]; ok {
			if _, err := s.loadPathShardLocked(ctx, cleanRel); err != nil {
				s.mu.Unlock()
				return nil, Snapshot{}, err
			}
			target, found = s.byID[snapshotID]
		}
	}
	s.mu.Unlock()

	if !found {
		return nil, Snapshot{}, ErrSnapshotNotFound
	}

	if target.SizeBytes < 0 || target.SizeBytes > maxSnapshotBytes {
		return nil, Snapshot{}, fmt.Errorf("%w: snapshot %s declares invalid size %d", ErrCorruptSnapshot, snapshotID, target.SizeBytes)
	}

	compressed, err := s.fs.ReadFile(ctx, target.BlobPath)
	if err != nil {
		if errors.Is(err, ports.ErrFileNotFound) {
			return nil, Snapshot{}, fmt.Errorf("%w: missing blob %s", ErrCorruptSnapshot, target.BlobPath)
		}
		return nil, Snapshot{}, err
	}

	decompressed, err := s.decoder.DecodeAll(compressed, make([]byte, 0, target.SizeBytes))
	if err != nil {
		return nil, Snapshot{}, fmt.Errorf("%w: zstd decode failed: %v", ErrCorruptSnapshot, err)
	}
	if int64(len(decompressed)) != target.SizeBytes || sha256Hex(decompressed) != target.SHA256 {
		return nil, Snapshot{}, fmt.Errorf("%w: sha256 mismatch on snapshot %s", ErrCorruptSnapshot, snapshotID)
	}
	return decompressed, target, nil
}

// DiffSnapshot produces a structured and unified line-by-line diff between snapshotID and currentContent.
func (s *Service) DiffSnapshot(ctx context.Context, snapshotID string, currentContent []byte) (DiffResult, error) {
	oldContent, snap, err := s.ReadSnapshot(ctx, snapshotID)
	if err != nil {
		return DiffResult{}, err
	}
	return computeLineDiff(snap.ID, snap.Path, oldContent, currentContent), nil
}

// RestoreSnapshot decompresses, verifies, and atomically writes snapshotID back to its Mind path.
func (s *Service) RestoreSnapshot(ctx context.Context, snapshotID string) (Snapshot, []byte, error) {
	content, snap, err := s.ReadSnapshot(ctx, snapshotID)
	if err != nil {
		return Snapshot{}, nil, err
	}
	if err := s.fs.WriteFileAtomic(ctx, snap.Path, content, restoreWriteScope(snap.Path)); err != nil {
		return Snapshot{}, nil, err
	}
	return snap, content, nil
}

// PurgeExpired removes all snapshots whose 30-day retention window has elapsed according to Clock.
func (s *Service) PurgeExpired(ctx context.Context) (int, error) {
	now := s.clock.Now().UTC()

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureMetaLoadedLocked(ctx); err != nil {
		return 0, err
	}

	// Ensure all on-disk path shards are loaded before sweeping for expired snapshots.
	entries, err := s.fs.ListFiles(ctx)
	if err != nil {
		return 0, err
	}
	prefix := pathShardsDir + "/"
	for _, entry := range entries {
		if !strings.HasPrefix(entry.RelPath, prefix) || !strings.HasSuffix(entry.RelPath, ".json") {
			continue
		}
		raw, err := s.fs.ReadFile(ctx, entry.RelPath)
		if err != nil {
			if errors.Is(err, ports.ErrFileNotFound) {
				continue
			}
			return 0, err
		}
		var shard pathShard
		if err := json.Unmarshal(raw, &shard); err != nil {
			return 0, fmt.Errorf("%w: invalid path shard json: %v", ErrCorruptSnapshot, err)
		}
		if _, loaded := s.byPath[shard.Path]; !loaded {
			s.byPath[shard.Path] = shard.Snapshots
			for _, snap := range shard.Snapshots {
				s.byID[snap.ID] = snap
			}
		}
	}

	var expired []Snapshot
	touchedPaths := make(map[string][]Snapshot)
	for cleanRel, snaps := range s.byPath {
		var kept []Snapshot
		var pathChanged bool
		for _, snap := range snaps {
			if !now.Before(snap.PurgeAfter) {
				expired = append(expired, snap)
				pathChanged = true
			} else {
				kept = append(kept, snap)
			}
		}
		if pathChanged {
			touchedPaths[cleanRel] = kept
		}
	}
	if len(expired) == 0 {
		return 0, nil
	}

	for _, snap := range expired {
		if err := s.fs.Remove(ctx, snap.BlobPath, ports.WriteScopeSystem); err != nil && !errors.Is(err, ports.ErrFileNotFound) {
			return 0, err
		}
	}

	touchedBuckets := make(map[string]struct{})
	for _, snap := range expired {
		delete(s.byID, snap.ID)
		bucket := idBucketKey(snap.ID)
		m, err := s.loadIDBucketLocked(ctx, bucket)
		if err != nil {
			if !errors.Is(err, ports.ErrFileNotFound) {
				return 0, err
			}
			continue
		}
		delete(m, snap.ID)
		touchedBuckets[bucket] = struct{}{}
	}
	for cleanRel, kept := range touchedPaths {
		s.byPath[cleanRel] = kept
		if err := s.savePathShardLocked(ctx, cleanRel); err != nil {
			return 0, err
		}
	}
	for bucket := range touchedBuckets {
		if err := s.saveIDBucketLocked(ctx, bucket); err != nil {
			return 0, err
		}
	}
	return len(expired), nil
}
