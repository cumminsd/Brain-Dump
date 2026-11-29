package config_test

import (
	"errors"
	"path/filepath"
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

func okDir(dir string) func() (string, error) {
	return func() (string, error) { return dir, nil }
}

func failDir(err error) func() (string, error) {
	return func() (string, error) { return "", err }
}

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDesktopConfigWith(t *testing.T) {
	t.Parallel()

	boom := errors.New("boom")

	t.Run("success defaults log level to info", func(t *testing.T) {
		t.Parallel()
		cfg, err := config.LoadDesktopConfigWith(okDir("/cfg"), okDir("/home/u"), envMap(nil))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.AppDataDir != filepath.Join("/cfg", "braindump") {
			t.Fatalf("AppDataDir = %q", cfg.AppDataDir)
		}
		if cfg.DefaultMindsDir != filepath.Join("/home/u", "BrainDumpMinds") {
			t.Fatalf("DefaultMindsDir = %q", cfg.DefaultMindsDir)
		}
		if cfg.LogLevel != "info" {
			t.Fatalf("LogLevel = %q, want info", cfg.LogLevel)
		}
	})

	t.Run("honours BRAINDUMP_LOG_LEVEL", func(t *testing.T) {
		t.Parallel()
		cfg, err := config.LoadDesktopConfigWith(okDir("/cfg"), okDir("/home/u"), envMap(map[string]string{"BRAINDUMP_LOG_LEVEL": "debug"}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.LogLevel != "debug" {
			t.Fatalf("LogLevel = %q, want debug", cfg.LogLevel)
		}
	})

	failures := []struct {
		name      string
		cfgDir    func() (string, error)
		homeDir   func() (string, error)
		env       map[string]string
		wantField string
	}{
		{"config dir error", failDir(boom), okDir("/home/u"), nil, "AppDataDir"},
		{"config dir blank", okDir("  "), okDir("/home/u"), nil, "AppDataDir"},
		{"home dir error", okDir("/cfg"), failDir(boom), nil, "DefaultMindsDir"},
		{"home dir blank", okDir("/cfg"), okDir(""), nil, "DefaultMindsDir"},
		{"invalid log level", okDir("/cfg"), okDir("/home/u"), map[string]string{"BRAINDUMP_LOG_LEVEL": "loud"}, "LogLevel"},
	}
	for _, tc := range failures {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := config.LoadDesktopConfigWith(tc.cfgDir, tc.homeDir, envMap(tc.env))
			var cfgErr *config.FatalConfigError
			if !errors.As(err, &cfgErr) {
				t.Fatalf("expected *FatalConfigError, got %T (%v)", err, err)
			}
			if cfgErr.Field != tc.wantField {
				t.Fatalf("field = %q, want %q", cfgErr.Field, tc.wantField)
			}
		})
	}
}

func TestLoadDesktopConfig_UsesOSResolvers(t *testing.T) {
	t.Setenv("BRAINDUMP_LOG_LEVEL", "warn")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	cfg, err := config.LoadDesktopConfig()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.LogLevel != "warn" {
		t.Fatalf("LogLevel = %q, want warn", cfg.LogLevel)
	}
}
