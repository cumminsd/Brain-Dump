package wal

import (
	"bytes"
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
)

var (
	// ErrInvalidDependency indicates a nil MindFS or Clock was supplied.
	ErrInvalidDependency = errors.New("wal: required dependency is nil")
	// ErrCorruptRecord indicates a WAL record or manifest failed integrity checks.
	ErrCorruptRecord = errors.New("wal: corrupt or truncated journal record")
	// ErrReservedSystemPath indicates an attempt to journal internal .braindump metadata.
	ErrReservedSystemPath = errors.New("wal: cannot journal internal .braindump system path")
)

const (
	manifestPath = ".braindump/wal/manifest.json"
	entriesDir   = ".braindump/wal/entries"
	corruptDir   = ".braindump/wal/corrupt"
	recordMagic  = "BDWAL1\n"
)

// Entry represents a verified uncommitted editor buffer stored in the WAL.
type Entry struct {
	RelPath   string    `json:"relPath"`
	SHA256    string    `json:"sha256"`
	SizeBytes int64     `json:"sizeBytes"`
	UpdatedAt time.Time `json:"updatedAt"`
	Content   []byte    `json:"-"`
}

// CorruptEntry describes a WAL entry that failed integrity verification during recovery.
type CorruptEntry struct {
	EntryPath string
	RelPath   string
	Err       error
}

// RecoveryReport summarizes startup WAL recovery results.
type RecoveryReport struct {
	Recovered []Entry
	Corrupted []CorruptEntry
}

type recordHeader struct {
	RelPath     string `json:"rel_path"`
	SHA256      string `json:"sha256"`
	SizeBytes   int64  `json:"size_bytes"`
	UpdatedAtNS int64  `json:"updated_at_ns"`
}

type walManifest struct {
	Version int               `json:"version"`
	Entries map[string]string `json:"entries"` // entryKey -> cleanRelPath
}

type pathLockEntry struct {
	mu   sync.Mutex
	refs int
}

// Journal manages crash-safe uncommitted buffer records under .braindump/wal/.
type Journal struct {
	mu             sync.Mutex
	fs             ports.MindFS
	clock          ports.Clock
	manifestLoaded bool
	active         map[string]string

	pathMu    sync.Mutex
	pathLocks map[string]*pathLockEntry
}

// NewJournal constructs a crash-recovery Journal with fail-fast dependency validation.
func NewJournal(fs ports.MindFS, clock ports.Clock) (*Journal, error) {
	if fs == nil || clock == nil {
		return nil, ErrInvalidDependency
	}
	return &Journal{
		fs:        fs,
		clock:     clock,
		active:    make(map[string]string),
		pathLocks: make(map[string]*pathLockEntry),
	}, nil
}

// lockPath acquires the per-key I/O lock and returns its release func, which evicts
// the entry once no goroutine holds or awaits it.
// Lock order: always acquire lockPath before j.mu.
func (j *Journal) lockPath(key string) func() {
	j.pathMu.Lock()
	lk, ok := j.pathLocks[key]
	if !ok {
		lk = &pathLockEntry{}
		j.pathLocks[key] = lk
	}
	lk.refs++
	j.pathMu.Unlock()

	lk.mu.Lock()
	return func() {
		lk.mu.Unlock()
		j.pathMu.Lock()
		lk.refs--
		if lk.refs == 0 {
			delete(j.pathLocks, key)
		}
		j.pathMu.Unlock()
	}
}

// EntryStoragePath returns the deterministic .braindump/wal/entries/<key>.wal path for relPath.
func EntryStoragePath(relPath string) string {
	clean, err := ports.NormalizeMindPath(relPath, ports.WriteScopeSystem, false)
	if err != nil {
		clean = strings.TrimSpace(relPath)
	}
	return entriesDir + "/" + entryKey(clean) + ".wal"
}

func entryKey(cleanRel string) string {
	sum := sha256.Sum256([]byte(cleanRel))
	return hex.EncodeToString(sum[:])
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func validateTargetRelPath(relPath string) (string, error) {
	clean, err := ports.NormalizeMindPath(relPath, ports.WriteScopeSystem, true)
	if err != nil {
		return "", err
	}
	if clean == ".braindump" || strings.HasPrefix(clean, ".braindump/") {
		return "", ErrReservedSystemPath
	}
	return clean, nil
}

func targetWriteScope(cleanRel string) ports.WriteScope {
	if cleanRel == "events" || strings.HasPrefix(cleanRel, "events/") {
		return ports.WriteScopeEventEngine
	}
	return ports.WriteScopeUser
}

func encodeRecord(relPath string, content []byte, contentSHA string, updatedAt time.Time) ([]byte, error) {
	hdr := recordHeader{
		RelPath:     relPath,
		SHA256:      contentSHA,
		SizeBytes:   int64(len(content)),
		UpdatedAtNS: updatedAt.UTC().UnixNano(),
	}
	hdrJSON, err := json.Marshal(hdr)
	if err != nil {
		return nil, err
	}
	hdrSHA := sha256Hex(hdrJSON)

	var buf bytes.Buffer
	buf.Grow(len(recordMagic) + len(hdrSHA) + 1 + len(hdrJSON) + 1 + len(content))
	buf.WriteString(recordMagic)
	buf.WriteString(hdrSHA)
	buf.WriteByte(' ')
	buf.Write(hdrJSON)
	buf.WriteByte('\n')
	buf.Write(content)
	return buf.Bytes(), nil
}

func decodeRecord(raw []byte) (Entry, error) {
	if !bytes.HasPrefix(raw, []byte(recordMagic)) {
		return Entry{}, fmt.Errorf("%w: missing magic header", ErrCorruptRecord)
	}
	rest := raw[len(recordMagic):]
	nlIdx := bytes.IndexByte(rest, '\n')
	if nlIdx < 0 {
		return Entry{}, fmt.Errorf("%w: missing header newline", ErrCorruptRecord)
	}
	headerLine := rest[:nlIdx]
	payload := rest[nlIdx+1:]

	spIdx := bytes.IndexByte(headerLine, ' ')
	if spIdx <= 0 {
		return Entry{}, fmt.Errorf("%w: malformed header checksum prefix", ErrCorruptRecord)
	}
	wantHdrSHA := string(headerLine[:spIdx])
	hdrJSON := headerLine[spIdx+1:]
	if sha256Hex(hdrJSON) != wantHdrSHA {
		return Entry{}, fmt.Errorf("%w: header sha256 mismatch", ErrCorruptRecord)
	}

	var hdr recordHeader
	if err := json.Unmarshal(hdrJSON, &hdr); err != nil {
		return Entry{}, fmt.Errorf("%w: invalid header json: %v", ErrCorruptRecord, err)
	}
	if hdr.SizeBytes < 0 || int64(len(payload)) != hdr.SizeBytes {
		return Entry{}, fmt.Errorf("%w: payload size %d != expected %d", ErrCorruptRecord, len(payload), hdr.SizeBytes)
	}
	gotContentSHA := sha256Hex(payload)
	if gotContentSHA != hdr.SHA256 {
		return Entry{}, fmt.Errorf("%w: content sha256 mismatch", ErrCorruptRecord)
	}

	cp := make([]byte, len(payload))
	copy(cp, payload)
	return Entry{
		RelPath:   hdr.RelPath,
		SHA256:    hdr.SHA256,
		SizeBytes: hdr.SizeBytes,
		UpdatedAt: time.Unix(0, hdr.UpdatedAtNS).UTC(),
		Content:   cp,
	}, nil
}

func (j *Journal) ensureManifestLoadedLocked(ctx context.Context) error {
	if j.manifestLoaded {
		return nil
	}
	raw, err := j.fs.ReadFile(ctx, manifestPath)
	if err != nil {
		if errors.Is(err, ports.ErrFileNotFound) {
			j.active = make(map[string]string)
			j.manifestLoaded = true
			return nil
		}
		return err
	}
	var m walManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("%w: corrupt wal manifest: %v", ErrCorruptRecord, err)
	}
	if m.Entries == nil {
		m.Entries = make(map[string]string)
	}
	j.active = m.Entries
	j.manifestLoaded = true
	return nil
}

func (j *Journal) saveManifestLocked(ctx context.Context) error {
	m := walManifest{
		Version: 1,
		Entries: j.active,
	}
	encoded, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return j.fs.WriteFileAtomic(ctx, manifestPath, encoded, ports.WriteScopeSystem)
}

// RecordBuffer writes or updates the uncommitted buffer record inside .braindump/wal/.
func (j *Journal) RecordBuffer(ctx context.Context, relPath string, content []byte) (Entry, error) {
	cleanRel, err := validateTargetRelPath(relPath)
	if err != nil {
		return Entry{}, err
	}

	now := j.clock.Now().UTC()
	contentSHA := sha256Hex(content)
	encoded, err := encodeRecord(cleanRel, content, contentSHA, now)
	if err != nil {
		return Entry{}, err
	}

	key := entryKey(cleanRel)
	entryPath := entriesDir + "/" + key + ".wal"

	unlock := j.lockPath(key)
	defer unlock()

	j.mu.Lock()
	err = j.ensureManifestLoadedLocked(ctx)
	j.mu.Unlock()
	if err != nil {
		return Entry{}, err
	}

	if err := j.fs.WriteFileAtomic(ctx, entryPath, encoded, ports.WriteScopeSystem); err != nil {
		return Entry{}, err
	}

	j.mu.Lock()
	if j.active[key] != cleanRel {
		j.active[key] = cleanRel
		if err := j.saveManifestLocked(ctx); err != nil {
			j.mu.Unlock()
			return Entry{}, err
		}
	}
	j.mu.Unlock()

	cp := make([]byte, len(content))
	copy(cp, content)
	return Entry{
		RelPath:   cleanRel,
		SHA256:    contentSHA,
		SizeBytes: int64(len(content)),
		UpdatedAt: now,
		Content:   cp,
	}, nil
}

// ReadEntry reads and verifies the active uncommitted WAL entry for relPath.
func (j *Journal) ReadEntry(ctx context.Context, relPath string) (Entry, error) {
	cleanRel, err := validateTargetRelPath(relPath)
	if err != nil {
		return Entry{}, err
	}
	key := entryKey(cleanRel)
	entryPath := entriesDir + "/" + key + ".wal"

	unlock := j.lockPath(key)
	defer unlock()

	raw, err := j.fs.ReadFile(ctx, entryPath)
	if err != nil {
		return Entry{}, err
	}
	entry, err := decodeRecord(raw)
	if err != nil {
		return Entry{}, err
	}
	if entry.RelPath != cleanRel {
		return Entry{}, fmt.Errorf("%w: entry path mismatch (%q != %q)", ErrCorruptRecord, entry.RelPath, cleanRel)
	}
	return entry, nil
}

// AckSaved clears the WAL entry for relPath if and only if its SHA-256 matches savedSHA256.
// If newer keystrokes were recorded after savedSHA256, the newer WAL entry is preserved.
func (j *Journal) AckSaved(ctx context.Context, relPath string, savedSHA256 string) (bool, error) {
	cleanRel, err := validateTargetRelPath(relPath)
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(savedSHA256) == "" {
		return false, nil
	}
	key := entryKey(cleanRel)
	entryPath := entriesDir + "/" + key + ".wal"

	unlock := j.lockPath(key)
	defer unlock()

	j.mu.Lock()
	err = j.ensureManifestLoadedLocked(ctx)
	j.mu.Unlock()
	if err != nil {
		return false, err
	}

	raw, err := j.fs.ReadFile(ctx, entryPath)
	if err != nil {
		if errors.Is(err, ports.ErrFileNotFound) {
			j.mu.Lock()
			if _, ok := j.active[key]; ok {
				delete(j.active, key)
				if saveErr := j.saveManifestLocked(ctx); saveErr != nil {
					j.mu.Unlock()
					return false, saveErr
				}
			}
			j.mu.Unlock()
			return false, nil
		}
		return false, err
	}

	entry, decErr := decodeRecord(raw)
	if decErr == nil && entry.SHA256 != savedSHA256 {
		// Newer uncommitted mutations exist in the WAL; retain them.
		return false, nil
	}

	if err := j.fs.Remove(ctx, entryPath, ports.WriteScopeSystem); err != nil && !errors.Is(err, ports.ErrFileNotFound) {
		return false, err
	}
	j.mu.Lock()
	if _, ok := j.active[key]; ok {
		delete(j.active, key)
		if err := j.saveManifestLocked(ctx); err != nil {
			j.mu.Unlock()
			return false, err
		}
	}
	j.mu.Unlock()
	return true, nil
}

// RecoverUncommitted verifies and replays all valid uncommitted WAL entries onto their target
// files on startup after an unexpected crash or power loss, isolating any corrupt records.
func (j *Journal) RecoverUncommitted(ctx context.Context) (RecoveryReport, error) {
	j.mu.Lock()
	j.manifestLoaded = false
	if err := j.ensureManifestLoadedLocked(ctx); err != nil {
		j.mu.Unlock()
		return RecoveryReport{}, err
	}
	if len(j.active) == 0 {
		j.mu.Unlock()
		return RecoveryReport{}, nil
	}

	keys := make([]string, 0, len(j.active))
	manifestRels := make(map[string]string, len(j.active))
	for k, v := range j.active {
		keys = append(keys, k)
		manifestRels[k] = v
	}
	j.mu.Unlock()

	sort.Strings(keys)

	var report RecoveryReport
	manifestChanged := false

	for _, key := range keys {
		manifestRel := manifestRels[key]
		entryPath := entriesDir + "/" + key + ".wal"

		unlock := j.lockPath(key)
		raw, err := j.fs.ReadFile(ctx, entryPath)
		if err != nil {
			unlock()
			if errors.Is(err, ports.ErrFileNotFound) {
				report.Corrupted = append(report.Corrupted, CorruptEntry{
					EntryPath: entryPath,
					RelPath:   manifestRel,
					Err:       fmt.Errorf("%w: missing wal record for %s", ErrCorruptRecord, manifestRel),
				})
				j.mu.Lock()
				delete(j.active, key)
				j.mu.Unlock()
				manifestChanged = true
				continue
			}
			return report, err
		}

		entry, decErr := decodeRecord(raw)
		if decErr != nil {
			report.Corrupted = append(report.Corrupted, CorruptEntry{
				EntryPath: entryPath,
				RelPath:   manifestRel,
				Err:       decErr,
			})
			_ = j.fs.Rename(ctx, entryPath, corruptDir+"/"+key+".wal", ports.WriteScopeSystem)
			unlock()
			j.mu.Lock()
			delete(j.active, key)
			j.mu.Unlock()
			manifestChanged = true
			continue
		}

		cleanRel, pathErr := validateTargetRelPath(entry.RelPath)
		if pathErr != nil || entryKey(cleanRel) != key {
			report.Corrupted = append(report.Corrupted, CorruptEntry{
				EntryPath: entryPath,
				RelPath:   manifestRel,
				Err:       fmt.Errorf("%w: invalid record path %q", ErrCorruptRecord, entry.RelPath),
			})
			_ = j.fs.Rename(ctx, entryPath, corruptDir+"/"+key+".wal", ports.WriteScopeSystem)
			unlock()
			j.mu.Lock()
			delete(j.active, key)
			j.mu.Unlock()
			manifestChanged = true
			continue
		}

		if err := j.fs.WriteFileAtomic(ctx, cleanRel, entry.Content, targetWriteScope(cleanRel)); err != nil {
			unlock()
			return report, err
		}
		if err := j.fs.Remove(ctx, entryPath, ports.WriteScopeSystem); err != nil && !errors.Is(err, ports.ErrFileNotFound) {
			unlock()
			return report, err
		}
		unlock()

		j.mu.Lock()
		delete(j.active, key)
		j.mu.Unlock()
		manifestChanged = true
		report.Recovered = append(report.Recovered, entry)
	}

	if manifestChanged {
		j.mu.Lock()
		err := j.saveManifestLocked(ctx)
		j.mu.Unlock()
		if err != nil {
			return report, err
		}
	}

	return report, nil
}
