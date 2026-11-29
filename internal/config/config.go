package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// FatalConfigError is returned when required startup configuration is missing or invalid.
type FatalConfigError struct {
	Field  string
	Reason string
}

func (e *FatalConfigError) Error() string {
	return fmt.Sprintf("fatal configuration error [%s]: %s", e.Field, e.Reason)
}

// AppConfig holds validated application bootstrap configuration.
type AppConfig struct {
	AppDataDir      string
	DefaultMindsDir string
	LogLevel        string
	SyncEnabled     bool
	SyncBucketURL   string
	E2EEEnabled     bool
	E2EEKeyID       string
}

// Validate enforces fail-fast startup rules without silent defaults or fallbacks.
func (c AppConfig) Validate() error {
	if strings.TrimSpace(c.AppDataDir) == "" {
		return &FatalConfigError{Field: "AppDataDir", Reason: "required directory path is empty"}
	}
	if strings.TrimSpace(c.DefaultMindsDir) == "" {
		return &FatalConfigError{Field: "DefaultMindsDir", Reason: "required directory path is empty"}
	}

	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return &FatalConfigError{
			Field:  "LogLevel",
			Reason: fmt.Sprintf("unsupported log level %q (must be debug, info, warn, or error)", c.LogLevel),
		}
	}

	if c.SyncEnabled && strings.TrimSpace(c.SyncBucketURL) == "" {
		return &FatalConfigError{Field: "SyncBucketURL", Reason: "required when SyncEnabled is true"}
	}

	if c.E2EEEnabled && strings.TrimSpace(c.E2EEKeyID) == "" {
		return &FatalConfigError{Field: "E2EEKeyID", Reason: "required when E2EEEnabled is true"}
	}

	return nil
}

// LoadDesktopConfig resolves explicit OS directories at the composition root.
func LoadDesktopConfig() (AppConfig, error) {
	return LoadDesktopConfigWith(os.UserConfigDir, os.UserHomeDir, os.Getenv)
}

// LoadDesktopConfigWith builds the desktop configuration from injected OS resolvers.
func LoadDesktopConfigWith(
	userConfigDir, userHomeDir func() (string, error),
	getenv func(string) string,
) (AppConfig, error) {
	cfgDir, err := userConfigDir()
	if err != nil || strings.TrimSpace(cfgDir) == "" {
		return AppConfig{}, &FatalConfigError{Field: "AppDataDir", Reason: "unable to resolve OS user config directory"}
	}
	homeDir, err := userHomeDir()
	if err != nil || strings.TrimSpace(homeDir) == "" {
		return AppConfig{}, &FatalConfigError{Field: "DefaultMindsDir", Reason: "unable to resolve OS user home directory"}
	}

	logLevel := getenv("BRAINDUMP_LOG_LEVEL")
	if logLevel == "" {
		logLevel = "info"
	}

	cfg := AppConfig{
		AppDataDir:      filepath.Join(cfgDir, "braindump"),
		DefaultMindsDir: filepath.Join(homeDir, "BrainDumpMinds"),
		LogLevel:        logLevel,
	}
	if err := cfg.Validate(); err != nil {
		return AppConfig{}, err
	}
	return cfg, nil
}
