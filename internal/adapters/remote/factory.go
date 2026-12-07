package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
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

	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/ports"
	syncremote "github.com/darin/braindump/internal/sync/remote"
)

var (
	azureAccountPattern   = regexp.MustCompile(`^[a-z0-9]{3,24}$`)
	azureContainerPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{1,61}[a-z0-9])?$`)
)

type storedSyncTarget struct {
	BucketOrRepo   string `json:"bucketOrRepo"`
	RegionOrBranch string `json:"regionOrBranch"`
	Prefix         string `json:"prefix"`
}

// NewDefaultRemoteStoreFactory returns a RemoteStoreFactory backed by Go CDK blob buckets and go-git.
func NewDefaultRemoteStoreFactory(clock ports.Clock) func(ctx context.Context, mindID, mindRoot string, cfg mind.SyncConfig, secrets ports.SecretStore) (syncremote.RemoteStore, func() error, error) {
	return func(ctx context.Context, mindID, mindRoot string, cfg mind.SyncConfig, secrets ports.SecretStore) (syncremote.RemoteStore, func() error, error) {
		if clock == nil {
			return nil, nil, errors.New("remote: clock dependency is required")
		}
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
			adapter, err := syncremote.NewBlobSyncAdapter(bucket, parsed.Prefix)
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
			if secrets != nil {
				token, tokErr := secrets.GetSecret(ctx, syncTokenSecretKey(mindID))
				if tokErr != nil && !errors.Is(tokErr, ports.ErrSecretNotFound) {
					return nil, nil, fmt.Errorf("read git token from SecretStore: %w", tokErr)
				}
				if tokErr == nil && strings.TrimSpace(token) != "" {
					auth = &githttp.BasicAuth{Username: "x-access-token", Password: token}
				}
			}
			localMirror := filepath.Join(mindRoot, ".braindump", "git-sync")
			adapter, err := syncremote.NewGitSyncAdapter(localMirror, remoteURL, branch, auth, clock)
			if err != nil {
				return nil, nil, err
			}
			return adapter, nil, nil

		default:
			return nil, nil, fmt.Errorf("unsupported sync provider: %q", cfg.Provider)
		}
	}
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
