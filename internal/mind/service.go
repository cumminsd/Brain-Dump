package mind

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/darin/braindump/internal/ports"
)

const (
	CurrentFormatVersion = 1
	ManifestRelPath      = ".braindump/mind.json"

	TopicMindCreated  = "mind.created"
	TopicMindOpened   = "mind.opened"
	TopicMindSwitched = "mind.switched"
)

var (
	ErrMindAlreadyExists  = errors.New("mind already initialized at target directory")
	ErrMindNotInitialized = errors.New("directory is not an initialized Mind (.braindump/mind.json missing)")
	ErrInvalidManifest    = errors.New("invalid Mind manifest")
	ErrMindNotFound       = errors.New("requested Mind not found in registry")
)

var canonicalMindDirs = []string{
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

// CanonicalMindDirs returns the canonical directory structure scaffolded inside every Mind.
func CanonicalMindDirs() []string {
	cp := make([]string, len(canonicalMindDirs))
	copy(cp, canonicalMindDirs)
	return cp
}

// ValidationError describes a fail-fast Mind configuration or manifest violation.
type ValidationError struct {
	Field  string
	Reason string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("mind validation error [%s]: %s", e.Field, e.Reason)
}

func (e *ValidationError) Unwrap() error {
	return ErrInvalidManifest
}

type PropertyType string

const (
	PropertySelect      PropertyType = "select"
	PropertyMultiSelect PropertyType = "multi-select"
	PropertyDate        PropertyType = "date"
	PropertyText        PropertyType = "text"
)

type PropertyOption struct {
	Value string `json:"value"`
	Color string `json:"color,omitempty"`
}

type TodoPropertyDef struct {
	Key     string           `json:"key"`
	Type    PropertyType     `json:"type"`
	Options []PropertyOption `json:"options,omitempty"`
}

type SyncProvider string

const (
	SyncProviderS3    SyncProvider = "s3"
	SyncProviderGCS   SyncProvider = "gcs"
	SyncProviderAzure SyncProvider = "azure"
	SyncProviderGit   SyncProvider = "git"
)

type SyncConfig struct {
	Enabled     bool         `json:"enabled"`
	Provider    SyncProvider `json:"provider,omitempty"`
	Target      string       `json:"target,omitempty"`
	E2EEEnabled bool         `json:"e2eeEnabled,omitempty"`
	E2EEKeyID   string       `json:"e2eeKeyId,omitempty"`
}

// Manifest represents the persisted .braindump/mind.json metadata file.
type Manifest struct {
	MindID         string            `json:"mindId"`
	Name           string            `json:"name"`
	FormatVersion  int               `json:"formatVersion"`
	CreatedAt      string            `json:"createdAt,omitempty"`
	TodoProperties []TodoPropertyDef `json:"todoProperties,omitempty"`
	Sync           *SyncConfig       `json:"sync,omitempty"`
}

// Validate enforces fail-fast schema invariants without silent defaults or fallbacks.
func (m Manifest) Validate() error {
	if strings.TrimSpace(m.MindID) == "" {
		return &ValidationError{Field: "mindId", Reason: "required field is empty"}
	}
	if strings.TrimSpace(m.Name) == "" {
		return &ValidationError{Field: "name", Reason: "required field is empty"}
	}
	if m.FormatVersion != CurrentFormatVersion {
		return &ValidationError{
			Field:  "formatVersion",
			Reason: fmt.Sprintf("unsupported formatVersion %d (expected %d)", m.FormatVersion, CurrentFormatVersion),
		}
	}

	seenKeys := make(map[string]bool, len(m.TodoProperties))
	for i, prop := range m.TodoProperties {
		key := strings.TrimSpace(prop.Key)
		if key == "" {
			return &ValidationError{
				Field:  fmt.Sprintf("todoProperties[%d].key", i),
				Reason: "property key must not be empty",
			}
		}
		lowerKey := strings.ToLower(key)
		if seenKeys[lowerKey] {
			return &ValidationError{
				Field:  fmt.Sprintf("todoProperties[%d].key", i),
				Reason: fmt.Sprintf("duplicate property key %q", key),
			}
		}
		seenKeys[lowerKey] = true

		switch prop.Type {
		case PropertySelect, PropertyMultiSelect, PropertyDate, PropertyText:
		default:
			return &ValidationError{
				Field:  fmt.Sprintf("todoProperties[%d].type", i),
				Reason: fmt.Sprintf("unsupported property type %q", prop.Type),
			}
		}

		for j, opt := range prop.Options {
			if strings.TrimSpace(opt.Value) == "" {
				return &ValidationError{
					Field:  fmt.Sprintf("todoProperties[%d].options[%d].value", i, j),
					Reason: "option value must not be empty",
				}
			}
		}
	}

	if m.Sync != nil {
		if m.Sync.Enabled {
			switch m.Sync.Provider {
			case SyncProviderS3, SyncProviderGCS, SyncProviderAzure, SyncProviderGit:
			default:
				return &ValidationError{
					Field:  "sync.provider",
					Reason: fmt.Sprintf("unsupported or missing sync provider %q", m.Sync.Provider),
				}
			}
			if strings.TrimSpace(m.Sync.Target) == "" {
				return &ValidationError{
					Field:  "sync.target",
					Reason: "required when sync is enabled",
				}
			}
		}
		if m.Sync.E2EEEnabled && strings.TrimSpace(m.Sync.E2EEKeyID) == "" {
			return &ValidationError{
				Field:  "sync.e2eeKeyId",
				Reason: "required when E2EE is enabled",
			}
		}
	}

	return nil
}

func decodeManifestStrict(raw []byte) (Manifest, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()

	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, &ValidationError{Field: "mind.json", Reason: err.Error()}
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return Manifest{}, &ValidationError{Field: "mind.json", Reason: "unexpected trailing JSON content"}
	}
	if err := m.Validate(); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

type Mind struct {
	Manifest Manifest
	RootDir  string
	FS       ports.MindFS
}

type MindSummary struct {
	MindID  string `json:"mindId"`
	Name    string `json:"name"`
	RootDir string `json:"rootDir"`
	Active  bool   `json:"active"`
}

type MindLifecycleEvent struct {
	PreviousMindID string `json:"previousMindId,omitempty"`
	MindID         string `json:"mindId"`
	Name           string `json:"name"`
	RootDir        string `json:"rootDir"`
	OccurredAt     string `json:"occurredAt"`
}

type CreateMindRequest struct {
	RootDir        string
	MindID         string
	Name           string
	TodoProperties []TodoPropertyDef
	Sync           *SyncConfig
}

type RegistryEntry struct {
	MindID  string `json:"mindId"`
	Name    string `json:"name"`
	RootDir string `json:"rootDir"`
}

type RegistrySnapshot struct {
	ActiveRootDir string          `json:"activeRootDir,omitempty"`
	MindsDir      string          `json:"mindsDir,omitempty"`
	Minds         []RegistryEntry `json:"minds,omitempty"`
}

// DirScaffolder abstracts Mind directory creation and discovery for pure DI testing.
type DirScaffolder interface {
	EnsureDirs(rootDir string, relDirs []string) error
	ListSubdirs(parentDir string) ([]string, error)
}

// RegistryStore persists known Mind locations and the active Mind pointer.
type RegistryStore interface {
	Load(ctx context.Context) (RegistrySnapshot, error)
	Save(ctx context.Context, snap RegistrySnapshot) error
}

type Dependencies struct {
	Clock           ports.Clock
	EventBus        ports.WindowEventBus
	SecretStore     ports.SecretStore
	MindFSFactory   ports.MindFSFactory
	Scaffolder      DirScaffolder
	Registry        RegistryStore
	DefaultMindsDir string
}

func (d Dependencies) validate() error {
	if d.Clock == nil {
		return errors.New("Clock dependency is required")
	}
	if d.EventBus == nil {
		return errors.New("EventBus dependency is required")
	}
	if d.SecretStore == nil {
		return errors.New("SecretStore dependency is required")
	}
	if d.MindFSFactory == nil {
		return errors.New("MindFSFactory dependency is required")
	}
	if d.Scaffolder == nil {
		return errors.New("Scaffolder dependency is required")
	}
	if d.Registry == nil {
		return errors.New("Registry dependency is required")
	}
	if strings.TrimSpace(d.DefaultMindsDir) == "" {
		return errors.New("DefaultMindsDir must not be empty")
	}
	return nil
}

// Service manages Mind initialization, validation, discovery, and active switching.
type Service struct {
	deps   Dependencies
	mu     sync.RWMutex
	active *Mind
}

func NewService(deps Dependencies) (*Service, error) {
	if err := deps.validate(); err != nil {
		return nil, fmt.Errorf("invalid Mind service dependencies: %w", err)
	}
	return &Service{deps: deps}, nil
}

func cleanRootDir(rootDir string) (string, error) {
	trimmed := strings.TrimSpace(rootDir)
	if trimmed == "" {
		return "", &ValidationError{Field: "rootDir", Reason: "Mind root directory must not be empty"}
	}
	return filepath.Clean(trimmed), nil
}

func generateMindID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate mindId: %w", err)
	}
	return "mind_" + hex.EncodeToString(b[:]), nil
}

func (s *Service) verifySecrets(ctx context.Context, m Manifest) error {
	if m.Sync != nil && m.Sync.E2EEEnabled {
		if _, err := s.deps.SecretStore.GetSecret(ctx, m.Sync.E2EEKeyID); err != nil {
			return fmt.Errorf("verify Mind E2EE key %q: %w", m.Sync.E2EEKeyID, err)
		}
	}
	return nil
}

// upsertRegistry performs a registry Load→modify→Save cycle. The caller must hold s.mu for
// writing so concurrent Mind operations cannot lose each other's updates.
func (s *Service) upsertRegistry(ctx context.Context, entry RegistryEntry, setActive bool) error {
	snap, err := s.deps.Registry.Load(ctx)
	if err != nil {
		return err
	}
	updated := false
	for i := range snap.Minds {
		if snap.Minds[i].RootDir == entry.RootDir || snap.Minds[i].MindID == entry.MindID {
			snap.Minds[i] = entry
			updated = true
			break
		}
	}
	if !updated {
		snap.Minds = append(snap.Minds, entry)
	}
	if setActive {
		snap.ActiveRootDir = entry.RootDir
	}
	return s.deps.Registry.Save(ctx, snap)
}

func (s *Service) CreateMind(ctx context.Context, req CreateMindRequest) (*Mind, error) {
	rootDir, err := cleanRootDir(req.RootDir)
	if err != nil {
		return nil, err
	}

	mindFS, err := s.deps.MindFSFactory(rootDir)
	if err != nil {
		return nil, fmt.Errorf("create MindFS: %w", err)
	}

	if _, readErr := mindFS.ReadFile(ctx, ManifestRelPath); readErr == nil {
		return nil, ErrMindAlreadyExists
	} else if !errors.Is(readErr, ports.ErrFileNotFound) {
		return nil, fmt.Errorf("probe existing manifest: %w", readErr)
	}

	mindID := strings.TrimSpace(req.MindID)
	if mindID == "" {
		mindID, err = generateMindID()
		if err != nil {
			return nil, err
		}
	}

	manifest := Manifest{
		MindID:         mindID,
		Name:           strings.TrimSpace(req.Name),
		FormatVersion:  CurrentFormatVersion,
		CreatedAt:      s.deps.Clock.Now().UTC().Format(time.RFC3339),
		TodoProperties: req.TodoProperties,
		Sync:           req.Sync,
	}
	if err := manifest.Validate(); err != nil {
		return nil, err
	}
	if err := s.verifySecrets(ctx, manifest); err != nil {
		return nil, err
	}

	if err := s.deps.Scaffolder.EnsureDirs(rootDir, CanonicalMindDirs()); err != nil {
		return nil, fmt.Errorf("scaffold canonical Mind directories: %w", err)
	}

	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal manifest: %w", err)
	}
	encoded = append(encoded, '\n')

	if err := mindFS.WriteFileAtomic(ctx, ManifestRelPath, encoded, ports.WriteScopeSystem); err != nil {
		return nil, fmt.Errorf("persist %s: %w", ManifestRelPath, err)
	}

	s.mu.Lock()
	regErr := s.upsertRegistry(ctx, RegistryEntry{
		MindID:  manifest.MindID,
		Name:    manifest.Name,
		RootDir: rootDir,
	}, false)
	s.mu.Unlock()
	if regErr != nil {
		return nil, fmt.Errorf("register Mind: %w", regErr)
	}

	created := &Mind{
		Manifest: manifest,
		RootDir:  rootDir,
		FS:       mindFS,
	}

	s.deps.EventBus.Emit(TopicMindCreated, MindLifecycleEvent{
		MindID:     manifest.MindID,
		Name:       manifest.Name,
		RootDir:    rootDir,
		OccurredAt: s.deps.Clock.Now().UTC().Format(time.RFC3339),
	})

	return created, nil
}

func (s *Service) loadExistingMind(ctx context.Context, rootDir string) (*Mind, error) {
	cleanRoot, err := cleanRootDir(rootDir)
	if err != nil {
		return nil, err
	}

	mindFS, err := s.deps.MindFSFactory(cleanRoot)
	if err != nil {
		return nil, fmt.Errorf("open MindFS: %w", err)
	}

	raw, err := mindFS.ReadFile(ctx, ManifestRelPath)
	if err != nil {
		if errors.Is(err, ports.ErrFileNotFound) {
			return nil, ErrMindNotInitialized
		}
		return nil, fmt.Errorf("read %s: %w", ManifestRelPath, err)
	}

	manifest, err := decodeManifestStrict(raw)
	if err != nil {
		return nil, err
	}
	if err := s.verifySecrets(ctx, manifest); err != nil {
		return nil, err
	}
	if err := s.deps.Scaffolder.EnsureDirs(cleanRoot, CanonicalMindDirs()); err != nil {
		return nil, fmt.Errorf("ensure canonical Mind directories: %w", err)
	}

	return &Mind{
		Manifest: manifest,
		RootDir:  cleanRoot,
		FS:       mindFS,
	}, nil
}

func (s *Service) OpenMind(ctx context.Context, rootDir string) (*Mind, error) {
	loaded, err := s.loadExistingMind(ctx, rootDir)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	if err := s.upsertRegistry(ctx, RegistryEntry{
		MindID:  loaded.Manifest.MindID,
		Name:    loaded.Manifest.Name,
		RootDir: loaded.RootDir,
	}, true); err != nil {
		s.mu.Unlock()
		return nil, fmt.Errorf("save active Mind in registry: %w", err)
	}
	s.active = loaded
	s.mu.Unlock()

	s.deps.EventBus.Emit(TopicMindOpened, MindLifecycleEvent{
		MindID:     loaded.Manifest.MindID,
		Name:       loaded.Manifest.Name,
		RootDir:    loaded.RootDir,
		OccurredAt: s.deps.Clock.Now().UTC().Format(time.RFC3339),
	})

	return loaded, nil
}

func (s *Service) SwitchMind(ctx context.Context, rootDir string) (*Mind, error) {
	loaded, err := s.loadExistingMind(ctx, rootDir)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	if err := s.upsertRegistry(ctx, RegistryEntry{
		MindID:  loaded.Manifest.MindID,
		Name:    loaded.Manifest.Name,
		RootDir: loaded.RootDir,
	}, true); err != nil {
		s.mu.Unlock()
		return nil, fmt.Errorf("persist switched Mind: %w", err)
	}
	var prevID string
	if s.active != nil {
		prevID = s.active.Manifest.MindID
	}
	s.active = loaded
	s.mu.Unlock()

	s.deps.EventBus.Emit(TopicMindSwitched, MindLifecycleEvent{
		PreviousMindID: prevID,
		MindID:         loaded.Manifest.MindID,
		Name:           loaded.Manifest.Name,
		RootDir:        loaded.RootDir,
		OccurredAt:     s.deps.Clock.Now().UTC().Format(time.RFC3339),
	})

	return loaded, nil
}

func (s *Service) SwitchMindByID(ctx context.Context, mindID string) (*Mind, error) {
	targetID := strings.TrimSpace(mindID)
	if targetID == "" {
		return nil, ErrMindNotFound
	}
	summaries, err := s.ListMinds(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range summaries {
		if m.MindID == targetID {
			return s.SwitchMind(ctx, m.RootDir)
		}
	}
	return nil, ErrMindNotFound
}

func (s *Service) ListMinds(ctx context.Context) ([]MindSummary, error) {
	s.mu.Lock()
	snap, err := s.deps.Registry.Load(ctx)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}

	byRoot := make(map[string]RegistryEntry, len(snap.Minds))
	staleRoots := make(map[string]bool)
	kept := make([]RegistryEntry, 0, len(snap.Minds))
	for _, entry := range snap.Minds {
		cleanDir := filepath.Clean(entry.RootDir)
		mindFS, fsErr := s.deps.MindFSFactory(cleanDir)
		if fsErr != nil {
			staleRoots[cleanDir] = true
			continue
		}
		if _, readErr := mindFS.ReadFile(ctx, ManifestRelPath); readErr != nil {
			if errors.Is(readErr, ports.ErrFileNotFound) || errors.Is(readErr, fs.ErrNotExist) {
				staleRoots[cleanDir] = true
				continue
			}
		}
		byRoot[cleanDir] = entry
		kept = append(kept, entry)
	}
	if len(staleRoots) > 0 {
		snap.Minds = kept
		if staleRoots[filepath.Clean(snap.ActiveRootDir)] {
			snap.ActiveRootDir = ""
		}
		if s.active != nil && staleRoots[filepath.Clean(s.active.RootDir)] {
			s.active = nil
		}
		_ = s.deps.Registry.Save(ctx, snap)
	}
	activeRoot := snap.ActiveRootDir
	if s.active != nil {
		activeRoot = s.active.RootDir
	}
	mindsDir := s.deps.DefaultMindsDir
	if strings.TrimSpace(snap.MindsDir) != "" {
		mindsDir = filepath.Clean(snap.MindsDir)
	}
	s.mu.Unlock()

	subdirs, err := s.deps.Scaffolder.ListSubdirs(mindsDir)
	if err != nil {
		return nil, fmt.Errorf("scan DefaultMindsDir: %w", err)
	}
	for _, dir := range subdirs {
		cleanDir := filepath.Clean(dir)
		if strings.HasPrefix(filepath.Base(cleanDir), ".") {
			continue
		}
		if _, exists := byRoot[cleanDir]; exists {
			continue
		}
		mindFS, fsErr := s.deps.MindFSFactory(cleanDir)
		if fsErr != nil {
			continue
		}
		raw, readErr := mindFS.ReadFile(ctx, ManifestRelPath)
		if errors.Is(readErr, ports.ErrFileNotFound) {
			continue
		}
		if readErr != nil {
			return nil, fmt.Errorf("read discovered Mind %s: %w", cleanDir, readErr)
		}
		manifest, decErr := decodeManifestStrict(raw)
		if decErr != nil {
			return nil, fmt.Errorf("invalid discovered Mind %s: %w", cleanDir, decErr)
		}
		byRoot[cleanDir] = RegistryEntry{
			MindID:  manifest.MindID,
			Name:    manifest.Name,
			RootDir: cleanDir,
		}
	}

	summaries := make([]MindSummary, 0, len(byRoot))
	for _, entry := range byRoot {
		summaries = append(summaries, MindSummary{
			MindID:  entry.MindID,
			Name:    entry.Name,
			RootDir: entry.RootDir,
			Active:  entry.RootDir == activeRoot,
		})
	}

	sort.Slice(summaries, func(i, j int) bool {
		if summaries[i].Name != summaries[j].Name {
			return summaries[i].Name < summaries[j].Name
		}
		return summaries[i].MindID < summaries[j].MindID
	})

	return summaries, nil
}

func (s *Service) ActiveMind() *Mind {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.active == nil {
		return nil
	}
	cp := *s.active
	return &cp
}

func (s *Service) UpdateManifest(ctx context.Context, rootDir string, manifest Manifest) (*Mind, error) {
	cleanRoot, err := cleanRootDir(rootDir)
	if err != nil {
		return nil, err
	}
	if err := manifest.Validate(); err != nil {
		return nil, err
	}
	if err := s.verifySecrets(ctx, manifest); err != nil {
		return nil, err
	}

	mindFS, err := s.deps.MindFSFactory(cleanRoot)
	if err != nil {
		return nil, err
	}
	if _, err := mindFS.ReadFile(ctx, ManifestRelPath); err != nil {
		if errors.Is(err, ports.ErrFileNotFound) {
			return nil, ErrMindNotInitialized
		}
		return nil, err
	}

	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	encoded = append(encoded, '\n')
	if err := mindFS.WriteFileAtomic(ctx, ManifestRelPath, encoded, ports.WriteScopeSystem); err != nil {
		return nil, err
	}

	updated := &Mind{
		Manifest: manifest,
		RootDir:  cleanRoot,
		FS:       mindFS,
	}

	s.mu.Lock()
	if err := s.upsertRegistry(ctx, RegistryEntry{
		MindID:  manifest.MindID,
		Name:    manifest.Name,
		RootDir: cleanRoot,
	}, false); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if s.active != nil && s.active.RootDir == cleanRoot {
		s.active = updated
	}
	s.mu.Unlock()

	return updated, nil
}

// UpdateSyncConfig validates and persists the active Mind's SyncConfig in .braindump/mind.json.
func (s *Service) UpdateSyncConfig(ctx context.Context, syncCfg *SyncConfig) (*Mind, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.active == nil {
		return nil, ErrMindNotFound
	}
	nextManifest := s.active.Manifest
	nextManifest.Sync = syncCfg
	if err := nextManifest.Validate(); err != nil {
		return nil, err
	}
	if err := s.verifySecrets(ctx, nextManifest); err != nil {
		return nil, err
	}
	encoded, err := json.MarshalIndent(nextManifest, "", "  ")
	if err != nil {
		return nil, err
	}
	encoded = append(encoded, '\n')
	if err := s.active.FS.WriteFileAtomic(ctx, ManifestRelPath, encoded, ports.WriteScopeSystem); err != nil {
		return nil, err
	}
	updated := &Mind{
		Manifest: nextManifest,
		RootDir:  s.active.RootDir,
		FS:       s.active.FS,
	}
	s.active = updated
	return updated, nil
}

// RenameMindByID updates the Mind's display name in .braindump/mind.json and the Mind registry.
func (s *Service) RenameMindByID(ctx context.Context, mindID, newName string) (*Mind, error) {
	trimmedID := strings.TrimSpace(mindID)
	trimmedName := strings.TrimSpace(newName)
	if trimmedID == "" {
		return nil, ErrMindNotFound
	}
	if trimmedName == "" {
		return nil, errors.New("mind name cannot be empty")
	}

	minds, err := s.ListMinds(ctx)
	if err != nil {
		return nil, err
	}
	var rootDir string
	for _, m := range minds {
		if m.MindID == trimmedID {
			rootDir = m.RootDir
			break
		}
	}
	if rootDir == "" {
		return nil, ErrMindNotFound
	}

	loaded, err := s.loadExistingMind(ctx, rootDir)
	if err != nil {
		return nil, err
	}
	loaded.Manifest.Name = trimmedName
	return s.UpdateManifest(ctx, loaded.RootDir, loaded.Manifest)
}

// DeleteMindByID removes the Mind from the registry and clears ActiveMind if it was active.
func (s *Service) DeleteMindByID(ctx context.Context, mindID string) error {
	trimmedID := strings.TrimSpace(mindID)
	if trimmedID == "" {
		return ErrMindNotFound
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	snap, err := s.deps.Registry.Load(ctx)
	if err != nil {
		return err
	}
	var removedRoot string
	kept := make([]RegistryEntry, 0, len(snap.Minds))
	for _, entry := range snap.Minds {
		if entry.MindID == trimmedID {
			removedRoot = filepath.Clean(entry.RootDir)
			continue
		}
		kept = append(kept, entry)
	}
	if removedRoot == "" && (s.active == nil || s.active.Manifest.MindID != trimmedID) {
		return ErrMindNotFound
	}
	snap.Minds = kept
	if removedRoot != "" && filepath.Clean(snap.ActiveRootDir) == removedRoot {
		snap.ActiveRootDir = ""
	}
	if err := s.deps.Registry.Save(ctx, snap); err != nil {
		return err
	}
	if removedRoot != "" {
		if mindFS, fsErr := s.deps.MindFSFactory(removedRoot); fsErr == nil {
			_ = mindFS.Remove(ctx, ManifestRelPath, ports.WriteScopeSystem)
		}
	}
	if s.active != nil && s.active.Manifest.MindID == trimmedID {
		s.active = nil
	}
	return nil
}

// GetMindsDir returns the configured Minds root directory (or DefaultMindsDir) and whether it was explicitly persisted.
func (s *Service) GetMindsDir(ctx context.Context) (string, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	snap, err := s.deps.Registry.Load(ctx)
	if err != nil {
		return "", false, err
	}
	if strings.TrimSpace(snap.MindsDir) != "" {
		return filepath.Clean(snap.MindsDir), true, nil
	}
	return filepath.Clean(s.deps.DefaultMindsDir), false, nil
}

// SetMindsDir persists a new Minds root directory in the local registry.
func (s *Service) SetMindsDir(ctx context.Context, newDir string) (string, error) {
	cleanDir, err := cleanRootDir(newDir)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, err := s.deps.Registry.Load(ctx)
	if err != nil {
		return "", err
	}
	snap.MindsDir = cleanDir
	if err := s.deps.Registry.Save(ctx, snap); err != nil {
		return "", err
	}
	return cleanDir, nil
}

// RelocateMindRoots updates persisted Mind RootDirs (and reopens ActiveMind if moved).
func (s *Service) RelocateMindRoots(ctx context.Context, newRootsByID map[string]string) error {
	if len(newRootsByID) == 0 {
		return nil
	}
	s.mu.Lock()
	snap, err := s.deps.Registry.Load(ctx)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	var activeMovedRoot string
	var activeMovedID string
	for i := range snap.Minds {
		if target, ok := newRootsByID[snap.Minds[i].MindID]; ok {
			cleanTarget, cleanErr := cleanRootDir(target)
			if cleanErr != nil {
				s.mu.Unlock()
				return cleanErr
			}
			oldRoot := filepath.Clean(snap.Minds[i].RootDir)
			snap.Minds[i].RootDir = cleanTarget
			if filepath.Clean(snap.ActiveRootDir) == oldRoot {
				snap.ActiveRootDir = cleanTarget
			}
			if s.active != nil && s.active.Manifest.MindID == snap.Minds[i].MindID {
				activeMovedID = s.active.Manifest.MindID
				activeMovedRoot = cleanTarget
			}
		}
	}
	if err := s.deps.Registry.Save(ctx, snap); err != nil {
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()

	if activeMovedRoot != "" && activeMovedID != "" {
		if _, err := s.OpenMind(ctx, activeMovedRoot); err != nil {
			return err
		}
	}
	return nil
}
