package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"sync"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob"
	azblobblob "github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/container"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"gocloud.dev/blob"
	"gocloud.dev/gcerrors"
)

// BlobSyncAdapter implements RemoteStore over any Go CDK *blob.Bucket.
type BlobSyncAdapter struct {
	bucket *blob.Bucket
	prefix string
	casMu  sync.Mutex
}

// NewBlobSyncAdapter constructs a BlobSyncAdapter with fail-fast validation.
func NewBlobSyncAdapter(bucket *blob.Bucket, prefix string) (*BlobSyncAdapter, error) {
	if bucket == nil {
		return nil, errors.New("remote: bucket dependency is required")
	}
	cleanPrefix := strings.Trim(strings.ReplaceAll(strings.TrimSpace(prefix), "\\", "/"), "/")
	return &BlobSyncAdapter{
		bucket: bucket,
		prefix: cleanPrefix,
	}, nil
}

func (a *BlobSyncAdapter) joinPrefix(rel string) string {
	if a.prefix == "" {
		return rel
	}
	return path.Join(a.prefix, rel)
}

func (a *BlobSyncAdapter) objectKey(key string) (string, error) {
	cleaned, err := validateRemoteKey(key)
	if err != nil {
		return "", err
	}
	// Avoid redundant objects/objects/ when caller already passes objects/<sha>.
	if strings.HasPrefix(cleaned, "objects/") {
		return a.joinPrefix(cleaned), nil
	}
	return a.joinPrefix(path.Join("objects", cleaned)), nil
}

func (a *BlobSyncAdapter) manifestKey() string {
	return a.joinPrefix("manifest.json")
}

// PutObject uploads a content blob to the remote bucket (no-op if identical key exists).
func (a *BlobSyncAdapter) PutObject(ctx context.Context, key string, data []byte) error {
	objKey, err := a.objectKey(key)
	if err != nil {
		return err
	}
	err = a.bucket.WriteAll(ctx, objKey, data, &blob.WriterOptions{IfNotExist: true})
	if err != nil {
		if gcerrors.Code(err) == gcerrors.FailedPrecondition || gcerrors.Code(err) == gcerrors.AlreadyExists {
			return nil
		}
		return err
	}
	return nil
}

// GetObject downloads a content blob from the remote bucket.
func (a *BlobSyncAdapter) GetObject(ctx context.Context, key string) ([]byte, error) {
	objKey, err := a.objectKey(key)
	if err != nil {
		return nil, err
	}
	data, err := a.bucket.ReadAll(ctx, objKey)
	if err != nil {
		if gcerrors.Code(err) == gcerrors.NotFound {
			return nil, ErrObjectNotFound
		}
		return nil, err
	}
	return data, nil
}

// DeleteObject removes a content blob from the remote bucket.
func (a *BlobSyncAdapter) DeleteObject(ctx context.Context, key string) error {
	objKey, err := a.objectKey(key)
	if err != nil {
		return err
	}
	err = a.bucket.Delete(ctx, objKey)
	if err != nil && gcerrors.Code(err) == gcerrors.NotFound {
		return nil
	}
	return err
}

// ObjectExists reports whether key exists in the remote bucket.
func (a *BlobSyncAdapter) ObjectExists(ctx context.Context, key string) (bool, error) {
	objKey, err := a.objectKey(key)
	if err != nil {
		return false, err
	}
	return a.bucket.Exists(ctx, objKey)
}

// GetManifest reads manifest.json and returns it with its ETag/revision token.
func (a *BlobSyncAdapter) GetManifest(ctx context.Context) (RemoteManifest, string, error) {
	mKey := a.manifestKey()
	attrs, err := a.bucket.Attributes(ctx, mKey)
	if err != nil {
		if gcerrors.Code(err) == gcerrors.NotFound {
			return RemoteManifest{
				Files: map[string]RemoteFileEntry{},
			}, "", nil
		}
		return RemoteManifest{}, "", err
	}
	data, err := a.bucket.ReadAll(ctx, mKey)
	if err != nil {
		if gcerrors.Code(err) == gcerrors.NotFound {
			return RemoteManifest{
				Files: map[string]RemoteFileEntry{},
			}, "", nil
		}
		return RemoteManifest{}, "", err
	}
	var m RemoteManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return RemoteManifest{}, "", fmt.Errorf("decode remote manifest: %w", err)
	}
	if m.Files == nil {
		m.Files = map[string]RemoteFileEntry{}
	}
	etag := attrs.ETag
	if etag == "" {
		sum := sha256.Sum256(data)
		etag = hex.EncodeToString(sum[:])
	}
	return m, etag, nil
}

// PutManifestCAS atomically updates manifest.json if expectedETag matches the remote revision.
func (a *BlobSyncAdapter) PutManifestCAS(ctx context.Context, manifest RemoteManifest, expectedETag string) (string, error) {
	a.casMu.Lock()
	defer a.casMu.Unlock()

	if manifest.Version == 0 {
		manifest.Version = 1
	}
	if manifest.Files == nil {
		manifest.Files = map[string]RemoteFileEntry{}
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return "", err
	}
	data = append(data, '\n')

	mKey := a.manifestKey()
	var writeOpts *blob.WriterOptions
	if expectedETag == "" {
		writeOpts = &blob.WriterOptions{IfNotExist: true}
	} else {
		if !a.supportsNativeIfMatch() {
			currentETag, etagErr := a.currentManifestETag(ctx, mKey)
			if etagErr != nil {
				return "", etagErr
			}
			if currentETag != expectedETag {
				return "", ErrManifestConflict
			}
		}
		writeOpts = &blob.WriterOptions{
			BeforeWrite: func(asFunc func(any) bool) error {
				var tmInput *transfermanager.UploadObjectInput
				if asFunc(&tmInput) && tmInput != nil {
					tmInput.IfMatch = &expectedETag
					return nil
				}
				var azOpts *azblob.UploadStreamOptions
				if asFunc(&azOpts) && azOpts != nil {
					etag := azcore.ETag(expectedETag)
					azOpts.AccessConditions = &azblob.AccessConditions{
						ModifiedAccessConditions: &azblobblob.ModifiedAccessConditions{
							IfMatch: &etag,
						},
					}
					return nil
				}
				return nil
			},
		}
	}

	if err := a.bucket.WriteAll(ctx, mKey, data, writeOpts); err != nil {
		if errors.Is(err, ErrManifestConflict) ||
			gcerrors.Code(err) == gcerrors.FailedPrecondition ||
			gcerrors.Code(err) == gcerrors.AlreadyExists {
			return "", ErrManifestConflict
		}
		return "", err
	}

	attrs, err := a.bucket.Attributes(ctx, mKey)
	if err == nil && attrs.ETag != "" {
		return attrs.ETag, nil
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func (a *BlobSyncAdapter) supportsNativeIfMatch() bool {
	var s3Client *s3.Client
	if a.bucket.As(&s3Client) {
		return true
	}
	var azContainer *container.Client
	return a.bucket.As(&azContainer)
}

func (a *BlobSyncAdapter) currentManifestETag(ctx context.Context, mKey string) (string, error) {
	attrs, attrErr := a.bucket.Attributes(ctx, mKey)
	if attrErr != nil {
		if gcerrors.Code(attrErr) == gcerrors.NotFound {
			return "", ErrManifestConflict
		}
		return "", attrErr
	}
	if attrs.ETag != "" {
		return attrs.ETag, nil
	}
	curData, readErr := a.bucket.ReadAll(ctx, mKey)
	if readErr != nil {
		if gcerrors.Code(readErr) == gcerrors.NotFound {
			return "", ErrManifestConflict
		}
		return "", readErr
	}
	sum := sha256.Sum256(curData)
	return hex.EncodeToString(sum[:]), nil
}
