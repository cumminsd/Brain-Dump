//go:build linux

package recorder

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"reflect"
	"sync"
	"testing"
	"time"
)

type fakeCaptureProcess struct {
	mu          sync.Mutex
	startErr    error
	waitErr     error
	blockWait   chan struct{}
	interrupted bool
	killed      bool
	stdout      io.Writer
	stderr      io.Writer
	stdoutData  []byte
	stderrData  []byte
}

func (p *fakeCaptureProcess) Start() error {
	if p.startErr != nil {
		return p.startErr
	}
	if len(p.stdoutData) > 0 && p.stdout != nil {
		_, _ = p.stdout.Write(p.stdoutData)
	}
	if len(p.stderrData) > 0 && p.stderr != nil {
		_, _ = p.stderr.Write(p.stderrData)
	}
	return nil
}

func (p *fakeCaptureProcess) Interrupt() error {
	p.mu.Lock()
	p.interrupted = true
	p.mu.Unlock()
	return nil
}

func (p *fakeCaptureProcess) Kill() error {
	p.mu.Lock()
	p.killed = true
	ch := p.blockWait
	p.mu.Unlock()
	if ch != nil {
		select {
		case <-ch:
		default:
			close(ch)
		}
	}
	return nil
}

func (p *fakeCaptureProcess) Wait() error {
	if p.blockWait != nil {
		<-p.blockWait
	}
	return p.waitErr
}

func TestBuildCaptureArgs(t *testing.T) {
	micPW, spkPW := buildCaptureArgs("pw-record", 16000)
	if !reflect.DeepEqual(micPW, []string{"--format=s16", "--rate=16000", "--channels=1", "-"}) {
		t.Fatalf("mic pw-record args = %v", micPW)
	}
	if !reflect.DeepEqual(spkPW, []string{"--format=s16", "--rate=16000", "--channels=1", "--properties=stream.capture.sink=true", "-"}) {
		t.Fatalf("spk pw-record args = %v", spkPW)
	}

	micPa, spkPa := buildCaptureArgs("parec", 48000)
	if !reflect.DeepEqual(micPa, []string{"--format=s16le", "--rate=48000", "--channels=1"}) {
		t.Fatalf("mic parec args = %v", micPa)
	}
	if !reflect.DeepEqual(spkPa, []string{"--format=s16le", "--rate=48000", "--channels=1", "--device=@DEFAULT_MONITOR@"}) {
		t.Fatalf("spk parec args = %v", spkPa)
	}
}

func TestDecodePCM16_AndStripWAVHeader(t *testing.T) {
	putI16 := func(b []byte, v int16) { binary.LittleEndian.PutUint16(b, uint16(v)) }
	rawSamples := make([]byte, 4)
	putI16(rawSamples[0:2], 1234)
	putI16(rawSamples[2:4], -567)

	gotRaw := decodePCM16(rawSamples)
	if !reflect.DeepEqual(gotRaw, []int16{1234, -567}) {
		t.Fatalf("decodePCM16(raw) = %v, want [1234 -567]", gotRaw)
	}

	// Build a WAV payload with an extra INFO chunk before data.
	wav := make([]byte, 0, 64)
	wav = append(wav, []byte("RIFF")...)
	wav = append(wav, 0, 0, 0, 0)
	wav = append(wav, []byte("WAVE")...)
	wav = append(wav, []byte("fmt ")...)
	wav = append(wav, make([]byte, 20)...)
	wav = append(wav, []byte("LIST")...)
	wav = append(wav, 4, 0, 0, 0, 1, 2, 3, 4)
	wav = append(wav, []byte("data")...)
	wav = append(wav, 4, 0, 0, 0)
	wav = append(wav, rawSamples...)

	gotWAV := decodePCM16(wav)
	if !reflect.DeepEqual(gotWAV, []int16{1234, -567}) {
		t.Fatalf("decodePCM16(wav) = %v, want [1234 -567]", gotWAV)
	}
}

func TestOSCaptureDriver_StartStopAndDoubleStop(t *testing.T) {
	micBytes := make([]byte, 4)
	binary.LittleEndian.PutUint16(micBytes[0:2], uint16(100))
	binary.LittleEndian.PutUint16(micBytes[2:4], uint16(200))

	putI16 := func(b []byte, v int16) { binary.LittleEndian.PutUint16(b, uint16(v)) }
	spkBytes := make([]byte, 4)
	putI16(spkBytes[0:2], -100)
	putI16(spkBytes[2:4], -200)

	var capturedCtxs []context.Context
	var procs []*fakeCaptureProcess
	callIdx := 0

	driver := newOSCaptureDriverForTest(
		func(file string) (string, error) {
			if file == "pw-record" {
				return "/usr/bin/pw-record", nil
			}
			return "", errors.New("not found")
		},
		func(ctx context.Context, _ string, _ []string, stdout, stderr io.Writer) captureProcess {
			capturedCtxs = append(capturedCtxs, ctx)
			p := &fakeCaptureProcess{stdout: stdout, stderr: stderr}
			if callIdx == 0 {
				p.stdoutData = micBytes
			} else {
				p.stdoutData = spkBytes
			}
			callIdx++
			procs = append(procs, p)
			return p
		},
		100*time.Millisecond,
	)

	rpcCtx, rpcCancel := context.WithCancel(context.Background())
	session, err := driver.StartCapture(rpcCtx, 16000)
	if err != nil {
		t.Fatalf("StartCapture() error = %v", err)
	}
	// Cancel the RPC context right after StartCapture returns; session must stay alive.
	rpcCancel()
	if capturedCtxs[0].Err() != nil || capturedCtxs[1].Err() != nil {
		t.Fatalf("capture process context was tied to StartCapture RPC context")
	}

	mic, spk, err := session.Stop()
	if err != nil {
		t.Fatalf("session.Stop() error = %v", err)
	}
	if !reflect.DeepEqual(mic, []int16{100, 200}) || !reflect.DeepEqual(spk, []int16{-100, -200}) {
		t.Fatalf("unexpected decoded samples: mic=%v spk=%v", mic, spk)
	}
	if !procs[0].interrupted || !procs[1].interrupted {
		t.Fatalf("expected Interrupt() on both capture processes")
	}

	if _, _, err := session.Stop(); !errors.Is(err, ErrNotRecording) {
		t.Fatalf("second Stop() error = %v, want ErrNotRecording", err)
	}
}

func TestOSCaptureDriver_SpeakerStartFailureRollsBackMic(t *testing.T) {
	var micProc *fakeCaptureProcess
	callIdx := 0

	driver := newOSCaptureDriverForTest(
		func(file string) (string, error) { return "/usr/bin/parec", nil },
		func(_ context.Context, _ string, _ []string, stdout, stderr io.Writer) captureProcess {
			p := &fakeCaptureProcess{stdout: stdout, stderr: stderr}
			if callIdx == 0 {
				micProc = p
			} else {
				p.startErr = errors.New("speaker sink unavailable")
			}
			callIdx++
			return p
		},
		100*time.Millisecond,
	)

	_, err := driver.StartCapture(context.Background(), 16000)
	if err == nil {
		t.Fatalf("expected error when speaker start fails")
	}
	if micProc == nil || !micProc.interrupted {
		t.Fatalf("expected mic process to be interrupted/stopped on speaker start failure")
	}
}

func TestStopProcess_TimeoutEscalatesToKill(t *testing.T) {
	proc := &fakeCaptureProcess{
		blockWait: make(chan struct{}),
		waitErr:   errors.New("signal: killed"),
	}
	err := stopProcess(proc, 20*time.Millisecond, "")
	if err == nil {
		t.Fatalf("expected timeout/kill error from stopProcess")
	}
	if !proc.interrupted || !proc.killed {
		t.Fatalf("expected both interrupted=%v and killed=%v", proc.interrupted, proc.killed)
	}
}

func TestStreamDualChannelWAV_MatchesEncodeAndUpdatesSizes(t *testing.T) {
	// Span multiple 64 KiB chunks with unequal channel lengths.
	const micSamples = 50000 // 100 KiB
	const spkSamples = 35000 // 70 KiB
	micPCM := make([]int16, micSamples)
	spkPCM := make([]int16, spkSamples)
	micRaw := make([]byte, micSamples*2)
	spkRaw := make([]byte, spkSamples*2)
	for i := range micSamples {
		v := int16((i * 13) % 30000)
		micPCM[i] = v
		binary.LittleEndian.PutUint16(micRaw[i*2:], uint16(v))
	}
	for i := range spkSamples {
		v := int16(-((i * 7) % 25000))
		spkPCM[i] = v
		binary.LittleEndian.PutUint16(spkRaw[i*2:], uint16(v))
	}

	wantWAV, err := EncodeDualChannelWAV(micPCM, spkPCM, 16000)
	if err != nil {
		t.Fatalf("EncodeDualChannelWAV: %v", err)
	}

	tmp, err := os.CreateTemp("", "stream-wav-test-*.wav")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()

	samples, sizeBytes, err := StreamDualChannelWAV(tmp, bytes.NewReader(micRaw), bytes.NewReader(spkRaw), 16000)
	if err != nil {
		t.Fatalf("StreamDualChannelWAV: %v", err)
	}
	if samples != micSamples {
		t.Fatalf("sampleCount = %d, want %d", samples, micSamples)
	}
	if sizeBytes != len(wantWAV) {
		t.Fatalf("sizeBytes = %d, want %d", sizeBytes, len(wantWAV))
	}

	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	gotWAV, err := io.ReadAll(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotWAV, wantWAV) {
		t.Fatalf("streamed WAV differs from EncodeDualChannelWAV (len %d vs %d)", len(gotWAV), len(wantWAV))
	}
}

func TestOSCaptureDriver_StopToWAV_StreamsLargeCapture(t *testing.T) {
	const micSamples = 45000 // > 64 KiB
	const spkSamples = 45000
	micRaw := make([]byte, micSamples*2)
	spkRaw := make([]byte, spkSamples*2)
	for i := range micSamples {
		binary.LittleEndian.PutUint16(micRaw[i*2:], uint16(i%1000))
		binary.LittleEndian.PutUint16(spkRaw[i*2:], uint16(-(i % 1000)))
	}

	callIdx := 0
	driver := newOSCaptureDriverForTest(
		func(file string) (string, error) { return "/usr/bin/parec", nil },
		func(_ context.Context, _ string, _ []string, stdout, stderr io.Writer) captureProcess {
			p := &fakeCaptureProcess{stdout: stdout, stderr: stderr}
			if callIdx == 0 {
				p.stdoutData = micRaw
			} else {
				p.stdoutData = spkRaw
			}
			callIdx++
			return p
		},
		100*time.Millisecond,
	)

	session, err := driver.StartCapture(context.Background(), 16000)
	if err != nil {
		t.Fatalf("StartCapture: %v", err)
	}
	sc, ok := session.(StreamingCaptureSession)
	if !ok {
		t.Fatalf("expected linuxCaptureSession to implement StreamingCaptureSession")
	}

	tmp, err := os.CreateTemp("", "capture-stream-wav-*.wav")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()

	samples, sizeBytes, err := sc.StopToWAV(tmp, 16000)
	if err != nil {
		t.Fatalf("StopToWAV: %v", err)
	}
	wantSize := wavHeaderSize + micSamples*wavBytesPerFrame
	if samples != micSamples || sizeBytes != wantSize {
		t.Fatalf("got samples=%d sizeBytes=%d, want %d %d", samples, sizeBytes, micSamples, wantSize)
	}

	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	hdr := make([]byte, wavHeaderSize)
	if _, err := io.ReadFull(tmp, hdr); err != nil {
		t.Fatal(err)
	}
	if string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "WAVE" || string(hdr[36:40]) != "data" {
		t.Fatalf("invalid WAV header: %q", hdr)
	}
	gotRIFF := binary.LittleEndian.Uint32(hdr[4:8])
	gotData := binary.LittleEndian.Uint32(hdr[40:44])
	if gotData != uint32(micSamples*wavBytesPerFrame) || gotRIFF != 36+gotData {
		t.Fatalf("header sizes mismatch: riff=%d data=%d", gotRIFF, gotData)
	}
}

func TestStopProcess_TreatsInterruptExitWithNoStderrAsClean(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("sh", "-c", "exit 130")
	exitErr := cmd.Run()
	if exitErr == nil {
		t.Fatal("expected non-zero exit error")
	}

	p := &fakeCaptureProcess{waitErr: exitErr}
	if err := stopProcess(p, 100*time.Millisecond, ""); err != nil {
		t.Fatalf("stopProcess(exit 130, empty stderr) = %v, want nil", err)
	}

	// Real failure with stderr output must still return an error.
	if err := stopProcess(p, 100*time.Millisecond, "pw_context_connect() failed"); err == nil {
		t.Fatal("expected error when stderr is non-empty")
	}
}

func TestStreamDualChannelWAVWithGain_BoostsFaintChannelsWithoutClippingSilence(t *testing.T) {
	t.Parallel()

	// Faint mic (peak 2000) and near-silent speaker (peak 10)
	micRaw := make([]byte, 8)
	spkRaw := make([]byte, 8)
	negMic, negSpk := int16(-2000), int16(-10)
	binary.LittleEndian.PutUint16(micRaw[0:2], uint16(2000))
	binary.LittleEndian.PutUint16(micRaw[2:4], uint16(negMic))
	binary.LittleEndian.PutUint16(spkRaw[0:2], uint16(10))
	binary.LittleEndian.PutUint16(spkRaw[2:4], uint16(negSpk))

	micGain, err := computePCM16Gain(bytes.NewReader(micRaw))
	if err != nil {
		t.Fatalf("computePCM16Gain(mic): %v", err)
	}
	if micGain < 10.0 || micGain > 12.0 {
		t.Fatalf("micGain = %v, want ~11.58 (capped at 12.0)", micGain)
	}

	spkGain, err := computePCM16Gain(bytes.NewReader(spkRaw))
	if err != nil {
		t.Fatalf("computePCM16Gain(spk): %v", err)
	}
	if spkGain != 1.0 {
		t.Fatalf("spkGain = %v, want 1.0 for noise-floor signal", spkGain)
	}

	tmp, err := os.CreateTemp("", "norm-wav-*.wav")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()

	if _, _, err := StreamDualChannelWAVWithGain(tmp, bytes.NewReader(micRaw), bytes.NewReader(spkRaw), 16000, micGain, spkGain); err != nil {
		t.Fatalf("StreamDualChannelWAVWithGain: %v", err)
	}
	_, _ = tmp.Seek(wavHeaderSize, io.SeekStart)
	var frame [4]byte
	if _, err := io.ReadFull(tmp, frame[:]); err != nil {
		t.Fatal(err)
	}
	gotMic := int16(binary.LittleEndian.Uint16(frame[0:2]))
	gotSpk := int16(binary.LittleEndian.Uint16(frame[2:4]))
	if gotMic < 20000 {
		t.Fatalf("normalized mic sample = %d, want >= 20000", gotMic)
	}
	if gotSpk != 10 {
		t.Fatalf("noise-floor speaker sample = %d, want unchanged 10", gotSpk)
	}
}
