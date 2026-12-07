package remote_test

import (
	"context"
	"strings"
	"testing"
	"time"

	remoteadapter "github.com/darin/braindump/internal/adapters/remote"
	"github.com/darin/braindump/internal/mind"
	"github.com/darin/braindump/internal/testkit"
)

func TestNewDefaultRemoteStoreFactory_NilClockFailsFast(t *testing.T) {
	t.Parallel()
	factory := remoteadapter.NewDefaultRemoteStoreFactory(nil)
	if _, _, err := factory(context.Background(), "m1", t.TempDir(), mind.SyncConfig{
		Provider: mind.SyncProviderS3,
		Target:   `{"bucketOrRepo":"b"}`,
	}, testkit.NewFakeSecretStore(nil)); err == nil {
		t.Fatal("expected error when clock is nil")
	}
}

func TestDefaultRemoteStoreFactory_S3Credentials(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	factory := remoteadapter.NewDefaultRemoteStoreFactory(clock)

	cfg := mind.SyncConfig{
		Enabled:  true,
		Provider: mind.SyncProviderS3,
		Target:   `{"bucketOrRepo":"my-bucket","regionOrBranch":"us-east-1","prefix":"BrainDump/m1"}`,
	}

	onlyAccess := testkit.NewFakeSecretStore(map[string]string{
		"braindump/mind/m1/sync_token": "AKIA_ONLY",
	})
	if _, _, err := factory(ctx, "m1", t.TempDir(), cfg, onlyAccess); err == nil {
		t.Fatal("expected error when S3 Access Key is set without Secret Key")
	}

	both := testkit.NewFakeSecretStore(map[string]string{
		"braindump/mind/m1/sync_token":  "AKIA_TEST",
		"braindump/mind/m1/sync_secret": "SECRET_TEST",
	})
	store, closeFn, err := factory(ctx, "m1", t.TempDir(), cfg, both)
	if err != nil {
		t.Fatalf("factory with static S3 creds: %v", err)
	}
	if store == nil {
		t.Fatal("expected non-nil RemoteStore")
	}
	if closeFn != nil {
		_ = closeFn()
	}
}

func TestDefaultRemoteStoreFactory_AzureCredentials(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	factory := remoteadapter.NewDefaultRemoteStoreFactory(clock)

	cfg := mind.SyncConfig{
		Enabled:  true,
		Provider: mind.SyncProviderAzure,
		Target:   `{"bucketOrRepo":"mycontainer","regionOrBranch":"myaccount","prefix":"BrainDump/m1"}`,
	}
	secrets := testkit.NewFakeSecretStore(map[string]string{
		"braindump/mind/m1/sync_token": "dGVzdGtleQ==",
	})
	store, closeFn, err := factory(ctx, "m1", t.TempDir(), cfg, secrets)
	if err != nil {
		t.Fatalf("factory azure: %v", err)
	}
	if store == nil {
		t.Fatal("expected non-nil Azure RemoteStore")
	}
	if closeFn != nil {
		_ = closeFn()
	}

	badCfg := mind.SyncConfig{
		Enabled:  true,
		Provider: mind.SyncProviderAzure,
		Target:   `{"bucketOrRepo":"mycontainer","regionOrBranch":"INVALID_ACCOUNT","prefix":"BrainDump/m1"}`,
	}
	if _, _, err := factory(ctx, "m1", t.TempDir(), badCfg, secrets); err == nil {
		t.Fatal("expected error for invalid Azure account name")
	}

	sasBad := testkit.NewFakeSecretStore(map[string]string{
		"braindump/mind/m1/sync_token": "sv=2022-11-02#frag",
	})
	if _, _, err := factory(ctx, "m1", t.TempDir(), cfg, sasBad); err == nil {
		t.Fatal("expected error for SAS token containing #")
	}
}

func TestDefaultRemoteStoreFactory_GCSAndGitBranches(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	factory := remoteadapter.NewDefaultRemoteStoreFactory(clock)

	// GCS: invalid service account JSON fails fast with clear error.
	gcsCfg := mind.SyncConfig{
		Enabled:  true,
		Provider: mind.SyncProviderGCS,
		Target:   `{"bucketOrRepo":"my-gcs-bucket","prefix":"BrainDump/m1"}`,
	}
	badGCSSecrets := testkit.NewFakeSecretStore(map[string]string{
		"braindump/mind/m1/sync_token": "{not-valid-json",
	})
	if _, _, err := factory(ctx, "m1", t.TempDir(), gcsCfg, badGCSSecrets); err == nil || !strings.Contains(err.Error(), "GCS") {
		t.Fatalf("expected GCS JSON parse error, got %v", err)
	}

	// GCS: query/fragment in bucket target is rejected.
	if _, _, err := factory(ctx, "m1", t.TempDir(), mind.SyncConfig{
		Enabled:  true,
		Provider: mind.SyncProviderGCS,
		Target:   `{"bucketOrRepo":"my-bucket?foo=bar"}`,
	}, testkit.NewFakeSecretStore(nil)); err == nil {
		t.Fatal("expected error for GCS bucket with query string")
	}

	// Git: owner/repo shorthand succeeds in constructing GitSyncAdapter.
	gitCfg := mind.SyncConfig{
		Enabled:  true,
		Provider: mind.SyncProviderGit,
		Target:   `{"bucketOrRepo":"octocat/notes","regionOrBranch":""}`,
	}
	gitSecrets := testkit.NewFakeSecretStore(map[string]string{
		"braindump/mind/m1/sync_token": "ghp_test_token",
	})
	store, closeFn, err := factory(ctx, "m1", t.TempDir(), gitCfg, gitSecrets)
	if err != nil {
		t.Fatalf("factory git: %v", err)
	}
	if store == nil {
		t.Fatal("expected non-nil GitSyncAdapter")
	}
	if closeFn != nil {
		_ = closeFn()
	}

	// Git: invalid scheme fails fast.
	if _, _, err := factory(ctx, "m1", t.TempDir(), mind.SyncConfig{
		Enabled:  true,
		Provider: mind.SyncProviderGit,
		Target:   `{"bucketOrRepo":"http://insecure.example.com/repo.git"}`,
	}, gitSecrets); err == nil {
		t.Fatal("expected error for non-https git URL")
	}

	// Unsupported provider fails fast.
	if _, _, err := factory(ctx, "m1", t.TempDir(), mind.SyncConfig{
		Enabled:  true,
		Provider: mind.SyncProvider("dropbox"),
	}, nil); err == nil {
		t.Fatal("expected error for unsupported provider")
	}
}
