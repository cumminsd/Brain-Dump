package recorder

import (
	"context"
	"encoding/binary"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/assets"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

// Compile-time check that *Service satisfies assets.ActiveRecordingProvider.
var _ assets.ActiveRecordingProvider = (*Service)(nil)

type fakeCaptureSession struct {
	mic     []int16
	speaker []int16
	stopErr error
	stopped bool
}

func (f *fakeCaptureSession) Stop() ([]int16, []int16, error) {
	f.stopped = true
	if f.stopErr != nil {
		return nil, nil, f.stopErr
	}
	return f.mic, f.speaker, nil
}

type fakeCaptureDriver struct {
	mu          sync.Mutex
	session     CaptureSession
	startErr    error
	lastRate    int
	startCalled int
}

func (d *fakeCaptureDriver) StartCapture(_ context.Context, sampleRate int) (CaptureSession, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.startCalled++
	d.lastRate = sampleRate
	if d.startErr != nil {
		return nil, d.startErr
	}
	if d.session == nil {
		d.session = &fakeCaptureSession{}
	}
	return d.session, nil
}

func newTestDeps(t *testing.T, driver AudioCaptureDriver) (Deps, *testkit.InMemoryMindFS, *testkit.FixedClock, *testkit.InMemoryEventBus) {
	t.Helper()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 14, 30, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)
	bus := testkit.NewInMemoryEventBus()
	return Deps{
		MindFS:        fs,
		CaptureDriver: driver,
		Clock:         clock,
		EventBus:      bus,
		SampleRate:    16000,
	}, fs, clock, bus
}

func TestNewService_FailFastOnNilDeps(t *testing.T) {
	driver := &fakeCaptureDriver{}
	base, _, _, _ := newTestDeps(t, driver)

	cases := []struct {
		name    string
		mutate  func(*Deps)
		wantErr error
	}{
		{"nil MindFS", func(d *Deps) { d.MindFS = nil }, ErrNilMindFS},
		{"nil CaptureDriver", func(d *Deps) { d.CaptureDriver = nil }, ErrNilCaptureDriver},
		{"nil Clock", func(d *Deps) { d.Clock = nil }, ErrNilClock},
		{"nil EventBus", func(d *Deps) { d.EventBus = nil }, ErrNilEventBus},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps := base
			tc.mutate(&deps)
			svc, err := NewService(deps)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("NewService() error = %v, want %v", err, tc.wantErr)
			}
			if svc != nil {
				t.Fatalf("NewService() returned non-nil service on error")
			}
		})
	}
}

func TestEncodeDualChannelWAV_ValidHeaderAndInterleaving(t *testing.T) {
	mic := []int16{1000, -1000, 32767}
	speaker := []int16{-500, 250} // shorter than mic; last frame speaker padded with 0

	wav, err := EncodeDualChannelWAV(mic, speaker, 16000)
	if err != nil {
		t.Fatalf("EncodeDualChannelWAV() error = %v", err)
	}

	const headerLen = 44
	const frameCount = 3
	const expectedDataBytes = frameCount * 4
	if len(wav) != headerLen+expectedDataBytes {
		t.Fatalf("len(wav) = %d, want %d", len(wav), headerLen+expectedDataBytes)
	}

	if string(wav[0:4]) != "RIFF" {
		t.Fatalf("chunk ID = %q, want RIFF", string(wav[0:4]))
	}
	if got := binary.LittleEndian.Uint32(wav[4:8]); got != uint32(36+expectedDataBytes) {
		t.Fatalf("RIFF size = %d, want %d", got, 36+expectedDataBytes)
	}
	if string(wav[8:12]) != "WAVE" {
		t.Fatalf("format = %q, want WAVE", string(wav[8:12]))
	}
	if string(wav[12:16]) != "fmt " {
		t.Fatalf("subchunk1 ID = %q, want 'fmt '", string(wav[12:16]))
	}
	if got := binary.LittleEndian.Uint32(wav[16:20]); got != 16 {
		t.Fatalf("subchunk1 size = %d, want 16", got)
	}
	if got := binary.LittleEndian.Uint16(wav[20:22]); got != 1 {
		t.Fatalf("audio format = %d, want 1 (PCM)", got)
	}
	if got := binary.LittleEndian.Uint16(wav[22:24]); got != 2 {
		t.Fatalf("channels = %d, want 2", got)
	}
	if got := binary.LittleEndian.Uint32(wav[24:28]); got != 16000 {
		t.Fatalf("sample rate = %d, want 16000", got)
	}
	if got := binary.LittleEndian.Uint32(wav[28:32]); got != 16000*4 {
		t.Fatalf("byte rate = %d, want %d", got, 16000*4)
	}
	if got := binary.LittleEndian.Uint16(wav[32:34]); got != 4 {
		t.Fatalf("block align = %d, want 4", got)
	}
	if got := binary.LittleEndian.Uint16(wav[34:36]); got != 16 {
		t.Fatalf("bits per sample = %d, want 16", got)
	}
	if string(wav[36:40]) != "data" {
		t.Fatalf("subchunk2 ID = %q, want data", string(wav[36:40]))
	}
	if got := binary.LittleEndian.Uint32(wav[40:44]); got != expectedDataBytes {
		t.Fatalf("data size = %d, want %d", got, expectedDataBytes)
	}

	// Verify interleaved samples: (Ch0: mic[i], Ch1: speaker[i]).
	wantFrames := [][2]int16{
		{1000, -500},
		{-1000, 250},
		{32767, 0},
	}
	for i, want := range wantFrames {
		off := headerLen + i*4
		ch0 := int16(binary.LittleEndian.Uint16(wav[off : off+2]))
		ch1 := int16(binary.LittleEndian.Uint16(wav[off+2 : off+4]))
		if ch0 != want[0] || ch1 != want[1] {
			t.Fatalf("frame %d = (%d, %d), want (%d, %d)", i, ch0, ch1, want[0], want[1])
		}
	}
}

func TestEncodeDualChannelWAV_InvalidSampleRate(t *testing.T) {
	if _, err := EncodeDualChannelWAV(nil, nil, 0); !errors.Is(err, ErrInvalidSampleRate) {
		t.Fatalf("EncodeDualChannelWAV(0) error = %v, want %v", err, ErrInvalidSampleRate)
	}
	if _, err := EncodeDualChannelWAV(nil, nil, -44100); !errors.Is(err, ErrInvalidSampleRate) {
		t.Fatalf("EncodeDualChannelWAV(-44100) error = %v, want %v", err, ErrInvalidSampleRate)
	}
}

func TestService_StartStopRecording_StandaloneAndEventLinked(t *testing.T) {
	ctx := context.Background()
	session := &fakeCaptureSession{
		mic:     []int16{11, 22, 33, 44},
		speaker: []int16{55, 66, 77, 88},
	}
	driver := &fakeCaptureDriver{session: session}
	deps, fs, clock, bus := newTestDeps(t, driver)

	// Seed an event file to link audio into.
	eventPath := "events/2026-11-29T14-30-00.md"
	eventContent := "---\nid: evt-1\ntitle: \"Design Sync\"\ncreated_at: 2026-11-29T14:30:00Z\n---\n\n# Design Sync\n"
	if err := fs.WriteFileAtomic(ctx, eventPath, []byte(eventContent), ports.WriteScopeEventEngine); err != nil {
		t.Fatalf("seed event failed: %v", err)
	}

	var statuses []RecordingStatus
	var statusMu sync.Mutex
	unsub := bus.Subscribe(TopicRecorderStatus, func(payload any) {
		statusMu.Lock()
		defer statusMu.Unlock()
		if st, ok := payload.(RecordingStatus); ok {
			statuses = append(statuses, st)
		}
	})
	defer unsub()

	svc, err := NewService(deps)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	// Initially inactive.
	if st := svc.Status(); st.Active {
		t.Fatalf("initial Status().Active = true, want false")
	}
	activePaths, err := svc.ActiveRecordingPaths(ctx)
	if err != nil || len(activePaths) != 0 {
		t.Fatalf("initial ActiveRecordingPaths = (%v, %v), want empty", activePaths, err)
	}

	// Start recording linked to eventPath.
	st, err := svc.StartRecording(ctx, eventPath)
	if err != nil {
		t.Fatalf("StartRecording() error = %v", err)
	}
	wantAsset := "assets/audio/2026-11-29T14-30-00.flac"
	if !st.Active || st.AssetPath != wantAsset || st.EventPath != eventPath {
		t.Fatalf("StartRecording() status = %+v, want active with asset %q and event %q", st, wantAsset, eventPath)
	}

	// ActiveRecordingPaths must protect the reserved path while recording.
	activePaths, err = svc.ActiveRecordingPaths(ctx)
	if err != nil {
		t.Fatalf("ActiveRecordingPaths() error = %v", err)
	}
	if len(activePaths) != 1 || activePaths[0] != wantAsset {
		t.Fatalf("ActiveRecordingPaths() = %v, want [%q]", activePaths, wantAsset)
	}

	// Reject concurrent StartRecording.
	if _, err := svc.StartRecording(ctx, ""); !errors.Is(err, ErrRecordingActive) {
		t.Fatalf("second StartRecording() error = %v, want %v", err, ErrRecordingActive)
	}

	// Advance clock by 5 minutes and stop.
	clock.Advance(5 * time.Minute)
	res, err := svc.StopRecording(ctx)
	if err != nil {
		t.Fatalf("StopRecording() error = %v", err)
	}
	if !session.stopped {
		t.Fatalf("expected CaptureSession.Stop() to be called")
	}
	if res.AssetPath != wantAsset || res.EventPath != eventPath {
		t.Fatalf("StopRecording() result = %+v", res)
	}
	if res.Duration != 5*time.Minute {
		t.Fatalf("res.Duration = %v, want 5m", res.Duration)
	}
	if res.SampleCount != 4 || res.SizeBytes <= 0 {
		t.Fatalf("res sample/size = (%d, %d), want (4, >0)", res.SampleCount, res.SizeBytes)
	}

	// Verify FLAC file was persisted in MindFS.
	flacBytes, err := fs.ReadFile(ctx, wantAsset)
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", wantAsset, err)
	}
	if len(flacBytes) != res.SizeBytes || string(flacBytes[:4]) != "fLaC" {
		t.Fatalf("persisted FLAC invalid: len=%d", len(flacBytes))
	}

	// Verify Event frontmatter was updated with audio wikilink.
	updatedEvent, err := fs.ReadFile(ctx, eventPath)
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", eventPath, err)
	}
	wantAudioLine := `audio: "[[assets/audio/2026-11-29T14-30-00.flac]]"`
	if !strings.Contains(string(updatedEvent), wantAudioLine) {
		t.Fatalf("event frontmatter missing %q:\n%s", wantAudioLine, string(updatedEvent))
	}

	// Verify active path cleared and status inactive.
	if st := svc.Status(); st.Active {
		t.Fatalf("Status().Active after Stop = true, want false")
	}
	activePaths, err = svc.ActiveRecordingPaths(ctx)
	if err != nil || len(activePaths) != 0 {
		t.Fatalf("ActiveRecordingPaths after Stop = (%v, %v), want empty", activePaths, err)
	}

	// Verify two status events emitted (active=true, active=false).
	statusMu.Lock()
	defer statusMu.Unlock()
	if len(statuses) != 2 || !statuses[0].Active || statuses[1].Active {
		t.Fatalf("emitted statuses = %+v, want [active=true, active=false]", statuses)
	}
}

func TestService_StopRecording_WhenNotRecording(t *testing.T) {
	deps, _, _, _ := newTestDeps(t, &fakeCaptureDriver{})
	svc, err := NewService(deps)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	if _, err := svc.StopRecording(context.Background()); !errors.Is(err, ErrNotRecording) {
		t.Fatalf("StopRecording() error = %v, want %v", err, ErrNotRecording)
	}
}

func TestService_StartRecording_InvalidEventPath(t *testing.T) {
	deps, _, _, _ := newTestDeps(t, &fakeCaptureDriver{})
	svc, err := NewService(deps)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	if _, err := svc.StartRecording(context.Background(), "notes/meeting.md"); !errors.Is(err, ErrInvalidEventPath) {
		t.Fatalf("StartRecording(non-event path) error = %v, want %v", err, ErrInvalidEventPath)
	}
	if _, err := svc.StartRecording(context.Background(), "../escape.md"); err == nil {
		t.Fatalf("expected error for path traversal")
	}
}

func TestService_StartRecording_DriverFailureDoesNotLockState(t *testing.T) {
	driver := &fakeCaptureDriver{startErr: errors.New("mic unplugged")}
	deps, _, _, _ := newTestDeps(t, driver)
	svc, err := NewService(deps)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	if _, err := svc.StartRecording(context.Background(), ""); err == nil {
		t.Fatalf("expected driver error")
	}
	if svc.Status().Active {
		t.Fatalf("Status().Active should remain false after StartCapture failure")
	}
}

func TestOSCaptureDriver_NoToolsReturnsActionableError(t *testing.T) {
	driver := newOSCaptureDriverWithLookup(func(string) (string, error) {
		return "", errors.New("not found")
	})
	_, err := driver.StartCapture(context.Background(), 16000)
	if err == nil {
		t.Fatalf("expected error when no capture tools are installed")
	}
	if !errors.Is(err, ErrCaptureUnavailable) {
		t.Fatalf("error = %v, want ErrCaptureUnavailable", err)
	}
}

func TestService_NewServiceDefaultsSampleRate(t *testing.T) {
	deps, _, _, _ := newTestDeps(t, &fakeCaptureDriver{})
	deps.SampleRate = 0
	svc, err := NewService(deps)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	status, err := svc.StartRecording(context.Background(), "")
	if err != nil {
		t.Fatalf("StartRecording() error = %v", err)
	}
	if status.SampleRate != DefaultSampleRate {
		t.Fatalf("SampleRate = %d, want %d", status.SampleRate, DefaultSampleRate)
	}
}

func TestService_StartStopRecording_Standalone(t *testing.T) {
	driver := &fakeCaptureDriver{
		session: &fakeCaptureSession{
			mic:     []int16{10, 20},
			speaker: []int16{-10, -20},
		},
	}
	deps, fs, clk, bus := newTestDeps(t, driver)
	svc, err := NewService(deps)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	var statuses []RecordingStatus
	unsub := bus.Subscribe(TopicRecorderStatus, func(payload any) {
		statuses = append(statuses, payload.(RecordingStatus))
	})
	defer unsub()

	status, err := svc.StartRecording(context.Background(), "")
	if err != nil {
		t.Fatalf("StartRecording() error = %v", err)
	}
	if status.EventPath != "" {
		t.Fatalf("EventPath = %q, want empty", status.EventPath)
	}
	clk.Advance(5 * time.Second)
	res, err := svc.StopRecording(context.Background())
	if err != nil {
		t.Fatalf("StopRecording() error = %v", err)
	}
	if res.EventPath != "" || res.Duration != 5*time.Second || res.SampleCount != 2 {
		t.Fatalf("unexpected standalone StopRecording result: %+v", res)
	}
	if _, err := fs.ReadFile(context.Background(), res.AssetPath); err != nil {
		t.Fatalf("expected WAV file %q to exist: %v", res.AssetPath, err)
	}
	if svc.Status().Active {
		t.Fatalf("expected inactive status after StopRecording")
	}
	if len(statuses) != 2 || !statuses[0].Active || statuses[1].Active {
		t.Fatalf("unexpected status events: %+v", statuses)
	}
}

type failingWriteFS struct {
	ports.MindFS
	writeErr error
}

func (f *failingWriteFS) WriteFileAtomic(ctx context.Context, relPath string, data []byte, scope ports.WriteScope) error {
	if f.writeErr != nil {
		return f.writeErr
	}
	return f.MindFS.WriteFileAtomic(ctx, relPath, data, scope)
}

func TestService_StopRecording_ErrorPathsClearActiveState(t *testing.T) {
	t.Run("session stop error", func(t *testing.T) {
		driver := &fakeCaptureDriver{
			session: &fakeCaptureSession{stopErr: errors.New("alsa failed")},
		}
		deps, _, _, bus := newTestDeps(t, driver)
		var statuses []RecordingStatus
		unsub := bus.Subscribe(TopicRecorderStatus, func(payload any) {
			statuses = append(statuses, payload.(RecordingStatus))
		})
		defer unsub()
		svc, _ := NewService(deps)
		if _, err := svc.StartRecording(context.Background(), ""); err != nil {
			t.Fatalf("StartRecording() error = %v", err)
		}
		if _, err := svc.StopRecording(context.Background()); err == nil {
			t.Fatalf("expected session.Stop() error")
		}
		if svc.Status().Active {
			t.Fatalf("expected active state cleared after session.Stop error")
		}
		if len(statuses) != 2 || statuses[1].Active {
			t.Fatalf("expected inactive status event after error, got %+v", statuses)
		}
	})

	t.Run("write wav error", func(t *testing.T) {
		driver := &fakeCaptureDriver{
			session: &fakeCaptureSession{mic: []int16{1}},
		}
		deps, baseFS, _, bus := newTestDeps(t, driver)
		var statuses []RecordingStatus
		unsub := bus.Subscribe(TopicRecorderStatus, func(payload any) {
			statuses = append(statuses, payload.(RecordingStatus))
		})
		defer unsub()
		deps.MindFS = &failingWriteFS{MindFS: baseFS, writeErr: errors.New("disk full")}
		svc, _ := NewService(deps)
		if _, err := svc.StartRecording(context.Background(), ""); err != nil {
			t.Fatalf("StartRecording() error = %v", err)
		}
		if _, err := svc.StopRecording(context.Background()); err == nil {
			t.Fatalf("expected WriteFileAtomic error")
		}
		if svc.Status().Active {
			t.Fatalf("expected active state cleared after write error")
		}
		if len(statuses) != 2 || statuses[1].Active {
			t.Fatalf("expected inactive status event after write error, got %+v", statuses)
		}
	})

	t.Run("link audio in missing event error", func(t *testing.T) {
		driver := &fakeCaptureDriver{
			session: &fakeCaptureSession{mic: []int16{1}},
		}
		deps, _, _, _ := newTestDeps(t, driver)
		svc, _ := NewService(deps)
		if _, err := svc.StartRecording(context.Background(), "events/missing.md"); err != nil {
			t.Fatalf("StartRecording() error = %v", err)
		}
		if _, err := svc.StopRecording(context.Background()); err == nil {
			t.Fatalf("expected linkAudioInEvent error for missing event")
		}
		if svc.Status().Active {
			t.Fatalf("expected active state cleared after linkAudioInEvent error")
		}
	})
}

func TestUpsertAudioFrontmatter_Variants(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		assetPath string
		want      string
	}{
		{
			name:      "no frontmatter",
			input:     "# Standup\n\nNotes\n",
			assetPath: "assets/audio/a.wav",
			want:      "---\naudio: \"[[assets/audio/a.wav]]\"\n---\n\n# Standup\n\nNotes\n",
		},
		{
			name:      "dot terminator and existing audio upgrades to YAML list",
			input:     "---\r\ntitle: Sync\r\naudio: \"[[assets/audio/old.wav]]\"\r\n...\r\nBody",
			assetPath: "assets/audio/new.wav",
			want:      "---\ntitle: Sync\naudio:\n  - \"[[assets/audio/old.wav]]\"\n  - \"[[assets/audio/new.wav]]\"\n...\nBody",
		},
		{
			name:      "appends third recording to existing YAML audio list without duplicating",
			input:     "---\ntitle: Sync\naudio:\n  - \"[[assets/audio/one.wav]]\"\n  - \"[[assets/audio/two.wav]]\"\n---\nBody\n",
			assetPath: "assets/audio/three.wav",
			want:      "---\ntitle: Sync\naudio:\n  - \"[[assets/audio/one.wav]]\"\n  - \"[[assets/audio/two.wav]]\"\n  - \"[[assets/audio/three.wav]]\"\n---\nBody\n",
		},
		{
			name:      "frontmatter without audio",
			input:     "---\ntitle: Call\n---\nBody\n",
			assetPath: "assets/audio/b.wav",
			want:      "---\ntitle: Call\naudio: \"[[assets/audio/b.wav]]\"\n---\nBody\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := upsertAudioFrontmatter(tc.input, tc.assetPath)
			if got != tc.want {
				t.Fatalf("upsertAudioFrontmatter() =\n%q\nwant:\n%q", got, tc.want)
			}
		})
	}
}

func TestRemoveAudioFromFrontmatter(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		input     string
		assetPath string
		want      string
	}{
		{
			name:      "removes scalar audio line",
			input:     "---\ntitle: Sync\naudio: \"[[assets/audio/a.wav]]\"\n---\n\nBody\n",
			assetPath: "assets/audio/a.wav",
			want:      "---\ntitle: Sync\n---\n\nBody\n",
		},
		{
			name:      "collapses two-item list to scalar when one removed",
			input:     "---\ntitle: Sync\naudio:\n  - \"[[assets/audio/a.wav]]\"\n  - \"[[assets/audio/b.wav]]\"\n---\nBody\n",
			assetPath: "assets/audio/a.wav",
			want:      "---\ntitle: Sync\naudio: \"[[assets/audio/b.wav]]\"\n---\nBody\n",
		},
		{
			name:      "removes one item from three-item list",
			input:     "---\ntitle: Sync\naudio:\n  - \"[[assets/audio/a.wav]]\"\n  - \"[[assets/audio/b.wav]]\"\n  - \"[[assets/audio/c.wav]]\"\n---\nBody\n",
			assetPath: "assets/audio/b.wav",
			want:      "---\ntitle: Sync\naudio:\n  - \"[[assets/audio/a.wav]]\"\n  - \"[[assets/audio/c.wav]]\"\n---\nBody\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := RemoveAudioFromFrontmatter(tc.input, tc.assetPath)
			if got != tc.want {
				t.Fatalf("RemoveAudioFromFrontmatter() =\n%q\nwant:\n%q", got, tc.want)
			}
		})
	}
}

func TestService_ConcurrentStartStopAndStatus(t *testing.T) {
	driver := &fakeCaptureDriver{
		session: &fakeCaptureSession{mic: []int16{1, 2}},
	}
	deps, _, _, _ := newTestDeps(t, driver)
	svc, _ := NewService(deps)

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = svc.StartRecording(context.Background(), "")
			_ = svc.Status()
			_, _ = svc.ActiveRecordingPaths(context.Background())
			_, _ = svc.StopRecording(context.Background())
		}()
	}
	wg.Wait()
	_, _ = svc.StopRecording(context.Background())
	if svc.Status().Active {
		t.Fatalf("expected recorder inactive after draining concurrent goroutines")
	}
}

func TestService_UsesClockLocalTimezoneForAudioFilename(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mst := time.FixedZone("MST", -7*3600)
	localStart := time.Date(2026, 12, 11, 16, 45, 0, 0, mst)

	fs := testkit.NewInMemoryMindFS()
	bus := testkit.NewInMemoryEventBus()
	clk := testkit.NewFixedClock(localStart)
	drv := &fakeCaptureDriver{
		session: &fakeCaptureSession{mic: []int16{1, 2}},
	}
	svc, err := NewService(Deps{MindFS: fs, CaptureDriver: drv, Clock: clk, EventBus: bus})
	if err != nil {
		t.Fatal(err)
	}
	st, err := svc.StartRecording(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if st.AssetPath != "assets/audio/2026-12-11T16-45-00.flac" {
		t.Fatalf("AssetPath = %q, want assets/audio/2026-12-11T16-45-00.flac", st.AssetPath)
	}
	_, _ = svc.StopRecording(ctx)
}

func TestService_RespectsProcessingOptions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	spk := synthSpeechLikeSignal(DefaultSampleRate, 2.0, 200)
	mic := make([]int16, len(spk))
	for i := 320; i < len(spk); i++ {
		mic[i] = int16(float64(spk[i-320]) * 0.5)
	}

	run := func(opts ProcessingOptions) []int16 {
		fs := testkit.NewInMemoryMindFS()
		bus := testkit.NewInMemoryEventBus()
		clk := testkit.NewFixedClock(time.Date(2026, 12, 11, 17, 0, 0, 0, time.UTC))
		drv := &fakeCaptureDriver{
			session: &fakeCaptureSession{
				mic:     append([]int16(nil), mic...),
				speaker: append([]int16(nil), spk...),
			},
		}
		svc, err := NewService(Deps{
			MindFS:        fs,
			CaptureDriver: drv,
			Clock:         clk,
			EventBus:      bus,
			Processing:    &opts,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.StartRecording(ctx, ""); err != nil {
			t.Fatal(err)
		}
		res, err := svc.StopRecording(ctx)
		if err != nil {
			t.Fatal(err)
		}
		savedBytes, err := fs.ReadFile(ctx, res.AssetPath)
		if err != nil {
			t.Fatal(err)
		}
		wavBytes, err := DecodeFLACToWAV(savedBytes)
		if err != nil {
			t.Fatal(err)
		}
		frames := (len(wavBytes) - wavHeaderSize) / wavBytesPerFrame
		outMic := make([]int16, frames)
		for i := range frames {
			off := wavHeaderSize + i*wavBytesPerFrame
			outMic[i] = int16(uint16(wavBytes[off]) | uint16(wavBytes[off+1])<<8)
		}
		return outMic
	}

	rawMic := run(ProcessingOptions{EchoCancellation: false, ResidualEchoSuppression: false})
	cleanMic := run(ProcessingOptions{EchoCancellation: true, ResidualEchoSuppression: true})

	evalStart := DefaultSampleRate
	rawRMS := rmsRange(rawMic, evalStart, len(rawMic))
	cleanRMS := rmsRange(cleanMic, evalStart, len(cleanMic))
	if cleanRMS >= rawRMS*0.25 {
		t.Fatalf("expected Service with AEC enabled to suppress echo (rawRMS=%.1f cleanRMS=%.1f)", rawRMS, cleanRMS)
	}
}

type fakeActivityCaptureSession struct {
	fakeCaptureSession
	peak atomicInt16
}

type atomicInt16 struct {
	mu  sync.Mutex
	val int16
}

func (a *atomicInt16) Set(v int16) {
	a.mu.Lock()
	a.val = v
	a.mu.Unlock()
}

func (a *atomicInt16) Swap(v int16) int16 {
	a.mu.Lock()
	old := a.val
	a.val = v
	a.mu.Unlock()
	return old
}

func (f *fakeActivityCaptureSession) PeakAmplitudeSinceLastCheck() int16 {
	return f.peak.Swap(0)
}

type fakeSleepObserver struct {
	mu       sync.Mutex
	handlers []func()
}

func (f *fakeSleepObserver) SubscribeSleep(handler func()) func() {
	f.mu.Lock()
	idx := len(f.handlers)
	f.handlers = append(f.handlers, handler)
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		f.handlers[idx] = nil
		f.mu.Unlock()
	}
}

func (f *fakeSleepObserver) TriggerSleep() {
	f.mu.Lock()
	hs := append([]func(){}, f.handlers...)
	f.mu.Unlock()
	for _, h := range hs {
		if h != nil {
			h()
		}
	}
}

func waitForAutoStop(t *testing.T, ch <-chan AutoStopEvent) AutoStopEvent {
	t.Helper()
	select {
	case ev := <-ch:
		return ev
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for recorder:auto_stopped")
		return AutoStopEvent{}
	}
}

func TestService_AutoStopsOnSystemSleep(t *testing.T) {
	sess := &fakeCaptureSession{mic: []int16{100, 200}, speaker: []int16{100, 200}}
	driver := &fakeCaptureDriver{session: sess}
	deps, fs, _, bus := newTestDeps(t, driver)
	sleepObs := &fakeSleepObserver{}
	deps.SleepObserver = sleepObs
	deps.WatchdogInterval = 10 * time.Millisecond

	svc, err := NewService(deps)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	autoStopped := make(chan AutoStopEvent, 1)
	unsub := bus.Subscribe(TopicRecorderAutoStopped, func(payload any) {
		autoStopped <- payload.(AutoStopEvent)
	})
	defer unsub()

	if _, err := svc.StartRecording(context.Background(), ""); err != nil {
		t.Fatalf("StartRecording() error = %v", err)
	}

	sleepObs.TriggerSleep()
	ev := waitForAutoStop(t, autoStopped)
	if ev.Reason != AutoStopReasonSleep {
		t.Fatalf("Reason = %q, want %q", ev.Reason, AutoStopReasonSleep)
	}
	if svc.Status().Active {
		t.Fatalf("expected recording to be inactive after sleep auto-stop")
	}
	if _, err := fs.ReadFile(context.Background(), ev.Result.AssetPath); err != nil {
		t.Fatalf("expected saved WAV at %q, err=%v", ev.Result.AssetPath, err)
	}
}

func TestService_AutoStopsOnLowDiskSpace(t *testing.T) {
	sess := &fakeCaptureSession{mic: []int16{100, 200}, speaker: []int16{100, 200}}
	driver := &fakeCaptureDriver{session: sess}
	deps, _, _, bus := newTestDeps(t, driver)
	deps.WatchdogInterval = 10 * time.Millisecond
	deps.DiskSpaceChecker = func(context.Context) (uint64, error) {
		return 10 * 1024 * 1024, nil // 10 MiB < MinFreeDiskBytes
	}

	svc, err := NewService(deps)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	autoStopped := make(chan AutoStopEvent, 1)
	unsub := bus.Subscribe(TopicRecorderAutoStopped, func(payload any) {
		autoStopped <- payload.(AutoStopEvent)
	})
	defer unsub()

	if _, err := svc.StartRecording(context.Background(), ""); err != nil {
		t.Fatalf("StartRecording() error = %v", err)
	}

	ev := waitForAutoStop(t, autoStopped)
	if ev.Reason != AutoStopReasonLowDiskSpace {
		t.Fatalf("Reason = %q, want %q", ev.Reason, AutoStopReasonLowDiskSpace)
	}
	if svc.Status().Active {
		t.Fatalf("expected recording to be inactive after low disk space auto-stop")
	}
}

func TestService_AutoStopsOnMaxDuration(t *testing.T) {
	sess := &fakeCaptureSession{mic: []int16{100, 200}, speaker: []int16{100, 200}}
	driver := &fakeCaptureDriver{session: sess}
	deps, _, clk, bus := newTestDeps(t, driver)
	deps.WatchdogInterval = 10 * time.Millisecond
	opts := DefaultProcessingOptions()
	opts.MaxDurationMinutes = 60
	deps.Processing = &opts

	svc, err := NewService(deps)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	autoStopped := make(chan AutoStopEvent, 1)
	unsub := bus.Subscribe(TopicRecorderAutoStopped, func(payload any) {
		autoStopped <- payload.(AutoStopEvent)
	})
	defer unsub()

	if _, err := svc.StartRecording(context.Background(), ""); err != nil {
		t.Fatalf("StartRecording() error = %v", err)
	}

	clk.Advance(60*time.Minute + time.Second)
	ev := waitForAutoStop(t, autoStopped)
	if ev.Reason != AutoStopReasonMaxDuration {
		t.Fatalf("Reason = %q, want %q", ev.Reason, AutoStopReasonMaxDuration)
	}
}

func TestService_SilenceDetectionPromptsAndKeepRecordingCancels(t *testing.T) {
	sess := &fakeActivityCaptureSession{
		fakeCaptureSession: fakeCaptureSession{mic: []int16{100}, speaker: []int16{100}},
	}
	driver := &fakeCaptureDriver{session: sess}
	deps, _, clk, bus := newTestDeps(t, driver)
	deps.WatchdogInterval = 10 * time.Millisecond
	deps.SilencePromptDuration = 60 * time.Second
	opts := DefaultProcessingOptions()
	opts.SilenceTimeoutMinutes = 5
	deps.Processing = &opts

	svc, err := NewService(deps)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	prompts := make(chan SilencePromptEvent, 10)
	unsubPrompt := bus.Subscribe(TopicRecorderSilencePrompt, func(payload any) {
		prompts <- payload.(SilencePromptEvent)
	})
	defer unsubPrompt()

	autoStopped := make(chan AutoStopEvent, 1)
	unsubStop := bus.Subscribe(TopicRecorderAutoStopped, func(payload any) {
		autoStopped <- payload.(AutoStopEvent)
	})
	defer unsubStop()

	if _, err := svc.StartRecording(context.Background(), ""); err != nil {
		t.Fatalf("StartRecording() error = %v", err)
	}

	// Advance past 5 minutes of silence -> prompt should appear.
	clk.Advance(5*time.Minute + time.Second)
	var gotPrompt SilencePromptEvent
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case p := <-prompts:
			if p.Active {
				gotPrompt = p
				goto prompted
			}
		case <-time.After(20 * time.Millisecond):
		}
	}
	t.Fatal("timed out waiting for silence prompt")
prompted:
	if gotPrompt.SilenceMinutes != 5 || gotPrompt.RemainingSeconds <= 0 {
		t.Fatalf("unexpected prompt: %+v", gotPrompt)
	}

	// User clicks Keep Recording -> prompt clears and recording stays active.
	svc.KeepRecording()
	cleared := false
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !cleared {
		select {
		case p := <-prompts:
			if !p.Active {
				cleared = true
			}
		case <-time.After(20 * time.Millisecond):
		}
	}
	if !cleared {
		t.Fatal("expected silence prompt to clear after KeepRecording")
	}
	if !svc.Status().Active {
		t.Fatal("expected recording to remain active after KeepRecording")
	}

	// Advance another 5 minutes of silence, then past the 60s countdown -> auto-stops.
	clk.Advance(5*time.Minute + time.Second)
	deadline = time.Now().Add(2 * time.Second)
	rePrompted := false
	for time.Now().Before(deadline) && !rePrompted {
		select {
		case p := <-prompts:
			if p.Active {
				rePrompted = true
			}
		case <-time.After(20 * time.Millisecond):
		}
	}
	if !rePrompted {
		t.Fatal("expected second silence prompt after another 5 minutes of silence")
	}

	clk.Advance(61 * time.Second)
	ev := waitForAutoStop(t, autoStopped)
	if ev.Reason != AutoStopReasonSilence {
		t.Fatalf("Reason = %q, want %q", ev.Reason, AutoStopReasonSilence)
	}
}

type fakePausableActivitySession struct {
	fakeActivityCaptureSession
	mu          sync.Mutex
	pausedCalls []bool
}

func (f *fakePausableActivitySession) SetPaused(paused bool) {
	f.mu.Lock()
	f.pausedCalls = append(f.pausedCalls, paused)
	f.mu.Unlock()
}

func TestService_PauseAndResumeSkipsWatchdogCountdownsAndExcludesPausedDuration(t *testing.T) {
	sess := &fakePausableActivitySession{
		fakeActivityCaptureSession: fakeActivityCaptureSession{
			fakeCaptureSession: fakeCaptureSession{mic: []int16{100}, speaker: []int16{100}},
		},
	}
	driver := &fakeCaptureDriver{session: sess}
	deps, _, clk, bus := newTestDeps(t, driver)
	deps.WatchdogInterval = 10 * time.Millisecond
	deps.SilencePromptDuration = 60 * time.Second
	opts := DefaultProcessingOptions()
	opts.SilenceTimeoutMinutes = 5
	opts.MaxDurationMinutes = 10
	deps.Processing = &opts

	svc, err := NewService(deps)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	// Pause when idle returns ErrNotRecording.
	if _, err := svc.PauseRecording(context.Background()); !errors.Is(err, ErrNotRecording) {
		t.Fatalf("PauseRecording(idle) = %v, want ErrNotRecording", err)
	}

	prompts := make(chan SilencePromptEvent, 10)
	unsubPrompt := bus.Subscribe(TopicRecorderSilencePrompt, func(payload any) {
		prompts <- payload.(SilencePromptEvent)
	})
	defer unsubPrompt()

	autoStopped := make(chan AutoStopEvent, 1)
	unsubStop := bus.Subscribe(TopicRecorderAutoStopped, func(payload any) {
		autoStopped <- payload.(AutoStopEvent)
	})
	defer unsubStop()

	if _, err := svc.StartRecording(context.Background(), ""); err != nil {
		t.Fatalf("StartRecording() error = %v", err)
	}

	// Record actively for 2 minutes, then pause.
	clk.Advance(2 * time.Minute)
	st, err := svc.PauseRecording(context.Background())
	if err != nil {
		t.Fatalf("PauseRecording() error = %v", err)
	}
	if !st.Paused || !svc.Status().Paused {
		t.Fatalf("expected Paused=true, got st=%+v status=%+v", st, svc.Status())
	}

	// Advance 30 minutes while paused -> neither silence prompt nor 10-min max duration should fire!
	clk.Advance(30 * time.Minute)
	time.Sleep(50 * time.Millisecond)

	select {
	case p := <-prompts:
		if p.Active {
			t.Fatalf("did not expect silence prompt while paused, got %+v", p)
		}
	default:
	}
	select {
	case ev := <-autoStopped:
		t.Fatalf("did not expect auto-stop while paused, got %+v", ev)
	default:
	}
	if !svc.Status().Active {
		t.Fatal("expected recording to remain active while paused")
	}

	// Resume and record for 1 more minute, then stop. Total active duration should be 3 minutes.
	resumed, err := svc.ResumeRecording(context.Background())
	if err != nil {
		t.Fatalf("ResumeRecording() error = %v", err)
	}
	if resumed.Paused || svc.Status().Paused {
		t.Fatalf("expected Paused=false after resume, got %+v", resumed)
	}

	clk.Advance(1 * time.Minute)
	res, err := svc.StopRecording(context.Background())
	if err != nil {
		t.Fatalf("StopRecording() error = %v", err)
	}
	if res.Duration != 3*time.Minute {
		t.Fatalf("Duration = %v, want %v (30m paused should be excluded)", res.Duration, 3*time.Minute)
	}
	sess.mu.Lock()
	calls := append([]bool(nil), sess.pausedCalls...)
	sess.mu.Unlock()
	if len(calls) != 2 || !calls[0] || calls[1] {
		t.Fatalf("expected SetPaused(true), SetPaused(false), got %+v", calls)
	}
}
