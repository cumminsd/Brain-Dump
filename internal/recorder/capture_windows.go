//go:build windows

package recorder

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// Windows WASAPI COM constants.
const (
	coInitMultiThreaded     = 0x0
	clsctxAll               = 0x17
	eRender                 = 0
	eCapture                = 1
	eConsole                = 0
	audclntShareModeShared  = 0
	audclntStreamLoopback   = 0x00020000
	audclntBufferSilent     = 0x00000002
	waveFormatPCM           = 1
	waveFormatIEEEFloat     = 3
	waveFormatExtensible    = 0xFFFE
	maxWindowsCaptureBytes  = 256 << 20
	wasapiPollInterval      = 10 * time.Millisecond
	wasapiBufferDuration100 = 1_000_000 // 100ms in 100-ns units
)

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	clsidMMDeviceEnumerator = guid{0xBCDE0395, 0xE52F, 0x467C, [8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}}
	iidIMMDeviceEnumerator  = guid{0xA95664D2, 0x9614, 0x4F35, [8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}}
	iidIAudioClient         = guid{0x1CB9AD4C, 0xDBFA, 0x4C32, [8]byte{0xB1, 0x78, 0xC2, 0xF5, 0x68, 0xA7, 0x03, 0xB2}}
	iidIAudioCaptureClient  = guid{0xC8ADBD64, 0xE71E, 0x48A0, [8]byte{0xA4, 0xDE, 0x18, 0x5C, 0x39, 0x5C, 0xD3, 0x17}}
	subformatIEEEFloat      = guid{0x00000003, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71}}
)

type waveFormatEx struct {
	WFormatTag      uint16
	NChannels       uint16
	NSamplesPerSec  uint32
	NAvgBytesPerSec uint32
	NBlockAlign     uint16
	WBitsPerSample  uint16
	CbSize          uint16
}

type wasapiStreamSpec struct {
	isLoopback bool
	dstRate    int
}

type wasapiEndpoint interface {
	ReadPacket() (samples []float32, silent bool, frames int, err error)
	Format() (sampleRate, channels int)
	Close() error
}

type wasapiEndpointOpener func(spec wasapiStreamSpec) (wasapiEndpoint, error)

// OSCaptureDriver captures dual-channel mic (WASAPI shared) and speaker
// (WASAPI loopback) audio concurrently on Windows.
type OSCaptureDriver struct {
	openEndpoint wasapiEndpointOpener
}

// NewOSCaptureDriver returns a Windows AudioCaptureDriver backed by WASAPI.
func NewOSCaptureDriver() *OSCaptureDriver {
	return &OSCaptureDriver{openEndpoint: openWASAPIEndpoint}
}

func newOSCaptureDriverWithLookup(_ func(string) (string, error)) *OSCaptureDriver {
	return NewOSCaptureDriver()
}

// StartCapture opens both the default microphone (shared mode) and default speaker
// (loopback mode) concurrently so other conferencing apps remain unaffected.
func (d *OSCaptureDriver) StartCapture(ctx context.Context, sampleRate int) (CaptureSession, error) {
	if sampleRate <= 0 {
		return nil, ErrInvalidSampleRate
	}
	if d.openEndpoint == nil {
		return nil, fmt.Errorf("%w: WASAPI endpoint opener unavailable", ErrCaptureUnavailable)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	micEP, err := d.openEndpoint(wasapiStreamSpec{isLoopback: false, dstRate: sampleRate})
	if err != nil {
		return nil, fmt.Errorf("%w: open microphone stream: %v", ErrCaptureUnavailable, err)
	}
	spkEP, err := d.openEndpoint(wasapiStreamSpec{isLoopback: true, dstRate: sampleRate})
	if err != nil {
		_ = micEP.Close()
		return nil, fmt.Errorf("%w: open speaker loopback stream: %v", ErrCaptureUnavailable, err)
	}

	sess := &windowsCaptureSession{
		sampleRate: sampleRate,
		stopCh:     make(chan struct{}),
		micEP:      micEP,
		spkEP:      spkEP,
	}
	sess.wg.Add(2)
	go sess.pump(micEP, &sess.micMu, &sess.micSamples, &sess.micErr)
	go sess.pump(spkEP, &sess.spkMu, &sess.spkSamples, &sess.spkErr)

	return sess, nil
}

type windowsCaptureSession struct {
	sampleRate int
	stopCh     chan struct{}
	stopOnce   sync.Once
	wg         sync.WaitGroup

	micEP      wasapiEndpoint
	spkEP      wasapiEndpoint
	micMu      sync.Mutex
	micSamples []int16
	micErr     error
	spkMu      sync.Mutex
	spkSamples []int16
	spkErr     error
	peak       peakTracker
	paused     atomic.Bool
}

func (s *windowsCaptureSession) SetPaused(paused bool) {
	s.paused.Store(paused)
}

func (s *windowsCaptureSession) PeakAmplitudeSinceLastCheck() int16 {
	return s.peak.SwapReset()
}

func (s *windowsCaptureSession) pump(ep wasapiEndpoint, mu *sync.Mutex, dst *[]int16, errOut *error) {
	defer s.wg.Done()
	srcRate, channels := ep.Format()
	ticker := time.NewTicker(wasapiPollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			for {
				samples, silent, frames, err := ep.ReadPacket()
				if err != nil {
					mu.Lock()
					*errOut = err
					mu.Unlock()
					return
				}
				if frames == 0 {
					break
				}
				if s.paused.Load() {
					continue
				}
				var converted []int16
				if silent {
					outLen := frames * s.sampleRate / max(srcRate, 1)
					converted = make([]int16, outLen)
				} else {
					converted = downmixAndResampleFloat32(samples, channels, srcRate, s.sampleRate)
					s.peak.ObserveSamples(converted)
				}
				mu.Lock()
				if len(*dst)+len(converted) <= maxWindowsCaptureBytes/2 {
					*dst = append(*dst, converted...)
				}
				mu.Unlock()
			}
		}
	}
}

func (s *windowsCaptureSession) Stop() ([]int16, []int16, error) {
	s.stopOnce.Do(func() {
		close(s.stopCh)
	})
	s.wg.Wait()
	_ = s.micEP.Close()
	_ = s.spkEP.Close()

	s.micMu.Lock()
	mic := append([]int16(nil), s.micSamples...)
	micErr := s.micErr
	s.micMu.Unlock()

	s.spkMu.Lock()
	spk := append([]int16(nil), s.spkSamples...)
	spkErr := s.spkErr
	s.spkMu.Unlock()

	if micErr != nil {
		return nil, nil, micErr
	}
	if spkErr != nil {
		return nil, nil, spkErr
	}
	return mic, spk, nil
}

// --- Real Windows COM/WASAPI Implementation ---

var (
	ole32DLL         = syscall.NewLazyDLL("ole32.dll")
	procCoInitEx     = ole32DLL.NewProc("CoInitializeEx")
	procCoCreateInst = ole32DLL.NewProc("CoCreateInstance")
	procCoTaskMemFre = ole32DLL.NewProc("CoTaskMemFree")
)

type comObject struct {
	vtbl *uintptr
}

func comMethod(obj uintptr, index int) uintptr {
	vtable := *(*uintptr)(unsafe.Pointer(obj))
	return *(*uintptr)(unsafe.Pointer(vtable + uintptr(index)*unsafe.Sizeof(uintptr(0))))
}

type realWASAPIEndpoint struct {
	audioClient   uintptr
	captureClient uintptr
	sampleRate    int
	channels      int
	bitsPerSample int
	isFloat       bool
	blockAlign    int
}

func openWASAPIEndpoint(spec wasapiStreamSpec) (wasapiEndpoint, error) {
	runtime.LockOSThread()
	_, _, _ = procCoInitEx.Call(0, coInitMultiThreaded)

	var enumerator uintptr
	hr, _, _ := procCoCreateInst.Call(
		uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)),
		0,
		clsctxAll,
		uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)),
		uintptr(unsafe.Pointer(&enumerator)),
	)
	if hr != 0 || enumerator == 0 {
		runtime.UnlockOSThread()
		return nil, fmt.Errorf("CoCreateInstance(MMDeviceEnumerator) hr=0x%x", hr)
	}
	defer callRelease(enumerator)

	dataFlow := uintptr(eCapture)
	if spec.isLoopback {
		dataFlow = uintptr(eRender)
	}
	var device uintptr
	// IMMDeviceEnumerator::GetDefaultAudioEndpoint is vtable index 4
	hr, _, _ = syscall.SyscallN(comMethod(enumerator, 4), enumerator, dataFlow, eConsole, uintptr(unsafe.Pointer(&device)))
	if hr != 0 || device == 0 {
		runtime.UnlockOSThread()
		return nil, fmt.Errorf("GetDefaultAudioEndpoint hr=0x%x", hr)
	}
	defer callRelease(device)

	var audioClient uintptr
	// IMMDevice::Activate is vtable index 3
	hr, _, _ = syscall.SyscallN(comMethod(device, 3), device, uintptr(unsafe.Pointer(&iidIAudioClient)), clsctxAll, 0, uintptr(unsafe.Pointer(&audioClient)))
	if hr != 0 || audioClient == 0 {
		runtime.UnlockOSThread()
		return nil, fmt.Errorf("IMMDevice::Activate(IAudioClient) hr=0x%x", hr)
	}

	var mixFmtPtr uintptr
	// IAudioClient::GetMixFormat is vtable index 8
	hr, _, _ = syscall.SyscallN(comMethod(audioClient, 8), audioClient, uintptr(unsafe.Pointer(&mixFmtPtr)))
	if hr != 0 || mixFmtPtr == 0 {
		callRelease(audioClient)
		runtime.UnlockOSThread()
		return nil, fmt.Errorf("IAudioClient::GetMixFormat hr=0x%x", hr)
	}
	mixFmt := *(*waveFormatEx)(unsafe.Pointer(mixFmtPtr))
	isFloat := mixFmt.WFormatTag == waveFormatIEEEFloat
	if mixFmt.WFormatTag == waveFormatExtensible && mixFmt.CbSize >= 22 {
		sub := *(*guid)(unsafe.Pointer(mixFmtPtr + unsafe.Sizeof(waveFormatEx{}) + 6))
		isFloat = sub == subformatIEEEFloat
	}

	var streamFlags uintptr
	if spec.isLoopback {
		streamFlags = audclntStreamLoopback
	}
	// IAudioClient::Initialize is vtable index 3
	hr, _, _ = syscall.SyscallN(
		comMethod(audioClient, 3),
		audioClient,
		audclntShareModeShared,
		streamFlags,
		wasapiBufferDuration100,
		0,
		mixFmtPtr,
		0,
	)
	_, _, _ = procCoTaskMemFre.Call(mixFmtPtr)
	if hr != 0 {
		callRelease(audioClient)
		runtime.UnlockOSThread()
		return nil, fmt.Errorf("IAudioClient::Initialize hr=0x%x", hr)
	}

	var captureClient uintptr
	// IAudioClient::GetService is vtable index 14
	hr, _, _ = syscall.SyscallN(comMethod(audioClient, 14), audioClient, uintptr(unsafe.Pointer(&iidIAudioCaptureClient)), uintptr(unsafe.Pointer(&captureClient)))
	if hr != 0 || captureClient == 0 {
		callRelease(audioClient)
		runtime.UnlockOSThread()
		return nil, fmt.Errorf("IAudioClient::GetService(IAudioCaptureClient) hr=0x%x", hr)
	}

	// IAudioClient::Start is vtable index 10
	hr, _, _ = syscall.SyscallN(comMethod(audioClient, 10), audioClient)
	if hr != 0 {
		callRelease(captureClient)
		callRelease(audioClient)
		runtime.UnlockOSThread()
		return nil, fmt.Errorf("IAudioClient::Start hr=0x%x", hr)
	}

	return &realWASAPIEndpoint{
		audioClient:   audioClient,
		captureClient: captureClient,
		sampleRate:    int(mixFmt.NSamplesPerSec),
		channels:      int(mixFmt.NChannels),
		bitsPerSample: int(mixFmt.WBitsPerSample),
		isFloat:       isFloat,
		blockAlign:    int(mixFmt.NBlockAlign),
	}, nil
}

func (e *realWASAPIEndpoint) Format() (int, int) {
	return e.sampleRate, e.channels
}

func (e *realWASAPIEndpoint) ReadPacket() ([]float32, bool, int, error) {
	var packetFrames uint32
	// IAudioCaptureClient::GetNextPacketSize is vtable index 5
	hr, _, _ := syscall.SyscallN(comMethod(e.captureClient, 5), e.captureClient, uintptr(unsafe.Pointer(&packetFrames)))
	if hr != 0 {
		return nil, false, 0, fmt.Errorf("GetNextPacketSize hr=0x%x", hr)
	}
	if packetFrames == 0 {
		return nil, false, 0, nil
	}

	var dataPtr uintptr
	var numFrames uint32
	var flags uint32
	// IAudioCaptureClient::GetBuffer is vtable index 3
	hr, _, _ = syscall.SyscallN(
		comMethod(e.captureClient, 3),
		e.captureClient,
		uintptr(unsafe.Pointer(&dataPtr)),
		uintptr(unsafe.Pointer(&numFrames)),
		uintptr(unsafe.Pointer(&flags)),
		0,
		0,
	)
	if hr != 0 {
		return nil, false, 0, fmt.Errorf("GetBuffer hr=0x%x", hr)
	}
	defer func() {
		// IAudioCaptureClient::ReleaseBuffer is vtable index 4
		_, _, _ = syscall.SyscallN(comMethod(e.captureClient, 4), e.captureClient, uintptr(numFrames))
	}()

	if numFrames == 0 {
		return nil, false, 0, nil
	}
	if (flags & audclntBufferSilent) != 0 {
		return nil, true, int(numFrames), nil
	}
	byteLen := int(numFrames) * e.blockAlign
	if dataPtr == 0 || byteLen <= 0 {
		return nil, true, int(numFrames), nil
	}
	raw := unsafe.Slice((*byte)(unsafe.Pointer(dataPtr)), byteLen)
	copied := make([]byte, byteLen)
	copy(copied, raw)
	_ = binary.LittleEndian
	samples := pcmBytesToFloat32(copied, e.bitsPerSample, e.isFloat)
	return samples, false, int(numFrames), nil
}

func (e *realWASAPIEndpoint) Close() error {
	if e.audioClient != 0 {
		// IAudioClient::Stop is vtable index 11
		_, _, _ = syscall.SyscallN(comMethod(e.audioClient, 11), e.audioClient)
	}
	if e.captureClient != 0 {
		callRelease(e.captureClient)
		e.captureClient = 0
	}
	if e.audioClient != 0 {
		callRelease(e.audioClient)
		e.audioClient = 0
	}
	runtime.UnlockOSThread()
	return nil
}

func callRelease(obj uintptr) {
	if obj == 0 {
		return
	}
	_, _, _ = syscall.SyscallN(comMethod(obj, 2), obj)
}

var _ = errors.New
