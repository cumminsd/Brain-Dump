//go:build !linux && !windows && !darwin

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

// StartCapture fails fast on unsupported platforms.
func (d *OSCaptureDriver) StartCapture(_ context.Context, sampleRate int) (CaptureSession, error) {
	if sampleRate <= 0 {
		return nil, ErrInvalidSampleRate
	}
	return nil, fmt.Errorf("%w: native audio capture is not implemented on %s", ErrCaptureUnavailable, runtime.GOOS)
}
