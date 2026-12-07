package remote

import (
	"context"
	"strings"
	"testing"

	"github.com/darin/braindump/internal/testkit"
)

func TestOpenAzureBucketWithSecrets_ValidatesAccountContainerAndSASToken(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cases := []struct {
		name      string
		account   string
		bucketURL string
		token     string
		wantSub   string
	}{
		{
			name:      "invalid account uppercase",
			account:   "BadAccount",
			bucketURL: "azblob://valid-container",
			token:     "sv=2021-06-08&sig=abc",
			wantSub:   "account",
		},
		{
			name:      "invalid account too short",
			account:   "ab",
			bucketURL: "azblob://valid-container",
			token:     "sv=2021-06-08&sig=abc",
			wantSub:   "account",
		},
		{
			name:      "invalid account punctuation",
			account:   "bad.account",
			bucketURL: "azblob://valid-container",
			token:     "sv=2021-06-08&sig=abc",
			wantSub:   "account",
		},
		{
			name:      "invalid container leading hyphen",
			account:   "validaccount123",
			bucketURL: "azblob://-bad-container",
			token:     "sv=2021-06-08&sig=abc",
			wantSub:   "container",
		},
		{
			name:      "invalid container uppercase",
			account:   "validaccount123",
			bucketURL: "azblob://BadContainer",
			token:     "sv=2021-06-08&sig=abc",
			wantSub:   "container",
		},
		{
			name:      "sas token with fragment",
			account:   "validaccount123",
			bucketURL: "azblob://valid-container",
			token:     "sv=2021-06-08&sig=abc#evil",
			wantSub:   "SAS",
		},
		{
			name:      "sas token with whitespace",
			account:   "validaccount123",
			bucketURL: "azblob://valid-container",
			token:     "sv=2021-06-08 sig=abc",
			wantSub:   "SAS",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			secrets := testkit.NewFakeSecretStore(map[string]string{
				syncTokenSecretKey("mind_1"): tc.token,
			})
			_, err := openAzureBucketWithSecrets(ctx, "mind_1", tc.bucketURL, storedSyncTarget{
				BucketOrRepo:   tc.bucketURL,
				RegionOrBranch: tc.account,
			}, secrets)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantSub)) {
				t.Fatalf("error %q does not mention %q", err.Error(), tc.wantSub)
			}
		})
	}
}
