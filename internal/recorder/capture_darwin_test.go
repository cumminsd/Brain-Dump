//go:build darwin

package recorder

import (
	"context"
	"errors"
	"testing"
)

type fakeDarwinStream struct {
	samples []int16
	err     error
	stopped bool
}

func (f *fakeDarwinStream) Stop() ([]int16, error) {
	f.stopped = true
	return f.samples, f.err
}

func TestDarwinCaptureDriver_DualChannel(t *testing.T) {
	t.Parallel()

	mic := &fakeDarwinStream{samples: []int16{100, 200}}
	spk := &fakeDarwinStream{samples: []int16{-100, -200}}

	drv := &OSCaptureDriver{
		openStreams: func(_ context.Context, sampleRate int) (darwinChannelStream, darwinChannelStream, error) {
			if sampleRate != 16000 {
				t.Fatalf("sampleRate = %d, want 16000", sampleRate)
			}
			return mic, spk, nil
		},
	}

	sess, err := drv.StartCapture(context.Background(), 16000)
	if err != nil {
		t.Fatalf("StartCapture failed: %v", err)
	}

	gotMic, gotSpk, err := sess.Stop()
	if err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if !mic.stopped || !spk.stopped {
		t.Fatal("expected both mic and speaker streams stopped")
	}
	if len(gotMic) != 2 || len(gotSpk) != 2 {
		t.Fatalf("got mic=%d spk=%d, want 2 and 2", len(gotMic), len(gotSpk))
	}
}

func TestDarwinCaptureDriver_PropagatesOpenError(t *testing.T) {
	t.Parallel()

	drv := &OSCaptureDriver{
		openStreams: func(context.Context, int) (darwinChannelStream, darwinChannelStream, error) {
			return nil, nil, errors.New("mic permission denied")
		},
	}

	if _, err := drv.StartCapture(context.Background(), 16000); err == nil {
		t.Fatal("expected error when openStreams fails")
	}
}
