package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/darin/braindump/internal/config"
	"github.com/darin/braindump/internal/session"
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
		t.Fatal("expected WaitGroup to finish")
	}
}

func TestStartPeriodicUpdateChecks_RunsImmediatelyAndPeriodically(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var wg sync.WaitGroup
	var calls atomic.Int32
	threeCalls := make(chan struct{})

	startPeriodicUpdateChecks(ctx, &wg, 10*time.Millisecond, slog.New(slog.NewTextHandler(io.Discard, nil)), func(context.Context) error {
		if calls.Add(1) == 3 {
			close(threeCalls)
		}
		return nil
	})

	select {
	case <-threeCalls:
	case <-time.After(time.Second):
		t.Fatalf("expected at least 3 periodic update checks, got %d", calls.Load())
	}

	cancel()
	waitDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-time.After(time.Second):
		t.Fatal("expected periodic update checker to stop on cancel")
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

func TestWatchShutdownSignal_DoesNotQuitWhenDoneClosedBeforeCancel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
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
	cancel()
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("expected watchShutdownSignal to exit")
	}
	if got := quitCalls.Load(); got != 0 {
		t.Fatalf("expected 0 re-entrant quit calls when done closes before cancel, got %d", got)
	}
}

func TestWailsWindowDriver_HandleDetachedWindowClosing_OnlyFiresWhenTracked(t *testing.T) {
	t.Parallel()

	t.Run("user close invokes onDetachedClosed", func(t *testing.T) {
		t.Parallel()
		d := newWailsWindowDriver()
		d.windows["undock-1"] = nil

		closedCh := make(chan string, 1)
		d.setDetachedClosedHandler(func(id string) {
			closedCh <- id
		})

		d.handleDetachedWindowClosing("undock-1", nil)
		select {
		case got := <-closedCh:
			if got != "undock-1" {
				t.Fatalf("expected undock-1, got %q", got)
			}
		case <-time.After(time.Second):
			t.Fatal("expected onDetachedClosed to be called")
		}
	})

	t.Run("programmatic CloseWindow skips onDetachedClosed", func(t *testing.T) {
		t.Parallel()
		d := newWailsWindowDriver()
		d.windows["undock-2"] = nil

		var called atomic.Int32
		d.setDetachedClosedHandler(func(string) {
			called.Add(1)
		})

		if err := d.CloseWindow(context.Background(), "undock-2"); err != nil {
			t.Fatalf("CloseWindow: %v", err)
		}
		d.handleDetachedWindowClosing("undock-2", nil)
		time.Sleep(30 * time.Millisecond)
		if got := called.Load(); got != 0 {
			t.Fatalf("expected 0 onDetachedClosed calls after programmatic CloseWindow, got %d", got)
		}
	})
}

func TestNormalizeSnapshotSize_RejectsSubMinimumGTKSize(t *testing.T) {
	t.Parallel()

	// 1x1 unmapped GTK4 size with valid previous geometry preserves previous size.
	w, h, ok := normalizeSnapshotSize(2036, 181, 1, 1, session.WindowGeometry{Width: 960, Height: 720})
	if !ok || w != 960 || h != 720 {
		t.Fatalf("expected 960x720 preserved, got %dx%d ok=%v", w, h, ok)
	}

	// 1x1 unmapped GTK4 size without valid previous geometry is rejected.
	if _, _, ok := normalizeSnapshotSize(2036, 181, 1, 1, session.WindowGeometry{}); ok {
		t.Fatal("expected 1x1 without valid prev to be rejected")
	}

	// Valid size passes through.
	w, h, ok = normalizeSnapshotSize(100, 100, 800, 600, session.WindowGeometry{Width: 960, Height: 720})
	if !ok || w != 800 || h != 600 {
		t.Fatalf("expected 800x600, got %dx%d ok=%v", w, h, ok)
	}
}

type fakeMindAssetReader struct {
	htmlData  []byte
	audioData []byte
	err       error
}

func (f fakeMindAssetReader) ReadHTMLAssetBytes(context.Context, string) ([]byte, error) {
	return f.htmlData, f.err
}

func (f fakeMindAssetReader) ReadAudioAssetBytes(context.Context, string) ([]byte, error) {
	return f.audioData, f.err
}

func TestNewMindAssetHandler_ServesAudioWithRangeSupport(t *testing.T) {
	t.Parallel()

	payload := []byte("0123456789abcdef")
	h := newMindAssetHandler(http.NotFoundHandler(), fakeMindAssetReader{audioData: payload})

	req := httptest.NewRequest(http.MethodGet, "/__mind_audio__?path=assets/audio/test.flac", nil)
	req.Header.Set("Range", "bytes=4-7")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content, got %d (%s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "audio/flac" {
		t.Fatalf("expected Content-Type audio/flac, got %q", ct)
	}
	if got := rec.Body.String(); got != "4567" {
		t.Fatalf("expected range body %q, got %q", "4567", got)
	}
}
