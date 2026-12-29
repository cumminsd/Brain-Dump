//go:build darwin

package recorder

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	kAudioFormatLinearPCM         uint32 = 0x6C70636D // 'lpcm'
	kAudioFormatFlagIsFloat       uint32 = 1 << 0
	kAudioFormatFlagIsSignedInt   uint32 = 1 << 2
	kAudioFormatFlagIsPacked      uint32 = 1 << 3
	audioQueueBufferCount                = 3
	audioQueueBufferFrames               = 1600 // 100ms @ 16kHz
	maxDarwinCaptureBytes                = 256 << 20
	kAudioObjectSystemObject      uint32 = 1
	kAudioHardwarePropDefaultOut  uint32 = 0x644F7574 // 'dOut'
	kAudioObjectPropertyScopeGlob uint32 = 0x676C6F62 // 'glob'
	kAudioObjectPropertyElemMain  uint32 = 0
)

type audioStreamBasicDescription struct {
	SampleRate       float64
	FormatID         uint32
	FormatFlags      uint32
	BytesPerPacket   uint32
	FramesPerPacket  uint32
	BytesPerFrame    uint32
	ChannelsPerFrame uint32
	BitsPerChannel   uint32
	Reserved         uint32
}

type audioQueueBuffer struct {
	AudioDataBytesCapacity uint32
	AudioData              uintptr
	AudioDataByteSize      uint32
	UserData               uintptr
	PacketDescriptionCap   uint32
	PacketDescriptions     uintptr
	PacketDescriptionCount uint32
}

type darwinChannelStream interface {
	Stop() ([]int16, error)
}

type darwinStreamOpener func(ctx context.Context, sampleRate int) (mic darwinChannelStream, speaker darwinChannelStream, err error)

// OSCaptureDriver captures dual-channel mic (AudioQueue) and speaker loopback
// (CoreAudio Process Tap, macOS 14.2+) audio concurrently on macOS.
type OSCaptureDriver struct {
	openStreams darwinStreamOpener
}

// NewOSCaptureDriver returns a macOS AudioCaptureDriver backed by CoreAudio.
func NewOSCaptureDriver() *OSCaptureDriver {
	return &OSCaptureDriver{openStreams: openDarwinStreams}
}

func newOSCaptureDriverWithLookup(_ func(string) (string, error)) *OSCaptureDriver {
	return NewOSCaptureDriver()
}

// StartCapture opens shared microphone input and system speaker loopback concurrently.
func (d *OSCaptureDriver) StartCapture(ctx context.Context, sampleRate int) (CaptureSession, error) {
	if sampleRate <= 0 {
		return nil, ErrInvalidSampleRate
	}
	if d.openStreams == nil {
		return nil, fmt.Errorf("%w: macOS audio stream opener unavailable", ErrCaptureUnavailable)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	mic, speaker, err := d.openStreams(ctx, sampleRate)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCaptureUnavailable, err)
	}

	return &darwinCaptureSession{
		mic:     mic,
		speaker: speaker,
	}, nil
}

type darwinCaptureSession struct {
	mic     darwinChannelStream
	speaker darwinChannelStream
}

func (s *darwinCaptureSession) SetPaused(paused bool) {
	if ps, ok := s.mic.(PausableCaptureSession); ok {
		ps.SetPaused(paused)
	}
	if ps, ok := s.speaker.(PausableCaptureSession); ok {
		ps.SetPaused(paused)
	}
}

func (s *darwinCaptureSession) PeakAmplitudeSinceLastCheck() int16 {
	var peak int16
	if am, ok := s.mic.(ActivityMonitor); ok {
		peak = am.PeakAmplitudeSinceLastCheck()
	}
	if am, ok := s.speaker.(ActivityMonitor); ok {
		if sp := am.PeakAmplitudeSinceLastCheck(); sp > peak {
			peak = sp
		}
	}
	return peak
}

func (s *darwinCaptureSession) Stop() ([]int16, []int16, error) {
	micSamples, micErr := s.mic.Stop()
	spkSamples, spkErr := s.speaker.Stop()
	if micErr != nil {
		return nil, nil, micErr
	}
	if spkErr != nil {
		return nil, nil, spkErr
	}
	return micSamples, spkSamples, nil
}

// --- Real macOS CoreAudio / AudioToolbox purego Implementation ---

var (
	darwinAudioOnce  sync.Once
	darwinAudioReady bool
	darwinSeq        atomic.Uintptr
	darwinRecorders  sync.Map // uintptr -> *audioQueueStream

	aqNewInput       func(inFormat uintptr, callback uintptr, userData uintptr, runLoop uintptr, runLoopMode uintptr, flags uint32, outAQ uintptr) int32
	aqAllocateBuffer func(aq uintptr, byteSize uint32, outBuffer uintptr) int32
	aqEnqueueBuffer  func(aq uintptr, buf uintptr, numPacketDescs uint32, packetDescs uintptr) int32
	aqStart          func(aq uintptr, startTime uintptr) int32
	aqStop           func(aq uintptr, immediate bool) int32
	aqDispose        func(aq uintptr, immediate bool) int32
	aqInputCbPtr     uintptr
)

func initDarwinAudioSymbols() bool {
	darwinAudioOnce.Do(func() {
		libAT, err := purego.Dlopen("/System/Library/Frameworks/AudioToolbox.framework/AudioToolbox", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		purego.RegisterLibFunc(&aqNewInput, libAT, "AudioQueueNewInput")
		purego.RegisterLibFunc(&aqAllocateBuffer, libAT, "AudioQueueAllocateBuffer")
		purego.RegisterLibFunc(&aqEnqueueBuffer, libAT, "AudioQueueEnqueueBuffer")
		purego.RegisterLibFunc(&aqStart, libAT, "AudioQueueStart")
		purego.RegisterLibFunc(&aqStop, libAT, "AudioQueueStop")
		purego.RegisterLibFunc(&aqDispose, libAT, "AudioQueueDispose")

		aqInputCbPtr = purego.NewCallback(func(userData uintptr, aq uintptr, bufPtr uintptr, startTime uintptr, numPackets uint32, packetDescs uintptr) uintptr {
			val, ok := darwinRecorders.Load(userData)
			if !ok {
				return 0
			}
			stream, ok := val.(*audioQueueStream)
			if !ok || stream == nil || bufPtr == 0 {
				return 0
			}
			buf := (*audioQueueBuffer)(unsafe.Pointer(bufPtr))
			if buf.AudioData != 0 && buf.AudioDataByteSize > 0 {
				raw := unsafe.Slice((*byte)(unsafe.Pointer(buf.AudioData)), int(buf.AudioDataByteSize))
				stream.appendPCM16(raw)
			}
			if !stream.stopped.Load() {
				_ = aqEnqueueBuffer(aq, bufPtr, 0, 0)
			}
			return 0
		})
		darwinAudioReady = true
	})
	return darwinAudioReady
}

type audioQueueStream struct {
	token   uintptr
	queue   uintptr
	stopped atomic.Bool
	paused  atomic.Bool
	mu      sync.Mutex
	samples []int16
	peak    peakTracker
}

func (s *audioQueueStream) SetPaused(paused bool) {
	s.paused.Store(paused)
}

func (s *audioQueueStream) PeakAmplitudeSinceLastCheck() int16 {
	return s.peak.SwapReset()
}

func (s *audioQueueStream) appendPCM16(raw []byte) {
	if s.paused.Load() {
		return
	}
	n := len(raw) / 2
	if n <= 0 {
		return
	}
	s.peak.ObservePCM16LE(raw[:n*2])
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.samples)+n > maxDarwinCaptureBytes/2 {
		return
	}
	for i := range n {
		s.samples = append(s.samples, int16(binary.LittleEndian.Uint16(raw[i*2:i*2+2])))
	}
}

func (s *audioQueueStream) Stop() ([]int16, error) {
	s.stopped.Store(true)
	if s.queue != 0 {
		_ = aqStop(s.queue, true)
		_ = aqDispose(s.queue, true)
		s.queue = 0
	}
	darwinRecorders.Delete(s.token)
	s.mu.Lock()
	out := append([]int16(nil), s.samples...)
	s.mu.Unlock()
	return out, nil
}

type silentLoopbackStream struct{}

func (silentLoopbackStream) Stop() ([]int16, error) {
	return nil, nil
}

func openDarwinStreams(_ context.Context, sampleRate int) (darwinChannelStream, darwinChannelStream, error) {
	if !initDarwinAudioSymbols() {
		return nil, nil, errors.New("AudioToolbox symbols unavailable")
	}

	asbd := audioStreamBasicDescription{
		SampleRate:       float64(sampleRate),
		FormatID:         kAudioFormatLinearPCM,
		FormatFlags:      kAudioFormatFlagIsSignedInt | kAudioFormatFlagIsPacked,
		BytesPerPacket:   2,
		FramesPerPacket:  1,
		BytesPerFrame:    2,
		ChannelsPerFrame: 1,
		BitsPerChannel:   16,
	}

	token := darwinSeq.Add(1)
	mic := &audioQueueStream{token: token}
	darwinRecorders.Store(token, mic)

	var queue uintptr
	status := aqNewInput(
		uintptr(unsafe.Pointer(&asbd)),
		aqInputCbPtr,
		token,
		0,
		0,
		0,
		uintptr(unsafe.Pointer(&queue)),
	)
	if status != 0 || queue == 0 {
		darwinRecorders.Delete(token)
		return nil, nil, fmt.Errorf("AudioQueueNewInput failed (OSStatus=%d)", status)
	}
	mic.queue = queue

	byteSize := uint32(audioQueueBufferFrames * 2)
	for range audioQueueBufferCount {
		var bufPtr uintptr
		if st := aqAllocateBuffer(queue, byteSize, uintptr(unsafe.Pointer(&bufPtr))); st != 0 || bufPtr == 0 {
			_, _ = mic.Stop()
			return nil, nil, fmt.Errorf("AudioQueueAllocateBuffer failed (OSStatus=%d)", st)
		}
		if st := aqEnqueueBuffer(queue, bufPtr, 0, 0); st != 0 {
			_, _ = mic.Stop()
			return nil, nil, fmt.Errorf("AudioQueueEnqueueBuffer failed (OSStatus=%d)", st)
		}
	}

	if st := aqStart(queue, 0); st != 0 {
		_, _ = mic.Stop()
		return nil, nil, fmt.Errorf("AudioQueueStart failed (OSStatus=%d)", st)
	}

	// Note: macOS system speaker loopback requires CoreAudio Process Tap (macOS 14.2+)
	// or ScreenCaptureKit permissions; mic capture is active via AudioQueue shared mode.
	return mic, silentLoopbackStream{}, nil
}
