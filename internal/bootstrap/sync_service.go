package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	stdsync "sync"
	"time"

	"github.com/darin/braindump/internal/crypto"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/sync"
	"github.com/darin/braindump/internal/sync/remote"
	"github.com/darin/braindump/internal/weblinks"
)

const defaultSyncTimeout = 15 * time.Minute

// RemoteStoreFactory creates a RemoteStore and optional cleanup closer for a Mind's SyncConfig.
type RemoteStoreFactory func(ctx context.Context, mindID, mindRoot string, cfg mind.SyncConfig, secrets ports.SecretStore) (remote.RemoteStore, func() error, error)

// SyncSettingsDTO is the non-secret per-Mind sync configuration exposed to the UI.
type SyncSettingsDTO struct {
	Provider           string `json:"provider"`
	BucketOrRepo       string `json:"bucketOrRepo"`
	RegionOrBranch     string `json:"regionOrBranch"`
	Prefix             string `json:"prefix"`
	E2EEEnabled        bool   `json:"e2eeEnabled"`
	HasSavedPassphrase bool   `json:"hasSavedPassphrase"`
	MaskedAccessKey    string `json:"maskedAccessKey,omitempty"`
	MaskedSecretKey    string `json:"maskedSecretKey,omitempty"`
}

// SyncCredentialsDTO holds transient credentials/passphrases passed from the UI to SecretStore.
type SyncCredentialsDTO struct {
	AccessKeyOrToken string `json:"accessKeyOrToken"`
	SecretKey        string `json:"secretKey"`
	E2EEPassphrase   string `json:"e2eePassphrase"`
}

// SyncStatusDTO represents the Status Bar sync indicator state.
type SyncStatusDTO struct {
	State        string `json:"state"`
	Label        string `json:"label"`
	PendingCount int    `json:"pendingCount,omitempty"`
	LastSyncedAt string `json:"lastSyncedAt,omitempty"`
	ErrorMessage string `json:"errorMessage,omitempty"`
}

// SyncTestResultDTO summarizes a connection test from SyncSettingsModal.
type SyncTestResultDTO struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// SyncRunResultDTO summarizes a TriggerSync or ResolveSyncConflicts call.
type SyncRunResultDTO struct {
	Status     SyncStatusDTO       `json:"status"`
	Uploaded   int                 `json:"uploaded"`
	Downloaded int                 `json:"downloaded"`
	Deleted    int                 `json:"deleted"`
	Conflicts  []sync.ConflictItem `json:"conflicts"`
}

type storedSyncTarget struct {
	BucketOrRepo   string `json:"bucketOrRepo"`
	RegionOrBranch string `json:"regionOrBranch"`
	Prefix         string `json:"prefix"`
}

func parseSyncTarget(raw string) (storedSyncTarget, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return storedSyncTarget{}, nil
	}
	if strings.HasPrefix(trimmed, "{") {
		var parsed storedSyncTarget
		if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
			return storedSyncTarget{}, fmt.Errorf("invalid sync target config: %w", err)
		}
		return parsed, nil
	}
	return storedSyncTarget{BucketOrRepo: trimmed}, nil
}

func validateBlobBucketURL(provider mind.SyncProvider, bucketOrRepo, region string) (string, error) {
	raw := strings.TrimSpace(bucketOrRepo)
	if raw == "" {
		return "", errors.New("bucket name is required")
	}
	expectedScheme := string(provider)
	switch provider {
	case mind.SyncProviderGCS:
		expectedScheme = "gs"
	case mind.SyncProviderAzure:
		expectedScheme = "azblob"
	}
	if strings.Contains(raw, "?") || strings.Contains(raw, "#") {
		return "", errors.New("bucket target must not contain query parameters or fragments")
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != expectedScheme || u.Host == "" {
			return "", fmt.Errorf("bucket URL must use %s:// scheme", expectedScheme)
		}
	} else {
		raw = expectedScheme + "://" + strings.TrimPrefix(raw, "/")
	}
	if provider == mind.SyncProviderS3 && strings.TrimSpace(region) != "" {
		raw += "?region=" + url.QueryEscape(strings.TrimSpace(region))
	}
	return raw, nil
}

func normalizeGitRemoteURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("Git repository URL is required")
	}
	if !strings.Contains(trimmed, "://") {
		// Support owner/repo shorthand -> https://github.com/owner/repo.git
		if strings.Count(trimmed, "/") == 1 && !strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, ".") {
			return "https://github.com/" + strings.TrimSuffix(trimmed, ".git") + ".git", nil
		}
		return "", errors.New("Git remote must be an https:// URL or owner/repo shorthand")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", errors.New("Git remote URL must use https://")
	}
	return trimmed, nil
}

func syncTokenSecretKey(mindID string) string {
	return "braindump/mind/" + mindID + "/sync_token"
}

func syncSecretKey(mindID string) string {
	return "braindump/mind/" + mindID + "/sync_secret"
}

type overlaySecretStore struct {
	base      ports.SecretStore
	overrides map[string]string
}

func (o *overlaySecretStore) GetSecret(ctx context.Context, key string) (string, error) {
	if v, ok := o.overrides[key]; ok {
		return v, nil
	}
	if o.base == nil {
		return "", ports.ErrSecretNotFound
	}
	return o.base.GetSecret(ctx, key)
}

func (o *overlaySecretStore) SetSecret(ctx context.Context, key, val string) error {
	if o.base == nil {
		return errors.New("secret store is not configured")
	}
	return o.base.SetSecret(ctx, key, val)
}

func (o *overlaySecretStore) DeleteSecret(ctx context.Context, key string) error {
	if o.base == nil {
		return nil
	}
	return o.base.DeleteSecret(ctx, key)
}

// SetRemoteStoreFactory overrides the remote store factory (intended for DI tests).
//
//wails:ignore
func (s *WorkspaceService) SetRemoteStoreFactory(f RemoteStoreFactory) {
	if f != nil {
		s.remoteFactory = f
	}
}

// DetectS3BucketRegion queries S3 anonymously via HEAD to read x-amz-bucket-region.
func (s *WorkspaceService) DetectS3BucketRegion(ctx context.Context, bucketName string) (string, error) {
	bucketURL, err := validateBlobBucketURL(mind.SyncProviderS3, bucketName, "")
	if err != nil {
		return "", err
	}
	u, err := url.Parse(bucketURL)
	if err != nil || u.Host == "" {
		return "", errors.New("bucket name is required")
	}

	endpoint := s.s3RegionEndpoint
	if endpoint == "" {
		endpoint = "https://s3.us-east-1.amazonaws.com"
	}
	client := s.s3RegionClient
	if client == nil {
		client = newSafeS3RegionClient()
	}

	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodHead, endpoint+"/"+url.PathEscape(u.Host), nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("detect S3 bucket region: %w", err)
	}
	_ = resp.Body.Close()

	region := strings.TrimSpace(resp.Header.Get("X-Amz-Bucket-Region"))
	if region == "" {
		return "", fmt.Errorf("could not detect region for bucket %q", u.Host)
	}
	return region, nil
}

// GetSyncSettings returns the active Mind's non-secret sync settings.
func (s *WorkspaceService) GetSyncSettings(ctx context.Context) (SyncSettingsDTO, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return SyncSettingsDTO{}, err
	}
	km, err := crypto.NewKeyManager(s.secrets)
	if err != nil {
		return SyncSettingsDTO{}, err
	}
	_, keyErr := km.LoadMasterKey(ctx, active.Manifest.MindID)
	hasPassphrase := keyErr == nil

	sc := active.Manifest.Sync
	if sc == nil || !sc.Enabled {
		return SyncSettingsDTO{Provider: "", HasSavedPassphrase: hasPassphrase}, nil
	}
	parsed, parseErr := parseSyncTarget(sc.Target)
	if parseErr != nil {
		return SyncSettingsDTO{}, parseErr
	}
	var maskedAccess, maskedSecret string
	if rawAccess, err := s.secrets.GetSecret(ctx, syncTokenSecretKey(active.Manifest.MindID)); err == nil {
		maskedAccess = maskSecretPreview(rawAccess)
	} else if !errors.Is(err, ports.ErrSecretNotFound) {
		s.logger.Warn("failed to read sync access key from secret store", "mindId", active.Manifest.MindID, "err", err)
	}
	if rawSecret, err := s.secrets.GetSecret(ctx, syncSecretKey(active.Manifest.MindID)); err == nil {
		maskedSecret = maskSecretPreview(rawSecret)
	} else if !errors.Is(err, ports.ErrSecretNotFound) {
		s.logger.Warn("failed to read sync secret key from secret store", "mindId", active.Manifest.MindID, "err", err)
	}
	return SyncSettingsDTO{
		Provider:           string(sc.Provider),
		BucketOrRepo:       parsed.BucketOrRepo,
		RegionOrBranch:     parsed.RegionOrBranch,
		Prefix:             parsed.Prefix,
		E2EEEnabled:        sc.E2EEEnabled,
		HasSavedPassphrase: hasPassphrase,
		MaskedAccessKey:    maskedAccess,
		MaskedSecretKey:    maskedSecret,
	}, nil
}

func maskSecretPreview(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if len(trimmed) < 12 {
		return "****"
	}
	return "********" + trimmed[len(trimmed)-4:]
}

func newSafeS3RegionClient() *http.Client {
	c := weblinks.NewSafeHTTPClient()
	c.Timeout = 5 * time.Second
	baseCheckRedirect := c.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return errors.New("S3 region detection redirect must use HTTPS")
		}
		if baseCheckRedirect != nil {
			return baseCheckRedirect(req, via)
		}
		return nil
	}
	return c
}

// SaveSyncSettings validates and persists per-Mind sync config and credentials/E2EE keys.
func (s *WorkspaceService) SaveSyncSettings(ctx context.Context, cfg SyncSettingsDTO, creds SyncCredentialsDTO) (SyncStatusDTO, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return SyncStatusDTO{}, err
	}
	mindID := active.Manifest.MindID
	provider := strings.TrimSpace(cfg.Provider)

	if provider == "" {
		return s.disableSyncSettings(ctx, mindID)
	}
	if err := validateSyncTarget(provider, cfg); err != nil {
		return SyncStatusDTO{}, err
	}
	if err := s.persistSyncCredentials(ctx, mindID, creds); err != nil {
		return SyncStatusDTO{}, err
	}

	targetJSON, err := json.Marshal(storedSyncTarget{
		BucketOrRepo:   strings.TrimSpace(cfg.BucketOrRepo),
		RegionOrBranch: strings.TrimSpace(cfg.RegionOrBranch),
		Prefix:         strings.TrimSpace(cfg.Prefix),
	})
	if err != nil {
		return SyncStatusDTO{}, err
	}

	e2eeKeyID := ""
	if cfg.E2EEEnabled {
		var keyErr error
		e2eeKeyID, keyErr = s.ensureE2EEKeys(ctx, active, provider, string(targetJSON), creds.E2EEPassphrase)
		if keyErr != nil {
			return SyncStatusDTO{}, keyErr
		}
	}

	if _, err := s.mindSvc.UpdateSyncConfig(ctx, &mind.SyncConfig{
		Enabled:     true,
		Provider:    mind.SyncProvider(provider),
		Target:      string(targetJSON),
		E2EEEnabled: cfg.E2EEEnabled,
		E2EEKeyID:   e2eeKeyID,
	}); err != nil {
		return SyncStatusDTO{}, err
	}

	s.logger.Info("saved mind sync settings", "mindId", mindID, "provider", provider, "e2ee", cfg.E2EEEnabled)
	return SyncStatusDTO{State: string(sync.StateSynced), Label: "Configured (Ready)"}, nil
}

func (s *WorkspaceService) disableSyncSettings(ctx context.Context, mindID string) (SyncStatusDTO, error) {
	if err := s.secrets.DeleteSecret(ctx, syncTokenSecretKey(mindID)); err != nil && !errors.Is(err, ports.ErrSecretNotFound) {
		return SyncStatusDTO{}, err
	}
	if err := s.secrets.DeleteSecret(ctx, syncSecretKey(mindID)); err != nil && !errors.Is(err, ports.ErrSecretNotFound) {
		return SyncStatusDTO{}, err
	}
	km, kmErr := crypto.NewKeyManager(s.secrets)
	if kmErr != nil {
		return SyncStatusDTO{}, kmErr
	}
	if err := km.DeleteMindKeys(ctx, mindID); err != nil {
		return SyncStatusDTO{}, err
	}
	if _, err := s.mindSvc.UpdateSyncConfig(ctx, &mind.SyncConfig{Enabled: false}); err != nil {
		return SyncStatusDTO{}, err
	}
	return SyncStatusDTO{State: string(sync.StateDisabled), Label: "Local Only"}, nil
}

func validateSyncTarget(provider string, cfg SyncSettingsDTO) error {
	if strings.TrimSpace(cfg.BucketOrRepo) == "" {
		return errors.New("bucket or repository URL is required")
	}
	switch mind.SyncProvider(provider) {
	case mind.SyncProviderS3, mind.SyncProviderGCS, mind.SyncProviderAzure:
		_, err := validateBlobBucketURL(mind.SyncProvider(provider), cfg.BucketOrRepo, cfg.RegionOrBranch)
		return err
	case mind.SyncProviderGit:
		_, err := normalizeGitRemoteURL(cfg.BucketOrRepo)
		return err
	default:
		return fmt.Errorf("unsupported sync provider: %q", provider)
	}
}

func (s *WorkspaceService) persistSyncCredentials(ctx context.Context, mindID string, creds SyncCredentialsDTO) error {
	if tok := strings.TrimSpace(creds.AccessKeyOrToken); tok != "" {
		if err := s.secrets.SetSecret(ctx, syncTokenSecretKey(mindID), tok); err != nil {
			return err
		}
	}
	if sec := strings.TrimSpace(creds.SecretKey); sec != "" {
		if err := s.secrets.SetSecret(ctx, syncSecretKey(mindID), sec); err != nil {
			return err
		}
	}
	return nil
}

func (s *WorkspaceService) ensureE2EEKeys(
	ctx context.Context,
	active *mind.Mind,
	provider string,
	targetJSON string,
	rawPassphrase string,
) (string, error) {
	mindID := active.Manifest.MindID
	km, err := crypto.NewKeyManager(s.secrets)
	if err != nil {
		return "", err
	}
	e2eeKeyID := "braindump/mind/" + mindID + "/master_key"
	pass := strings.TrimSpace(rawPassphrase)

	_, loadErr := km.LoadMasterKey(ctx, mindID)
	if loadErr == nil {
		if pass != "" {
			wrapped, wErr := km.LoadWrappedKey(ctx, mindID)
			if wErr != nil {
				return "", wErr
			}
			masterKey, uErr := crypto.UnwrapMasterKey(wrapped, pass)
			if uErr != nil {
				return "", uErr
			}
			clear(masterKey)
		}
		return e2eeKeyID, nil
	}
	if !errors.Is(loadErr, crypto.ErrKeyUnavailable) {
		return "", loadErr
	}
	if len(pass) < 8 {
		return "", errors.New("E2EE passphrase must be at least 8 characters")
	}
	if s.remoteFactory == nil {
		return "", errors.New("sync: RemoteStoreFactory is not configured")
	}

	probeCfg := mind.SyncConfig{
		Enabled:     true,
		Provider:    mind.SyncProvider(provider),
		Target:      targetJSON,
		E2EEEnabled: true,
	}
	store, closeFn, openErr := s.remoteFactory(ctx, mindID, active.RootDir, probeCfg, s.secrets)
	if openErr != nil {
		return "", openErr
	}
	manifest, _, mErr := store.GetManifest(ctx)
	if closeFn != nil {
		_ = closeFn()
	}
	if mErr != nil {
		return "", fmt.Errorf("check remote manifest for E2EE key: %w", mErr)
	}

	var masterKey []byte
	var wrapped crypto.WrappedKey
	if manifest.WrappedKey != nil {
		masterKey, err = crypto.UnwrapMasterKey(*manifest.WrappedKey, pass)
		if err != nil {
			return "", err
		}
		wrapped = *manifest.WrappedKey
	} else if manifest.E2EEEnabled && len(manifest.Files) > 0 {
		return "", errors.New("remote Mind is encrypted without a wrapped key in manifest")
	} else {
		masterKey, err = crypto.GenerateMasterKey()
		if err != nil {
			return "", err
		}
		wrapped, err = crypto.WrapMasterKey(masterKey, pass)
		if err != nil {
			clear(masterKey)
			return "", err
		}
	}

	if err := km.StoreWrappedKey(ctx, mindID, wrapped); err != nil {
		clear(masterKey)
		return "", err
	}
	if err := km.StoreMasterKey(ctx, mindID, masterKey); err != nil {
		clear(masterKey)
		return "", err
	}
	clear(masterKey)
	return e2eeKeyID, nil
}

// TestSyncConnection verifies remote connectivity without mutating local files.
func (s *WorkspaceService) TestSyncConnection(ctx context.Context, cfg SyncSettingsDTO, creds SyncCredentialsDTO) (SyncTestResultDTO, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return SyncTestResultDTO{OK: false, Message: err.Error()}, err
	}
	provider := strings.TrimSpace(cfg.Provider)
	if provider == "" {
		return SyncTestResultDTO{OK: true, Message: "Local Only mode selected."}, nil
	}
	targetJSON, err := json.Marshal(storedSyncTarget{
		BucketOrRepo:   strings.TrimSpace(cfg.BucketOrRepo),
		RegionOrBranch: strings.TrimSpace(cfg.RegionOrBranch),
		Prefix:         strings.TrimSpace(cfg.Prefix),
	})
	if err != nil {
		return SyncTestResultDTO{OK: false, Message: err.Error()}, err
	}
	syncCtx, cancel := withSyncTimeout(ctx)
	defer cancel()

	overrides := make(map[string]string, 2)
	if v := strings.TrimSpace(creds.AccessKeyOrToken); v != "" {
		overrides[syncTokenSecretKey(active.Manifest.MindID)] = v
	}
	if v := strings.TrimSpace(creds.SecretKey); v != "" {
		overrides[syncSecretKey(active.Manifest.MindID)] = v
	}
	testSecrets := s.secrets
	if len(overrides) > 0 {
		testSecrets = &overlaySecretStore{base: s.secrets, overrides: overrides}
	}

	if s.remoteFactory == nil {
		return SyncTestResultDTO{OK: false, Message: "RemoteStoreFactory is not configured"}, errors.New("sync: RemoteStoreFactory is not configured")
	}
	store, closer, err := s.remoteFactory(syncCtx, active.Manifest.MindID, active.RootDir, mind.SyncConfig{
		Enabled:  true,
		Provider: mind.SyncProvider(provider),
		Target:   string(targetJSON),
	}, testSecrets)
	if err != nil {
		s.logger.Warn("sync connection test remote init failed", "mindId", active.Manifest.MindID, "provider", provider, "err", err)
		return SyncTestResultDTO{OK: false, Message: err.Error()}, nil
	}
	if closer != nil {
		defer func() {
			if closeErr := closer(); closeErr != nil {
				s.logger.Warn("sync remote store close failed", "mindId", active.Manifest.MindID, "err", closeErr)
			}
		}()
	}
	if _, _, err := store.GetManifest(syncCtx); err != nil {
		s.logger.Warn("sync connection test failed", "mindId", active.Manifest.MindID, "provider", provider, "err", err)
		return SyncTestResultDTO{OK: false, Message: err.Error()}, nil
	}
	return SyncTestResultDTO{OK: true, Message: "Connection verified successfully."}, nil
}

// TriggerSync executes one bidirectional sync pass for the active Mind.
func (s *WorkspaceService) TriggerSync(ctx context.Context) (SyncRunResultDTO, error) {
	return s.runSync(ctx, nil, nil)
}

// VerifySyncIntegrity hashes all local Mind files from disk and compares them against the remote manifest.
func (s *WorkspaceService) VerifySyncIntegrity(ctx context.Context) (sync.VerifyIntegrityResult, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return sync.VerifyIntegrityResult{}, err
	}
	if s.remoteFactory == nil {
		return sync.VerifyIntegrityResult{}, errors.New("sync: RemoteStoreFactory is not configured")
	}
	unlock := s.lockMindSync(active.Manifest.MindID)
	defer unlock()

	sc := active.Manifest.Sync
	if sc == nil || !sc.Enabled {
		return sync.VerifyIntegrityResult{}, errors.New("sync is not enabled for the active Mind")
	}
	syncCtx, cancel := withSyncTimeout(ctx)
	defer cancel()

	km, err := crypto.NewKeyManager(s.secrets)
	if err != nil {
		return sync.VerifyIntegrityResult{}, err
	}
	eng, err := sync.NewEngine(sync.EngineDeps{
		MindFS:     active.FS,
		KeyManager: km,
		Clock:      s.clock,
		EventBus:   s.bus,
		Logger:     s.logger,
	})
	if err != nil {
		return sync.VerifyIntegrityResult{}, err
	}
	store, closer, err := s.remoteFactory(syncCtx, active.Manifest.MindID, active.RootDir, *sc, s.secrets)
	if err != nil {
		return sync.VerifyIntegrityResult{}, err
	}
	if closer != nil {
		defer func() {
			if closeErr := closer(); closeErr != nil {
				s.logger.Warn("sync remote store close failed", "mindId", active.Manifest.MindID, "err", closeErr)
			}
		}()
	}
	return eng.VerifyIntegrity(syncCtx, active.Manifest.MindID, sc.E2EEEnabled, store)
}

// ResolveSyncConflicts applies per-file conflict resolutions and finishes syncing.
func (s *WorkspaceService) ResolveSyncConflicts(ctx context.Context, resolutions map[string]string) (SyncRunResultDTO, error) {
	return s.ResolveSyncConflictsWithMerge(ctx, resolutions, nil)
}

// ResolveSyncConflictsWithMerge applies per-file conflict resolutions (including merged text content) and finishes syncing.
func (s *WorkspaceService) ResolveSyncConflictsWithMerge(
	ctx context.Context,
	resolutions map[string]string,
	mergedContents map[string]string,
) (SyncRunResultDTO, error) {
	parsed := make(map[string]sync.ConflictResolution, len(resolutions))
	for p, r := range resolutions {
		cr := sync.ConflictResolution(r)
		if cr != sync.ResolutionKeepLocal && cr != sync.ResolutionKeepRemote && cr != sync.ResolutionKeepBoth && cr != sync.ResolutionUseMerged {
			return SyncRunResultDTO{}, fmt.Errorf("%w: %q for %s", sync.ErrInvalidResolution, r, p)
		}
		if cr == sync.ResolutionUseMerged {
			if _, ok := mergedContents[p]; !ok {
				return SyncRunResultDTO{}, fmt.Errorf("%w: missing merged content for %s", sync.ErrInvalidResolution, p)
			}
		}
		parsed[p] = cr
	}
	return s.runSync(ctx, parsed, mergedContents)
}

func (s *WorkspaceService) lockMindSync(mindID string) func() {
	s.syncLocksMu.Lock()
	if s.syncLocks == nil {
		s.syncLocks = make(map[string]*stdsync.Mutex)
	}
	mu, ok := s.syncLocks[mindID]
	if !ok {
		mu = &stdsync.Mutex{}
		s.syncLocks[mindID] = mu
	}
	s.syncLocksMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

func (s *WorkspaceService) tryLockMindSync(mindID string) (func(), bool) {
	s.syncLocksMu.Lock()
	if s.syncLocks == nil {
		s.syncLocks = make(map[string]*stdsync.Mutex)
	}
	mu, ok := s.syncLocks[mindID]
	if !ok {
		mu = &stdsync.Mutex{}
		s.syncLocks[mindID] = mu
	}
	s.syncLocksMu.Unlock()
	if !mu.TryLock() {
		return nil, false
	}
	return mu.Unlock, true
}

func (s *WorkspaceService) deleteMindSyncLock(mindID string) {
	s.syncLocksMu.Lock()
	delete(s.syncLocks, mindID)
	s.syncLocksMu.Unlock()
}

func (s *WorkspaceService) deleteMindSecrets(ctx context.Context, mindID, rootDir string) {
	if s.secrets == nil {
		return
	}
	deleteKey := func(key string) {
		if key == "" {
			return
		}
		if err := s.secrets.DeleteSecret(ctx, key); err != nil && !errors.Is(err, ports.ErrSecretNotFound) {
			s.logger.Warn("failed deleting secret for deleted mind", "mindId", mindID, "key", key, "err", err)
		}
	}

	deleteKey(syncTokenSecretKey(mindID))
	deleteKey(syncSecretKey(mindID))
	if km, err := crypto.NewKeyManager(s.secrets); err == nil {
		if err := km.DeleteMindKeys(ctx, mindID); err != nil {
			s.logger.Warn("failed deleting E2EE keys for deleted mind", "mindId", mindID, "err", err)
		}
	}

	providers := map[string]struct{}{
		"openai":        {},
		"anthropic":     {},
		"gemini":        {},
		"ollama":        {},
		"deepgram":      {},
		"assemblyai":    {},
		"whisper":       {},
		"local_whisper": {},
		"custom":        {},
	}
	if rootDir != "" {
		if raw, err := os.ReadFile(filepath.Join(rootDir, mind.ManifestRelPath)); err == nil {
			var mf mind.Manifest
			if json.Unmarshal(raw, &mf) == nil && mf.Sync != nil {
				deleteKey(strings.TrimSpace(mf.Sync.E2EEKeyID))
			}
		}
		if raw, err := os.ReadFile(filepath.Join(rootDir, ".braindump", "ai-settings.json")); err == nil {
			var cfg AISettingsDTO
			if json.Unmarshal(raw, &cfg) == nil {
				if p := strings.ToLower(strings.TrimSpace(cfg.Provider)); p != "" {
					providers[p] = struct{}{}
				}
				if p := strings.ToLower(strings.TrimSpace(cfg.STTProvider)); p != "" {
					providers[p] = struct{}{}
				}
			}
		}
	}
	for p := range providers {
		deleteKey(aiAPIKeySecretKey(mindID, p))
	}
}

func (s *WorkspaceService) clearMindSyncLocks() {
	s.syncLocksMu.Lock()
	clear(s.syncLocks)
	s.syncLocksMu.Unlock()
}

func (s *WorkspaceService) runSync(
	ctx context.Context,
	resolutions map[string]sync.ConflictResolution,
	mergedContents map[string]string,
) (SyncRunResultDTO, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return SyncRunResultDTO{}, err
	}
	return s.syncMind(ctx, active, resolutions, mergedContents)
}

func (s *WorkspaceService) syncMind(
	ctx context.Context,
	active *mind.Mind,
	resolutions map[string]sync.ConflictResolution,
	mergedContents map[string]string,
) (SyncRunResultDTO, error) {
	if active == nil {
		return SyncRunResultDTO{}, errors.New("no active mind")
	}
	if s.remoteFactory == nil {
		return SyncRunResultDTO{}, errors.New("sync: RemoteStoreFactory is not configured")
	}
	unlock := s.lockMindSync(active.Manifest.MindID)
	defer unlock()

	sc := active.Manifest.Sync
	if sc == nil || !sc.Enabled {
		return SyncRunResultDTO{
			Status:    SyncStatusDTO{State: string(sync.StateDisabled), Label: "Local Only"},
			Conflicts: []sync.ConflictItem{},
		}, nil
	}

	syncCtx, cancel := withSyncTimeout(ctx)
	defer cancel()

	km, err := crypto.NewKeyManager(s.secrets)
	if err != nil {
		return SyncRunResultDTO{}, err
	}
	eng, err := sync.NewEngine(sync.EngineDeps{
		MindFS:     active.FS,
		KeyManager: km,
		Clock:      s.clock,
		EventBus:   s.bus,
		Logger:     s.logger,
	})
	if err != nil {
		return SyncRunResultDTO{}, err
	}

	store, closer, err := s.remoteFactory(syncCtx, active.Manifest.MindID, active.RootDir, *sc, s.secrets)
	if err != nil {
		s.logger.Error("sync remote store init failed", "mindId", active.Manifest.MindID, "provider", sc.Provider, "err", err)
		return SyncRunResultDTO{
			Status: SyncStatusDTO{
				State:        string(sync.StateAuthError),
				Label:        "Auth / Config Error",
				ErrorMessage: err.Error(),
			},
			Conflicts: []sync.ConflictItem{},
		}, err
	}
	if closer != nil {
		defer func() {
			if closeErr := closer(); closeErr != nil {
				s.logger.Warn("sync remote store close failed", "mindId", active.Manifest.MindID, "err", closeErr)
			}
		}()
	}

	pendingDeletes := s.loadPendingDeletes(syncCtx, active)
	s.assets.pausePruner()
	s.search.pauseWatcherForSync(active.Manifest.MindID)
	var syncChanged bool
	defer func() {
		s.search.resumeWatcherForSync(context.WithoutCancel(ctx), active, syncChanged)
		s.assets.resumePruner()
	}()

	var res sync.SyncResult
	if resolutions != nil {
		res, err = eng.ResolveConflictsWithContent(syncCtx, active.Manifest.MindID, sc.E2EEEnabled, store, resolutions, mergedContents)
	} else {
		res, err = eng.SyncOnce(syncCtx, active.Manifest.MindID, sc.E2EEEnabled, store, pendingDeletes)
	}
	if res.Downloaded > 0 || res.Deleted > 0 {
		syncChanged = true
	}
	if err != nil {
		s.logger.Error("sync pass failed", "mindId", active.Manifest.MindID, "state", res.State, "err", err)
		label := "Auth / Config Error"
		if res.State == sync.StateOffline {
			label = "Offline"
		}
		dto := SyncRunResultDTO{
			Status: SyncStatusDTO{
				State:        string(res.State),
				Label:        label,
				ErrorMessage: err.Error(),
			},
			Conflicts: []sync.ConflictItem{},
		}
		if res.State == sync.StateOffline {
			return dto, nil
		}
		return dto, err
	}
	if len(pendingDeletes) > 0 && len(res.Conflicts) == 0 {
		s.clearPendingDeletes(syncCtx, active, pendingDeletes...)
	}

	status := SyncStatusDTO{
		State:        string(res.State),
		Label:        "Synced",
		PendingCount: len(res.Conflicts),
	}
	if !res.LastSyncedAt.IsZero() {
		status.LastSyncedAt = res.LastSyncedAt.Format(time.RFC3339)
	}
	if res.State == sync.StateConflict {
		status.Label = fmt.Sprintf("Conflict (%d)", len(res.Conflicts))
	}
	if res.Conflicts == nil {
		res.Conflicts = []sync.ConflictItem{}
	}
	return SyncRunResultDTO{
		Status:     status,
		Uploaded:   res.Uploaded,
		Downloaded: res.Downloaded,
		Deleted:    res.Deleted,
		Conflicts:  res.Conflicts,
	}, nil
}

func withSyncTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, defaultSyncTimeout)
}

const (
	lifecycleSyncTimeout = 30 * time.Second
	shutdownSyncTimeout  = 2 * time.Second
)

func (s *WorkspaceService) syncMindAsync(ctx context.Context, target *mind.Mind) {
	if target == nil || target.Manifest.Sync == nil || !target.Manifest.Sync.Enabled {
		return
	}
	s.bgSyncWg.Add(1)
	go func() {
		defer s.bgSyncWg.Done()
		syncCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lifecycleSyncTimeout)
		defer cancel()
		if res, syncErr := s.syncMind(syncCtx, target, nil, nil); syncErr != nil {
			s.logger.Warn("background pre-switch sync failed", "mindId", target.Manifest.MindID, "error", syncErr)
			if active := s.mindSvc.ActiveMind(); active == nil || active.Manifest.MindID != target.Manifest.MindID {
				return
			}
			st := sync.State(res.Status.State)
			if st == "" {
				st = sync.StateOffline
			}
			label := res.Status.Label
			if label == "" {
				label = "Sync Failed"
			}
			s.bus.Emit("sync:status", sync.StatusEvent{
				MindID:       target.Manifest.MindID,
				State:        st,
				Label:        label,
				ErrorMessage: syncErr.Error(),
			})
		}
	}()
}

const pendingDeletesRelPath = ".braindump/sync/pending-deletes.json"

func (s *WorkspaceService) loadPendingDeletes(ctx context.Context, active *mind.Mind) []string {
	if active == nil || active.FS == nil {
		return nil
	}
	raw, err := active.FS.ReadFile(ctx, pendingDeletesRelPath)
	if err != nil {
		if !errors.Is(err, ports.ErrFileNotFound) && s.logger != nil {
			s.logger.Warn("failed reading pending deletes", "mindId", active.Manifest.MindID, "error", err)
		}
		return nil
	}
	var paths []string
	if err := json.Unmarshal(raw, &paths); err != nil {
		if s.logger != nil {
			s.logger.Warn("failed decoding pending deletes", "mindId", active.Manifest.MindID, "error", err)
		}
		return nil
	}
	return paths
}

func (s *WorkspaceService) recordPendingDeletes(ctx context.Context, active *mind.Mind, relPaths ...string) {
	if active == nil || active.FS == nil || len(relPaths) == 0 {
		return
	}
	existing := s.loadPendingDeletes(ctx, active)
	seen := make(map[string]bool, len(existing)+len(relPaths))
	var out []string
	for _, p := range existing {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	changed := false
	for _, p := range relPaths {
		if p == "" || strings.HasPrefix(p, ".braindump/") || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
		changed = true
	}
	if !changed {
		return
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return
	}
	if err := active.FS.WriteFileAtomic(ctx, pendingDeletesRelPath, raw, ports.WriteScopeSystem); err != nil && s.logger != nil {
		s.logger.Warn("failed persisting pending deletes", "mindId", active.Manifest.MindID, "error", err)
	}
}

func (s *WorkspaceService) clearPendingDeletes(ctx context.Context, active *mind.Mind, pathsToClear ...string) {
	if active == nil || active.FS == nil || len(pathsToClear) == 0 {
		return
	}
	existing := s.loadPendingDeletes(ctx, active)
	if len(existing) == 0 {
		return
	}
	remove := make(map[string]bool, len(pathsToClear))
	for _, p := range pathsToClear {
		remove[p] = true
	}
	var kept []string
	for _, p := range existing {
		if !remove[p] {
			kept = append(kept, p)
		}
	}
	if len(kept) == len(existing) {
		return
	}
	if len(kept) == 0 {
		if err := active.FS.Remove(ctx, pendingDeletesRelPath, ports.WriteScopeSystem); err != nil && !errors.Is(err, ports.ErrFileNotFound) && s.logger != nil {
			s.logger.Warn("failed removing pending deletes", "mindId", active.Manifest.MindID, "error", err)
		}
		return
	}
	raw, err := json.Marshal(kept)
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("failed encoding pending deletes", "mindId", active.Manifest.MindID, "error", err)
		}
		return
	}
	if err := active.FS.WriteFileAtomic(ctx, pendingDeletesRelPath, raw, ports.WriteScopeSystem); err != nil && s.logger != nil {
		s.logger.Warn("failed updating pending deletes", "mindId", active.Manifest.MindID, "error", err)
	}
}

func (s *WorkspaceService) syncActiveMindWithTimeout(ctx context.Context, timeout time.Duration) {
	if s.mindSvc == nil {
		return
	}
	active := s.mindSvc.ActiveMind()
	if active == nil || active.Manifest.Sync == nil || !active.Manifest.Sync.Enabled {
		return
	}
	syncCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if _, syncErr := s.syncMind(syncCtx, active, nil, nil); syncErr != nil {
		s.logger.Warn("lifecycle sync failed", "mindId", active.Manifest.MindID, "error", syncErr)
	}
}
