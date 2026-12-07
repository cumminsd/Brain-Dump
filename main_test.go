package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darin/braindump/internal/config"
)

func TestWatchShutdownSignal_CallsQuitOnCancel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	defer close(done)

	var quitCalls atomic.Int32
	quitCh := make(chan struct{})
	go watchShutdownSignal(ctx, done, slog.New(slog.NewTextHandler(io.Discard, nil)), func() {
		quitCalls.Add(1)
		close(quitCh)
	})

	cancel()
	select {
	case <-quitCh:
	case <-time.After(time.Second):
		t.Fatal("expected quit callback to be invoked on context cancellation")
	}
	if got := quitCalls.Load(); got != 1 {
		t.Fatalf("expected 1 quit call, got %d", got)
	}
}

func TestWatchShutdownSignal_ExitsWithoutQuitWhenDone(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})

	var quitCalls atomic.Int32
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		watchShutdownSignal(ctx, done, slog.New(slog.NewTextHandler(io.Discard, nil)), func() {
			quitCalls.Add(1)
		})
	}()

	close(done)
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("expected watchShutdownSignal to exit when done closes")
	}
	if got := quitCalls.Load(); got != 0 {
		t.Fatalf("expected 0 quit calls on normal exit, got %d", got)
	}
}

func TestStartTrackedUpdateCheck_TracksAndCancels(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	started := make(chan struct{})
	canceled := make(chan struct{})

	startTrackedUpdateCheck(ctx, &wg, slog.New(slog.NewTextHandler(io.Discard, nil)), func(checkCtx context.Context) error {
		close(started)
		<-checkCtx.Done()
		close(canceled)
		return checkCtx.Err()
	})

	<-started
	cancel()

	waitDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(waitDone)
	}()

	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("expected update check context to be canceled")
	}
	select {
	case <-waitDone:
	case <-time.After(time.Second):
		t.Fatal("expected WaitGroup to finish after update check cancellation")
	}
}

func TestInitAppLogger_WritesPersistentLogFile(t *testing.T) {
	t.Parallel()
	appDir := t.TempDir()
	logger, closeFn := initAppLogger(appDir, "info")
	logger.Info("hello persistent log", "component", "test")
	closeFn()

	data, err := os.ReadFile(filepath.Join(appDir, "logs", "braindump.log"))
	if err != nil {
		t.Fatalf("read persistent log file: %v", err)
	}
	if !strings.Contains(string(data), "hello persistent log") {
		t.Fatalf("expected log message in file, got %q", string(data))
	}
}

func TestLogStartupBanner_LogsNonSecretConfig(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	logStartupBanner(logger, config.AppConfig{
		LogLevel:        "debug",
		AppDataDir:      "/tmp/app",
		DefaultMindsDir: "/tmp/minds",
	})
	out := buf.String()
	for _, want := range []string{"braindump starting", "logLevel=debug", "appDataDir=/tmp/app", "defaultMindsDir=/tmp/minds"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in startup banner %q", want, out)
		}
	}
}
