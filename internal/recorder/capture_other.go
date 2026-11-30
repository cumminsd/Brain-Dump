//go:build !linux

package recorder

import (
	"context"
	"fmt"
	"runtime"
)

// OSCaptureDriver provides OS-native dual-channel audio capture.
type OSCaptureDriver struct {
	lookPath func(string) (string, error)
}

// NewOSCaptureDriver returns an AudioCaptureDriver for the current platform.
func NewOSCaptureDriver() *OSCaptureDriver {
	return newOSCaptureDriverWithLookup(nil)
}

func newOSCaptureDriverWithLookup(lookPath func(string) (string, error)) *OSCaptureDriver {
	return &OSCaptureDriver{lookPath: lookPath}
}

// StartCapture fails fast on non-Linux hosts until native WASAPI/CoreAudio capture is wired.
func (d *OSCaptureDriver) StartCapture(_ context.Context, sampleRate int) (CaptureSession, error) {
	if sampleRate <= 0 {
		return nil, ErrInvalidSampleRate
	}
	return nil, fmt.Errorf("%w: native audio capture is not yet implemented on %s", ErrCaptureUnavailable, runtime.GOOS)
}
