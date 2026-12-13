//go:build windows

package recorder

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeWASAPIEndpoint struct {
	rate     int
	channels int
	packets  [][]float32
	idx      int
	closed   bool
}

func (f *fakeWASAPIEndpoint) Format() (int, int) {
	return f.rate, f.channels
}

func (f *fakeWASAPIEndpoint) ReadPacket() ([]float32, bool, int, error) {
	if f.idx >= len(f.packets) {
		return nil, false, 0, nil
	}
	pkt := f.packets[f.idx]
	f.idx++
	return pkt, false, len(pkt) / f.channels, nil
}

func (f *fakeWASAPIEndpoint) Close() error {
	f.closed = true
	return nil
}

func TestWindowsCaptureDriver_SharedMicAndLoopback(t *testing.T) {
	t.Parallel()

	micEP := &fakeWASAPIEndpoint{
		rate:     16000,
		channels: 1,
		packets:  [][]float32{{0.25, 0.5, -0.25}},
	}
	spkEP := &fakeWASAPIEndpoint{
		rate:     16000,
		channels: 2,
		packets:  [][]float32{{0.5, 0.5, -0.5, -0.5}},
	}

	var specs []wasapiStreamSpec
	drv := &OSCaptureDriver{
		openEndpoint: func(spec wasapiStreamSpec) (wasapiEndpoint, error) {
			specs = append(specs, spec)
			if spec.isLoopback {
				return spkEP, nil
			}
			return micEP, nil
		},
	}

	sess, err := drv.StartCapture(context.Background(), 16000)
	if err != nil {
		t.Fatalf("StartCapture failed: %v", err)
	}
	if len(specs) != 2 || specs[0].isLoopback || !specs[1].isLoopback {
		t.Fatalf("expected shared mic + loopback speaker streams, got %+v", specs)
	}

	time.Sleep(30 * time.Millisecond)
	mic, spk, err := sess.Stop()
	if err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if !micEP.closed || !spkEP.closed {
		t.Fatalf("expected both endpoints closed on Stop")
	}
	if len(mic) != 3 || len(spk) != 2 {
		t.Fatalf("got mic=%d spk=%d samples, want 3 and 2", len(mic), len(spk))
	}
}

func TestWindowsCaptureDriver_ClosesMicIfLoopbackFails(t *testing.T) {
	t.Parallel()

	micEP := &fakeWASAPIEndpoint{rate: 16000, channels: 1}
	drv := &OSCaptureDriver{
		openEndpoint: func(spec wasapiStreamSpec) (wasapiEndpoint, error) {
			if spec.isLoopback {
				return nil, errors.New("no loopback device")
			}
			return micEP, nil
		},
	}

	if _, err := drv.StartCapture(context.Background(), 16000); err == nil {
		t.Fatal("expected StartCapture error when loopback fails")
	}
	if !micEP.closed {
		t.Fatal("expected mic endpoint closed when loopback open fails")
	}
}
