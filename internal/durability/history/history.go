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

	indexPath = ".braindump/history/index.json"
	blobsDir  = ".braindump/history/blobs"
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

// Service manages 30-day zstd-compressed local file version history inside .braindump/history/.
type Service struct {
	mu          sync.Mutex
	fs          ports.MindFS
	clock       ports.Clock
	encoder     *zstd.Encoder
	decoder     *zstd.Decoder
	indexLoaded bool
	index       historyIndex
	closeOnce   sync.Once
	closeErr    error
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
		fs:      fs,
		clock:   clock,
		encoder: enc,
		decoder: dec,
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

func (s *Service) ensureIndexLoadedLocked(ctx context.Context) error {
	if s.indexLoaded {
		return nil
	}
	raw, err := s.fs.ReadFile(ctx, indexPath)
	if err != nil {
		if errors.Is(err, ports.ErrFileNotFound) {
			s.index = historyIndex{Version: 1}
			s.indexLoaded = true
			return nil
		}
		return err
	}
	var idx historyIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		return fmt.Errorf("%w: invalid history index json: %v", ErrCorruptSnapshot, err)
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

func sortSnapshotsNewestFirst(snaps []Snapshot) {
	sort.Slice(snaps, func(i, j int) bool {
		if !snaps[i].CreatedAt.Equal(snaps[j].CreatedAt) {
			return snaps[i].CreatedAt.After(snaps[j].CreatedAt)
		}
		return snaps[i].Seq > snaps[j].Seq
	})
}

func (s *Service) latestForPathLocked(cleanRel string) (Snapshot, bool) {
	var found bool
	var latest Snapshot
	for _, snap := range s.index.Snapshots {
		if snap.Path != cleanRel {
			continue
		}
		if !found || snap.CreatedAt.After(latest.CreatedAt) || (snap.CreatedAt.Equal(latest.CreatedAt) && snap.Seq > latest.Seq) {
			latest = snap
			found = true
		}
	}
	return latest, found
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
	if err := s.ensureIndexLoadedLocked(ctx); err != nil {
		s.mu.Unlock()
		return Snapshot{}, false, err
	}
	if latest, ok := s.latestForPathLocked(cleanRel); ok && latest.SHA256 == contentSHA {
		s.mu.Unlock()
		return latest, false, nil
	}
	s.index.NextSeq++
	seq := s.index.NextSeq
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
	if latest, ok := s.latestForPathLocked(cleanRel); ok && latest.SHA256 == contentSHA {
		_ = s.fs.Remove(ctx, blobPath, ports.WriteScopeSystem)
		return latest, false, nil
	}

	s.index.Snapshots = append(s.index.Snapshots, snap)
	if err := s.saveIndexLocked(ctx); err != nil {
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

	if err := s.ensureIndexLoadedLocked(ctx); err != nil {
		return nil, err
	}

	var out []Snapshot
	for _, snap := range s.index.Snapshots {
		if snap.Path == cleanRel {
			out = append(out, snap)
		}
	}
	sortSnapshotsNewestFirst(out)
	return out, nil
}

// ReadSnapshot decompresses and verifies the SHA-256 integrity of snapshotID.
func (s *Service) ReadSnapshot(ctx context.Context, snapshotID string) ([]byte, Snapshot, error) {
	s.mu.Lock()
	if err := s.ensureIndexLoadedLocked(ctx); err != nil {
		s.mu.Unlock()
		return nil, Snapshot{}, err
	}

	var target Snapshot
	var found bool
	for _, snap := range s.index.Snapshots {
		if snap.ID == snapshotID {
			target = snap
			found = true
			break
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

	if err := s.ensureIndexLoadedLocked(ctx); err != nil {
		return 0, err
	}

	kept := make([]Snapshot, 0, len(s.index.Snapshots))
	var expired []Snapshot
	for _, snap := range s.index.Snapshots {
		if !now.Before(snap.PurgeAfter) {
			expired = append(expired, snap)
		} else {
			kept = append(kept, snap)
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

	s.index.Snapshots = kept
	if err := s.saveIndexLocked(ctx); err != nil {
		return 0, err
	}
	return len(expired), nil
}
