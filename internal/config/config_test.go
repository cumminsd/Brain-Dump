package config_test

import (
	"errors"
	"testing"

	"github.com/darin/braindump/internal/config"
)

func TestAppConfig_Validate_FailFast(t *testing.T) {
	t.Parallel()

	validBase := func() config.AppConfig {
		return config.AppConfig{
			AppDataDir:      "/var/lib/braindump",
			DefaultMindsDir: "/home/user/Minds",
			LogLevel:        "info",
		}
	}

	tests := []struct {
		name      string
		mutate    func(*config.AppConfig)
		wantField string
	}{
		{
			name:      "missing AppDataDir fails fast",
			mutate:    func(c *config.AppConfig) { c.AppDataDir = "   " },
			wantField: "AppDataDir",
		},
		{
			name:      "missing DefaultMindsDir fails fast",
			mutate:    func(c *config.AppConfig) { c.DefaultMindsDir = "" },
			wantField: "DefaultMindsDir",
		},
		{
			name:      "invalid LogLevel fails fast without fallback",
			mutate:    func(c *config.AppConfig) { c.LogLevel = "verbose-magic" },
			wantField: "LogLevel",
		},
		{
			name: "sync enabled without SyncBucketURL fails fast",
			mutate: func(c *config.AppConfig) {
				c.SyncEnabled = true
				c.SyncBucketURL = ""
			},
			wantField: "SyncBucketURL",
		},
		{
			name: "E2EE enabled without E2EEKeyID fails fast",
			mutate: func(c *config.AppConfig) {
				c.E2EEEnabled = true
				c.E2EEKeyID = ""
			},
			wantField: "E2EEKeyID",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := validBase()
			tc.mutate(&cfg)

			err := cfg.Validate()
			if err == nil {
				t.Fatalf("expected FatalConfigError for %s, got nil", tc.wantField)
			}

			var cfgErr *config.FatalConfigError
			if !errors.As(err, &cfgErr) {
				t.Fatalf("expected *config.FatalConfigError, got %T (%v)", err, err)
			}
			if cfgErr.Field != tc.wantField {
				t.Fatalf("expected field %q, got %q", tc.wantField, cfgErr.Field)
			}
		})
	}

	t.Run("valid configuration succeeds", func(t *testing.T) {
		t.Parallel()
		cfg := validBase()
		cfg.SyncEnabled = true
		cfg.SyncBucketURL = "s3://work-mind-bucket?region=us-west-2"
		cfg.E2EEEnabled = true
		cfg.E2EEKeyID = "mind_work_master_key"

		if err := cfg.Validate(); err != nil {
			t.Fatalf("expected nil error, got %v", err)
		}
	})
}
