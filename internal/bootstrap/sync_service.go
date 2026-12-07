package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	stdsync "sync"
	"time"
	"unicode"

	"cloud.google.com/go/storage"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/container"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	awscreds "github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"gocloud.dev/blob"
	"gocloud.dev/blob/azureblob"
	"gocloud.dev/blob/gcsblob"
	"gocloud.dev/blob/s3blob"
	"gocloud.dev/gcp"
	"golang.org/x/oauth2/google"

	"github.com/darin/braindump/internal/crypto"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/sync"
	"github.com/darin/braindump/internal/sync/remote"
	"github.com/darin/braindump/internal/weblinks"
)

var (
	azureAccountPattern   = regexp.MustCompile(`^[a-z0-9]{3,24}$`)
	azureContainerPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{1,61}[a-z0-9])?$`)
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

var mindSyncLocks stdsync.Map

func lockMindSync(mindID string) func() {
	val, _ := mindSyncLocks.LoadOrStore(mindID, &stdsync.Mutex{})
	mu := val.(*stdsync.Mutex)
	mu.Lock()
	return mu.Unlock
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

// DefaultRemoteStoreFactory opens a Go CDK blob bucket or go-git adapter from SyncConfig + SecretStore.
func DefaultRemoteStoreFactory(ctx context.Context, mindID, mindRoot string, cfg mind.SyncConfig, secrets ports.SecretStore) (remote.RemoteStore, func() error, error) {
	parsed, err := parseSyncTarget(cfg.Target)
	if err != nil {
		return nil, nil, err
	}

	switch cfg.Provider {
	case mind.SyncProviderS3, mind.SyncProviderGCS, mind.SyncProviderAzure:
		bucketURL, urlErr := validateBlobBucketURL(cfg.Provider, parsed.BucketOrRepo, parsed.RegionOrBranch)
		if urlErr != nil {
			return nil, nil, urlErr
		}
		var bucket *blob.Bucket
		var openErr error
		switch cfg.Provider {
		case mind.SyncProviderS3:
			bucket, openErr = openS3BucketWithSecrets(ctx, mindID, bucketURL, parsed, secrets)
		case mind.SyncProviderAzure:
			bucket, openErr = openAzureBucketWithSecrets(ctx, mindID, bucketURL, parsed, secrets)
		case mind.SyncProviderGCS:
			bucket, openErr = openGCSBucketWithSecrets(ctx, mindID, bucketURL, secrets)
		default:
			bucket, openErr = blob.OpenBucket(ctx, bucketURL)
		}
		if openErr != nil {
			return nil, nil, fmt.Errorf("open %s bucket: %w", cfg.Provider, openErr)
		}
		adapter, err := remote.NewBlobSyncAdapter(bucket, parsed.Prefix)
		if err != nil {
			_ = bucket.Close()
			return nil, nil, err
		}
		return adapter, bucket.Close, nil

	case mind.SyncProviderGit:
		remoteURL, urlErr := normalizeGitRemoteURL(parsed.BucketOrRepo)
		if urlErr != nil {
			return nil, nil, urlErr
		}
		branch := strings.TrimSpace(parsed.RegionOrBranch)
		if branch == "" {
			branch = "main"
		}
		var auth transport.AuthMethod
		token, tokErr := secrets.GetSecret(ctx, syncTokenSecretKey(mindID))
		if tokErr != nil && !errors.Is(tokErr, ports.ErrSecretNotFound) {
			return nil, nil, fmt.Errorf("read git token from SecretStore: %w", tokErr)
		}
		if tokErr == nil && strings.TrimSpace(token) != "" {
			auth = &githttp.BasicAuth{Username: "x-access-token", Password: token}
		}
		localMirror := filepath.Join(mindRoot, ".braindump", "git-sync")
		adapter, err := remote.NewGitSyncAdapter(localMirror, remoteURL, branch, auth)
		if err != nil {
			return nil, nil, err
		}
		return adapter, nil, nil

	default:
		return nil, nil, fmt.Errorf("unsupported sync provider: %q", cfg.Provider)
	}
}

func syncTokenSecretKey(mindID string) string {
	return "braindump/mind/" + mindID + "/sync_token"
}

func syncSecretKey(mindID string) string {
	return "braindump/mind/" + mindID + "/sync_secret"
}

func openS3BucketWithSecrets(ctx context.Context, mindID, bucketURL string, parsed storedSyncTarget, secrets ports.SecretStore) (*blob.Bucket, error) {
	var accessKey, secretKey string
	if secrets != nil {
		var err error
		accessKey, err = secrets.GetSecret(ctx, syncTokenSecretKey(mindID))
		if err != nil && !errors.Is(err, ports.ErrSecretNotFound) {
			return nil, fmt.Errorf("read S3 access key from SecretStore: %w", err)
		}
		secretKey, err = secrets.GetSecret(ctx, syncSecretKey(mindID))
		if err != nil && !errors.Is(err, ports.ErrSecretNotFound) {
			return nil, fmt.Errorf("read S3 secret key from SecretStore: %w", err)
		}
	}
	accessKey = strings.TrimSpace(accessKey)
	secretKey = strings.TrimSpace(secretKey)
	if (accessKey == "") != (secretKey == "") {
		return nil, errors.New("both S3 Access Key ID and Secret Key are required when specifying static credentials")
	}
	if accessKey == "" {
		return blob.OpenBucket(ctx, bucketURL)
	}

	u, err := url.Parse(bucketURL)
	if err != nil || u.Host == "" {
		return nil, errors.New("invalid S3 bucket URL")
	}
	opts := []func(*awsconfig.LoadOptions) error{
		awsconfig.WithCredentialsProvider(awscreds.NewStaticCredentialsProvider(accessKey, secretKey, "")),
	}
	if region := strings.TrimSpace(parsed.RegionOrBranch); region != "" {
		opts = append(opts, awsconfig.WithRegion(region))
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("load AWS config: %w", err)
	}
	client := s3.NewFromConfig(awsCfg)
	return s3blob.OpenBucketV2(ctx, client, u.Host, nil)
}

func openAzureBucketWithSecrets(ctx context.Context, mindID, bucketURL string, parsed storedSyncTarget, secrets ports.SecretStore) (*blob.Bucket, error) {
	var token string
	if secrets != nil {
		var err error
		token, err = secrets.GetSecret(ctx, syncTokenSecretKey(mindID))
		if err != nil && !errors.Is(err, ports.ErrSecretNotFound) {
			return nil, fmt.Errorf("read Azure credential from SecretStore: %w", err)
		}
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return blob.OpenBucket(ctx, bucketURL)
	}
	account := strings.TrimSpace(parsed.RegionOrBranch)
	if !azureAccountPattern.MatchString(account) {
		return nil, errors.New("invalid Azure storage account name: must be 3-24 lowercase alphanumeric characters")
	}
	u, err := url.Parse(bucketURL)
	if err != nil || !azureContainerPattern.MatchString(u.Host) {
		return nil, errors.New("invalid Azure container name")
	}
	if strings.Contains(token, "sv=") && (strings.ContainsRune(token, '#') || strings.IndexFunc(token, unicode.IsSpace) >= 0) {
		return nil, errors.New("invalid Azure SAS token: must not contain '#' or whitespace")
	}
	containerURL := fmt.Sprintf("https://%s.blob.core.windows.net/%s", account, u.Host)
	var client *container.Client
	if strings.Contains(token, "sv=") {
		client, err = container.NewClientWithNoCredential(containerURL+"?"+strings.TrimPrefix(token, "?"), nil)
	} else {
		cred, credErr := container.NewSharedKeyCredential(account, token)
		if credErr != nil {
			return nil, fmt.Errorf("create Azure shared key credential: %w", credErr)
		}
		client, err = container.NewClientWithSharedKeyCredential(containerURL, cred, nil)
	}
	if err != nil {
		return nil, fmt.Errorf("create Azure container client: %w", err)
	}
	return azureblob.OpenBucket(ctx, client, nil)
}

func openGCSBucketWithSecrets(ctx context.Context, mindID, bucketURL string, secrets ports.SecretStore) (*blob.Bucket, error) {
	var rawJSON string
	if secrets != nil {
		var err error
		rawJSON, err = secrets.GetSecret(ctx, syncTokenSecretKey(mindID))
		if err != nil && !errors.Is(err, ports.ErrSecretNotFound) {
			return nil, fmt.Errorf("read GCS credential from SecretStore: %w", err)
		}
	}
	rawJSON = strings.TrimSpace(rawJSON)
	if rawJSON == "" {
		return blob.OpenBucket(ctx, bucketURL)
	}
	u, err := url.Parse(bucketURL)
	if err != nil || u.Host == "" {
		return nil, errors.New("invalid GCS bucket URL")
	}
	creds, err := google.CredentialsFromJSON(ctx, []byte(rawJSON), storage.ScopeFullControl)
	if err != nil {
		return nil, fmt.Errorf("parse GCS service account JSON: %w", err)
	}
	httpClient, err := gcp.NewHTTPClient(gcp.DefaultTransport(), creds.TokenSource)
	if err != nil {
		return nil, fmt.Errorf("create GCS HTTP client: %w", err)
	}
	return gcsblob.OpenBucket(ctx, httpClient, u.Host, nil)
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

// SetS3RegionEndpoint overrides the S3 region-detection endpoint and HTTP client (intended for DI tests).
//
//wails:ignore
func (s *WorkspaceService) SetS3RegionEndpoint(endpoint string, client *http.Client) {
	s.s3RegionEndpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	s.s3RegionClient = client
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

	if strings.TrimSpace(cfg.BucketOrRepo) == "" {
		return SyncStatusDTO{}, errors.New("bucket or repository URL is required")
	}

	// Validate target format before mutating secrets or manifest.
	switch mind.SyncProvider(provider) {
	case mind.SyncProviderS3, mind.SyncProviderGCS, mind.SyncProviderAzure:
		if _, urlErr := validateBlobBucketURL(mind.SyncProvider(provider), cfg.BucketOrRepo, cfg.RegionOrBranch); urlErr != nil {
			return SyncStatusDTO{}, urlErr
		}
	case mind.SyncProviderGit:
		if _, urlErr := normalizeGitRemoteURL(cfg.BucketOrRepo); urlErr != nil {
			return SyncStatusDTO{}, urlErr
		}
	default:
		return SyncStatusDTO{}, fmt.Errorf("unsupported sync provider: %q", provider)
	}

	if strings.TrimSpace(creds.AccessKeyOrToken) != "" {
		if err := s.secrets.SetSecret(ctx, syncTokenSecretKey(mindID), strings.TrimSpace(creds.AccessKeyOrToken)); err != nil {
			return SyncStatusDTO{}, err
		}
	}
	if strings.TrimSpace(creds.SecretKey) != "" {
		if err := s.secrets.SetSecret(ctx, syncSecretKey(mindID), strings.TrimSpace(creds.SecretKey)); err != nil {
			return SyncStatusDTO{}, err
		}
	}

	targetJSON, err := json.Marshal(storedSyncTarget{
		BucketOrRepo:   strings.TrimSpace(cfg.BucketOrRepo),
		RegionOrBranch: strings.TrimSpace(cfg.RegionOrBranch),
		Prefix:         strings.TrimSpace(cfg.Prefix),
	})
	if err != nil {
		return SyncStatusDTO{}, err
	}

	km, err := crypto.NewKeyManager(s.secrets)
	if err != nil {
		return SyncStatusDTO{}, err
	}
	e2eeKeyID := ""
	if cfg.E2EEEnabled {
		e2eeKeyID = "braindump/mind/" + mindID + "/master_key"
		_, loadErr := km.LoadMasterKey(ctx, mindID)
		if loadErr != nil {
			if !errors.Is(loadErr, crypto.ErrKeyUnavailable) {
				return SyncStatusDTO{}, loadErr
			}
			pass := strings.TrimSpace(creds.E2EEPassphrase)
			if len(pass) < 8 {
				return SyncStatusDTO{}, errors.New("E2EE passphrase must be at least 8 characters")
			}

			probeCfg := mind.SyncConfig{
				Enabled:     true,
				Provider:    mind.SyncProvider(provider),
				Target:      string(targetJSON),
				E2EEEnabled: true,
			}
			store, closeFn, openErr := s.remoteFactory(ctx, mindID, active.RootDir, probeCfg, s.secrets)
			if openErr != nil {
				return SyncStatusDTO{}, openErr
			}
			manifest, _, mErr := store.GetManifest(ctx)
			if closeFn != nil {
				_ = closeFn()
			}
			if mErr != nil {
				return SyncStatusDTO{}, fmt.Errorf("check remote manifest for E2EE key: %w", mErr)
			}

			var masterKey []byte
			var wrapped crypto.WrappedKey
			if manifest.WrappedKey != nil {
				masterKey, err = crypto.UnwrapMasterKey(*manifest.WrappedKey, pass)
				if err != nil {
					return SyncStatusDTO{}, err
				}
				wrapped = *manifest.WrappedKey
			} else if manifest.E2EEEnabled && len(manifest.Files) > 0 {
				return SyncStatusDTO{}, errors.New("remote Mind is encrypted without a wrapped key in manifest")
			} else {
				masterKey, err = crypto.GenerateMasterKey()
				if err != nil {
					return SyncStatusDTO{}, err
				}
				wrapped, err = crypto.WrapMasterKey(masterKey, pass)
				if err != nil {
					clear(masterKey)
					return SyncStatusDTO{}, err
				}
			}

			if err := km.StoreWrappedKey(ctx, mindID, wrapped); err != nil {
				clear(masterKey)
				return SyncStatusDTO{}, err
			}
			if err := km.StoreMasterKey(ctx, mindID, masterKey); err != nil {
				clear(masterKey)
				return SyncStatusDTO{}, err
			}
			clear(masterKey)
		} else if strings.TrimSpace(creds.E2EEPassphrase) != "" {
			wrapped, wErr := km.LoadWrappedKey(ctx, mindID)
			if wErr != nil {
				return SyncStatusDTO{}, wErr
			}
			masterKey, uErr := crypto.UnwrapMasterKey(wrapped, strings.TrimSpace(creds.E2EEPassphrase))
			if uErr != nil {
				return SyncStatusDTO{}, uErr
			}
			clear(masterKey)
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

func (s *WorkspaceService) runSync(
	ctx context.Context,
	resolutions map[string]sync.ConflictResolution,
	mergedContents map[string]string,
) (SyncRunResultDTO, error) {
	active, err := s.requireActiveMind(ctx)
	if err != nil {
		return SyncRunResultDTO{}, err
	}
	unlock := lockMindSync(active.Manifest.MindID)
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

	var res sync.SyncResult
	if resolutions != nil {
		res, err = eng.ResolveConflictsWithContent(syncCtx, active.Manifest.MindID, sc.E2EEEnabled, store, resolutions, mergedContents)
	} else {
		res, err = eng.SyncOnce(syncCtx, active.Manifest.MindID, sc.E2EEEnabled, store, nil)
	}
	if err != nil {
		s.logger.Error("sync pass failed", "mindId", active.Manifest.MindID, "state", res.State, "err", err)
		label := "Auth / Config Error"
		if res.State == sync.StateOffline {
			label = "Offline"
		}
		return SyncRunResultDTO{
			Status: SyncStatusDTO{
				State:        string(res.State),
				Label:        label,
				ErrorMessage: err.Error(),
			},
			Conflicts: []sync.ConflictItem{},
		}, err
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
	shutdownSyncTimeout  = 5 * time.Second
)

func (s *WorkspaceService) syncActiveMindIfEnabled(ctx context.Context) {
	s.syncActiveMindWithTimeout(ctx, lifecycleSyncTimeout)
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
	if _, syncErr := s.TriggerSync(syncCtx); syncErr != nil {
		s.logger.Warn("lifecycle sync failed", "mindId", active.Manifest.MindID, "error", syncErr)
	}
}
