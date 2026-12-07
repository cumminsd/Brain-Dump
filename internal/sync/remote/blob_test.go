package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"testing"
	"time"

	"gocloud.dev/blob/memblob"
)

func TestNewBlobSyncAdapter_NilBucketFailsFast(t *testing.T) {
	adapter, err := NewBlobSyncAdapter(nil, "mind-1")
	if err == nil {
		t.Fatalf("expected error for nil bucket, got nil")
	}
	if adapter != nil {
		t.Fatalf("expected nil adapter on error, got %v", adapter)
	}
}

func TestBlobSyncAdapter_ImplementsRemoteStore(t *testing.T) {
	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()

	adapter, err := NewBlobSyncAdapter(bucket, "mind-1")
	if err != nil {
		t.Fatalf("NewBlobSyncAdapter failed: %v", err)
	}

	var _ RemoteStore = adapter
}

func TestBlobSyncAdapter_ObjectLifecycleAndDeduplication(t *testing.T) {
	ctx := context.Background()
	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()

	adapter, err := NewBlobSyncAdapter(bucket, "/mind-1/")
	if err != nil {
		t.Fatalf("NewBlobSyncAdapter failed: %v", err)
	}

	content := []byte("# Hello BrainDump\nSome note content.")
	sum := sha256.Sum256(content)
	key := hex.EncodeToString(sum[:])

	exists, err := adapter.ObjectExists(ctx, key)
	if err != nil {
		t.Fatalf("ObjectExists failed: %v", err)
	}
	if exists {
		t.Fatalf("expected object not to exist before PutObject")
	}

	if _, err := adapter.GetObject(ctx, key); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("expected ErrObjectNotFound, got %v", err)
	}

	if err := adapter.PutObject(ctx, key, content); err != nil {
		t.Fatalf("PutObject failed: %v", err)
	}

	// Verify content-addressed layout under <prefix>/objects/<sha256>
	rawExists, err := bucket.Exists(ctx, "mind-1/objects/"+key)
	if err != nil {
		t.Fatalf("bucket.Exists failed: %v", err)
	}
	if !rawExists {
		t.Fatalf("expected blob at mind-1/objects/%s", key)
	}

	exists, err = adapter.ObjectExists(ctx, key)
	if err != nil {
		t.Fatalf("ObjectExists failed: %v", err)
	}
	if !exists {
		t.Fatalf("expected object to exist after PutObject")
	}

	got, err := adapter.GetObject(ctx, key)
	if err != nil {
		t.Fatalf("GetObject failed: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("GetObject mismatch: got %q, want %q", got, content)
	}

	// Deduplication: re-putting identical key must not re-upload.
	attrsBefore, err := bucket.Attributes(ctx, "mind-1/objects/"+key)
	if err != nil {
		t.Fatalf("bucket.Attributes failed: %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	if err := adapter.PutObject(ctx, key, content); err != nil {
		t.Fatalf("second PutObject failed: %v", err)
	}
	attrsAfter, err := bucket.Attributes(ctx, "mind-1/objects/"+key)
	if err != nil {
		t.Fatalf("bucket.Attributes after second PutObject failed: %v", err)
	}
	if !attrsBefore.ModTime.Equal(attrsAfter.ModTime) {
		t.Fatalf("expected ModTime unchanged on duplicate PutObject (before=%v, after=%v)", attrsBefore.ModTime, attrsAfter.ModTime)
	}

	// DeleteObject removes the object and is idempotent.
	if err := adapter.DeleteObject(ctx, key); err != nil {
		t.Fatalf("DeleteObject failed: %v", err)
	}
	exists, err = adapter.ObjectExists(ctx, key)
	if err != nil {
		t.Fatalf("ObjectExists after delete failed: %v", err)
	}
	if exists {
		t.Fatalf("expected object not to exist after DeleteObject")
	}
	if err := adapter.DeleteObject(ctx, key); err != nil {
		t.Fatalf("idempotent DeleteObject failed: %v", err)
	}
}

func TestBlobSyncAdapter_ManifestCAS(t *testing.T) {
	ctx := context.Background()
	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()

	adapter, err := NewBlobSyncAdapter(bucket, "")
	if err != nil {
		t.Fatalf("NewBlobSyncAdapter failed: %v", err)
	}

	// Empty remote returns empty manifest + "" + nil
	m0, etag0, err := adapter.GetManifest(ctx)
	if err != nil {
		t.Fatalf("GetManifest on empty bucket failed: %v", err)
	}
	if etag0 != "" {
		t.Fatalf("expected empty etag on empty remote, got %q", etag0)
	}
	if len(m0.Files) != 0 || m0.Version != 0 {
		t.Fatalf("expected empty manifest, got %+v", m0)
	}

	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	m1 := RemoteManifest{
		Version:   1,
		UpdatedAt: now,
		Files: map[string]RemoteFileEntry{
			"notes/hello.md": {
				ObjectKey: "abc123",
				SHA256:    "abc123",
				SizeBytes: 42,
				UpdatedAt: now,
			},
		},
	}

	// Initial CAS with expectedETag == "" succeeds.
	etag1, err := adapter.PutManifestCAS(ctx, m1, "")
	if err != nil {
		t.Fatalf("initial PutManifestCAS failed: %v", err)
	}
	if etag1 == "" {
		t.Fatalf("expected non-empty etag1")
	}

	// Second PutManifestCAS with expectedETag == "" must fail with ErrManifestConflict.
	if _, err := adapter.PutManifestCAS(ctx, m1, ""); !errors.Is(err, ErrManifestConflict) {
		t.Fatalf("expected ErrManifestConflict when manifest already exists, got %v", err)
	}

	// GetManifest returns stored manifest and matching etag1.
	gotM1, gotEtag1, err := adapter.GetManifest(ctx)
	if err != nil {
		t.Fatalf("GetManifest failed: %v", err)
	}
	if gotEtag1 != etag1 {
		t.Fatalf("expected etag %q, got %q", etag1, gotEtag1)
	}
	if gotM1.Version != 1 || gotM1.Files["notes/hello.md"].SHA256 != "abc123" {
		t.Fatalf("unexpected manifest content: %+v", gotM1)
	}

	// Update with matching etag1 succeeds and produces etag2.
	m2 := RemoteManifest{
		Version:   2,
		UpdatedAt: now.Add(time.Minute),
		Files: map[string]RemoteFileEntry{
			"notes/hello.md": {
				ObjectKey: "def456",
				SHA256:    "def456",
				SizeBytes: 84,
				UpdatedAt: now.Add(time.Minute),
			},
		},
	}
	etag2, err := adapter.PutManifestCAS(ctx, m2, etag1)
	if err != nil {
		t.Fatalf("PutManifestCAS with valid etag1 failed: %v", err)
	}
	if etag2 == "" || etag2 == etag1 {
		t.Fatalf("expected new distinct etag2, got %q (etag1=%q)", etag2, etag1)
	}

	// Stale etag1 must fail with ErrManifestConflict and not overwrite m2.
	mStale := RemoteManifest{Version: 99, UpdatedAt: now.Add(2 * time.Minute)}
	if _, err := adapter.PutManifestCAS(ctx, mStale, etag1); !errors.Is(err, ErrManifestConflict) {
		t.Fatalf("expected ErrManifestConflict for stale etag, got %v", err)
	}

	gotM2, gotEtag2, err := adapter.GetManifest(ctx)
	if err != nil {
		t.Fatalf("GetManifest after conflict failed: %v", err)
	}
	if gotEtag2 != etag2 || gotM2.Version != 2 {
		t.Fatalf("expected manifest v2 preserved, got v%d etag=%q", gotM2.Version, gotEtag2)
	}
}

func TestBlobSyncAdapter_PutManifestCAS_DeletedManifestReturnsConflict(t *testing.T) {
	ctx := context.Background()
	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()

	adapter, err := NewBlobSyncAdapter(bucket, "mind-cas-del")
	if err != nil {
		t.Fatal(err)
	}

	m1 := RemoteManifest{Version: 1, Files: map[string]RemoteFileEntry{}}
	etag1, err := adapter.PutManifestCAS(ctx, m1, "")
	if err != nil {
		t.Fatal(err)
	}

	if err := bucket.Delete(ctx, "mind-cas-del/manifest.json"); err != nil {
		t.Fatal(err)
	}

	m2 := RemoteManifest{Version: 2, Files: map[string]RemoteFileEntry{}}
	if _, err := adapter.PutManifestCAS(ctx, m2, etag1); !errors.Is(err, ErrManifestConflict) {
		t.Fatalf("expected ErrManifestConflict when remote manifest was deleted, got %v", err)
	}
}

func TestBlobSyncAdapter_PutManifestCAS_ConcurrentAdapters(t *testing.T) {
	ctx := context.Background()
	bucket := memblob.OpenBucket(nil)
	defer bucket.Close()

	adapterA, err := NewBlobSyncAdapter(bucket, "mind-cas-race")
	if err != nil {
		t.Fatal(err)
	}
	adapterB, err := NewBlobSyncAdapter(bucket, "mind-cas-race")
	if err != nil {
		t.Fatal(err)
	}

	etag0, err := adapterA.PutManifestCAS(ctx, RemoteManifest{Version: 1}, "")
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i, ad := range []*BlobSyncAdapter{adapterA, adapterB} {
		wg.Add(1)
		go func(idx int, a *BlobSyncAdapter) {
			defer wg.Done()
			_, putErr := a.PutManifestCAS(ctx, RemoteManifest{Version: idx + 2}, etag0)
			results <- putErr
		}(i, ad)
	}
	wg.Wait()
	close(results)

	var successes, conflicts int
	for r := range results {
		switch {
		case r == nil:
			successes++
		case errors.Is(r, ErrManifestConflict):
			conflicts++
		default:
			t.Fatalf("unexpected CAS error: %v", r)
		}
	}
	if successes == 0 {
		t.Fatalf("expected at least one adapter to succeed")
	}
	if successes+conflicts != 2 {
		t.Fatalf("expected 2 outcomes, got successes=%d conflicts=%d", successes, conflicts)
	}
}
