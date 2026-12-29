//go:build linux

package recorder

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultStopTimeout    = 3 * time.Second
	maxCapturePCMBytes    = 256 << 20 // 256 MiB per channel safety cap (~2.3h @ 16kHz 16-bit mono)
	maxCaptureStderrBytes = 16 << 10  // 16 KiB stderr cap per capture process
)

type captureProcess interface {
	Start() error
	Interrupt() error
	Kill() error
	Wait() error
}

type processStarter func(ctx context.Context, path string, args []string, stdout, stderr io.Writer) captureProcess

type osCaptureProcess struct {
	cmd *exec.Cmd
}

func (p *osCaptureProcess) Start() error {
	return p.cmd.Start()
}

func (p *osCaptureProcess) Interrupt() error {
	if p.cmd.Process == nil {
		return nil
	}
	return p.cmd.Process.Signal(os.Interrupt)
}

func (p *osCaptureProcess) Kill() error {
	if p.cmd.Process == nil {
		return nil
	}
	return p.cmd.Process.Kill()
}

func (p *osCaptureProcess) Wait() error {
	return p.cmd.Wait()
}

func defaultProcessStarter(ctx context.Context, path string, args []string, stdout, stderr io.Writer) captureProcess {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return &osCaptureProcess{cmd: cmd}
}

// OSCaptureDriver captures dual-channel mic and speaker audio on Linux using
// PipeWire (pw-record) or PulseAudio (parec) CLI tools.
type OSCaptureDriver struct {
	lookPath    func(file string) (string, error)
	starter     processStarter
	stopTimeout time.Duration
}

// NewOSCaptureDriver returns a Linux AudioCaptureDriver backed by pw-record or parec.
func NewOSCaptureDriver() *OSCaptureDriver {
	return newOSCaptureDriverForTest(exec.LookPath, defaultProcessStarter, defaultStopTimeout)
}

func newOSCaptureDriverWithLookup(lookPath func(string) (string, error)) *OSCaptureDriver {
	return newOSCaptureDriverForTest(lookPath, defaultProcessStarter, defaultStopTimeout)
}

func newOSCaptureDriverForTest(
	lookPath func(string) (string, error),
	starter processStarter,
	stopTimeout time.Duration,
) *OSCaptureDriver {
	if stopTimeout <= 0 {
		stopTimeout = defaultStopTimeout
	}
	return &OSCaptureDriver{
		lookPath:    lookPath,
		starter:     starter,
		stopTimeout: stopTimeout,
	}
}

// StartCapture launches dual-channel mic + system speaker loopback capture on Linux.
// It fails fast with ErrCaptureUnavailable if neither pw-record nor parec is installed.
func (d *OSCaptureDriver) StartCapture(ctx context.Context, sampleRate int) (CaptureSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if sampleRate <= 0 {
		return nil, ErrInvalidSampleRate
	}

	tool, path, err := d.resolveBackend()
	if err != nil {
		return nil, err
	}

	micFile, err := os.CreateTemp("", "braindump-mic-*.pcm")
	if err != nil {
		return nil, fmt.Errorf("recorder: create mic temp file: %w", err)
	}
	spkFile, err := os.CreateTemp("", "braindump-spk-*.pcm")
	if err != nil {
		_ = micFile.Close()
		_ = os.Remove(micFile.Name())
		return nil, fmt.Errorf("recorder: create speaker temp file: %w", err)
	}

	cleanupFiles := func() {
		_ = micFile.Close()
		_ = os.Remove(micFile.Name())
		_ = spkFile.Close()
		_ = os.Remove(spkFile.Name())
	}

	// Decouple capture lifetime from the StartRecording RPC context so the
	// recording continues after StartRecording returns.
	sessionCtx, cancel := context.WithCancel(context.Background())

	peak := &peakTracker{}
	micWriter := &limitedFileWriter{file: micFile, limit: maxCapturePCMBytes, peak: peak}
	spkWriter := &limitedFileWriter{file: spkFile, limit: maxCapturePCMBytes, peak: peak}
	micErrBuf := &cappedBuffer{limit: maxCaptureStderrBytes}
	spkErrBuf := &cappedBuffer{limit: maxCaptureStderrBytes}

	micArgs, spkArgs := buildCaptureArgs(tool, sampleRate)
	micProc := d.starter(sessionCtx, path, micArgs, micWriter, micErrBuf)
	spkProc := d.starter(sessionCtx, path, spkArgs, spkWriter, spkErrBuf)

	if err := micProc.Start(); err != nil {
		cancel()
		cleanupFiles()
		return nil, fmt.Errorf("recorder: start mic capture (%s): %w", tool, err)
	}
	if err := spkProc.Start(); err != nil {
		_ = stopProcess(micProc, d.stopTimeout, micErrBuf.String())
		cancel()
		cleanupFiles()
		return nil, fmt.Errorf("recorder: start speaker capture (%s): %w", tool, err)
	}

	return &linuxCaptureSession{
		tool:        tool,
		stopTimeout: d.stopTimeout,
		cancel:      cancel,
		micProc:     micProc,
		spkProc:     spkProc,
		micFile:     micFile,
		spkFile:     spkFile,
		micErrBuf:   micErrBuf,
		spkErrBuf:   spkErrBuf,
		peak:        peak,
		micWriter:   micWriter,
		spkWriter:   spkWriter,
	}, nil
}

func (d *OSCaptureDriver) resolveBackend() (toolName, binPath string, err error) {
	for _, candidate := range []string{"pw-record", "parec"} {
		if p, lookErr := d.lookPath(candidate); lookErr == nil && p != "" {
			return candidate, p, nil
		}
	}
	return "", "", fmt.Errorf(
		"%w: neither pw-record (PipeWire) nor parec (PulseAudio) found in PATH; install pipewire-utils or pulseaudio-utils",
		ErrCaptureUnavailable,
	)
}

func buildCaptureArgs(tool string, sampleRate int) (micArgs, spkArgs []string) {
	rateStr := strconv.Itoa(sampleRate)
	if tool == "pw-record" {
		micArgs = []string{"--format=s16", "--rate=" + rateStr, "--channels=1", "-"}
		spkArgs = []string{"--format=s16", "--rate=" + rateStr, "--channels=1", "--properties=stream.capture.sink=true", "-"}
		return micArgs, spkArgs
	}
	// parec outputs raw s16le to stdout.
	micArgs = []string{"--format=s16le", "--rate=" + rateStr, "--channels=1"}
	spkArgs = []string{"--format=s16le", "--rate=" + rateStr, "--channels=1", "--device=@DEFAULT_MONITOR@"}
	return micArgs, spkArgs
}

type linuxCaptureSession struct {
	mu          sync.Mutex
	stopped     bool
	tool        string
	stopTimeout time.Duration
	cancel      context.CancelFunc
	micProc     captureProcess
	spkProc     captureProcess
	micFile     *os.File
	spkFile     *os.File
	micErrBuf   *cappedBuffer
	spkErrBuf   *cappedBuffer
	peak        *peakTracker
	micWriter   *limitedFileWriter
	spkWriter   *limitedFileWriter
}

func (s *linuxCaptureSession) SetPaused(paused bool) {
	if s.micWriter != nil {
		s.micWriter.SetPaused(paused)
	}
	if s.spkWriter != nil {
		s.spkWriter.SetPaused(paused)
	}
}

func (s *linuxCaptureSession) PeakAmplitudeSinceLastCheck() int16 {
	if s.peak == nil {
		return 0
	}
	return s.peak.SwapReset()
}

func (s *linuxCaptureSession) cleanupLocked() {
	if s.cancel != nil {
		s.cancel()
	}
	if s.micFile != nil {
		_ = s.micFile.Close()
		_ = os.Remove(s.micFile.Name())
	}
	if s.spkFile != nil {
		_ = s.spkFile.Close()
		_ = os.Remove(s.spkFile.Name())
	}
}

func (s *linuxCaptureSession) stopProcessesLocked() error {
	micErr := stopProcess(s.micProc, s.stopTimeout, s.micErrBuf.String())
	spkErr := stopProcess(s.spkProc, s.stopTimeout, s.spkErrBuf.String())
	if micErr != nil {
		return fmt.Errorf("recorder: mic capture (%s): %w (%s)", s.tool, micErr, s.micErrBuf.String())
	}
	if spkErr != nil {
		return fmt.Errorf("recorder: speaker capture (%s): %w (%s)", s.tool, spkErr, s.spkErrBuf.String())
	}
	return nil
}

func (s *linuxCaptureSession) Stop() ([]int16, []int16, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return nil, nil, ErrNotRecording
	}
	s.stopped = true
	defer s.cleanupLocked()

	if err := s.stopProcessesLocked(); err != nil {
		return nil, nil, err
	}

	micRaw, err := readAllFromStart(s.micFile)
	if err != nil {
		return nil, nil, fmt.Errorf("recorder: read mic temp file: %w", err)
	}
	spkRaw, err := readAllFromStart(s.spkFile)
	if err != nil {
		return nil, nil, fmt.Errorf("recorder: read speaker temp file: %w", err)
	}

	return decodePCM16(micRaw), decodePCM16(spkRaw), nil
}

// StopToWAV stops the capture processes and stream-interleaves the mic and speaker
// temp files in bounded 64 KiB chunks directly into dst.
func (s *linuxCaptureSession) StopToWAV(dst io.WriteSeeker, sampleRate int) (int, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return 0, 0, ErrNotRecording
	}
	s.stopped = true
	defer s.cleanupLocked()

	if err := s.stopProcessesLocked(); err != nil {
		return 0, 0, err
	}
	if err := seekPastWAVHeader(s.micFile); err != nil {
		return 0, 0, fmt.Errorf("recorder: seek mic temp file: %w", err)
	}
	if err := seekPastWAVHeader(s.spkFile); err != nil {
		return 0, 0, fmt.Errorf("recorder: seek speaker temp file: %w", err)
	}
	micGain, err := computePCM16Gain(s.micFile)
	if err != nil {
		return 0, 0, fmt.Errorf("recorder: analyze mic gain: %w", err)
	}
	spkGain, err := computePCM16Gain(s.spkFile)
	if err != nil {
		return 0, 0, fmt.Errorf("recorder: analyze speaker gain: %w", err)
	}
	return StreamDualChannelWAVWithGain(dst, s.micFile, s.spkFile, sampleRate, micGain, spkGain)
}

func seekPastWAVHeader(f *os.File) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	var head [4096]byte
	n, err := io.ReadFull(f, head[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return err
	}
	buf := head[:n]
	offset := int64(0)
	if len(buf) >= wavHeaderSize && string(buf[0:4]) == "RIFF" && string(buf[8:12]) == "WAVE" {
		if idx := bytes.Index(buf[12:], []byte("data")); idx >= 0 && 12+idx+8 <= len(buf) {
			offset = int64(12 + idx + 8)
		} else {
			offset = wavHeaderSize
		}
	}
	_, err = f.Seek(offset, io.SeekStart)
	return err
}

func readAllFromStart(f *os.File) ([]byte, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return io.ReadAll(f)
}

func stopProcess(proc captureProcess, timeout time.Duration, stderrText string) error {
	if proc == nil {
		return nil
	}
	_ = proc.Interrupt()

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- proc.Wait()
	}()

	var err error
	select {
	case err = <-waitCh:
	case <-time.After(timeout):
		_ = proc.Kill()
		err = <-waitCh
		return fmt.Errorf("recorder: capture process did not exit within %s and was killed: %w", timeout, err)
	}

	if err == nil {
		return nil
	}
	var exitErr *exec.ExitError
	// Interrupted capture processes (pw-record / parec) commonly exit with
	// non-zero status (uncaught signal, 130, or 1 with empty stderr) on SIGINT.
	if errors.As(err, &exitErr) {
		if !exitErr.Exited() {
			return nil
		}
		code := exitErr.ExitCode()
		if (code == 130 || code == 1) && strings.TrimSpace(stderrText) == "" {
			return nil
		}
	}
	return err
}

func decodePCM16(raw []byte) []int16 {
	pcm := stripWAVHeaderIfPresent(raw)
	n := len(pcm) / 2
	out := make([]int16, n)
	for i := range n {
		out[i] = int16(binary.LittleEndian.Uint16(pcm[i*2 : i*2+2]))
	}
	return out
}

func stripWAVHeaderIfPresent(raw []byte) []byte {
	if len(raw) < wavHeaderSize || string(raw[0:4]) != "RIFF" || string(raw[8:12]) != "WAVE" {
		return raw
	}
	idx := bytes.Index(raw[12:], []byte("data"))
	if idx < 0 || 12+idx+8 > len(raw) {
		return raw[wavHeaderSize:]
	}
	return raw[12+idx+8:]
}

type limitedFileWriter struct {
	mu      sync.Mutex
	file    *os.File
	written int64
	limit   int64
	peak    *peakTracker
	paused  bool
}

func (w *limitedFileWriter) SetPaused(paused bool) {
	w.mu.Lock()
	w.paused = paused
	w.mu.Unlock()
}

func (w *limitedFileWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.paused {
		return len(p), nil
	}
	if w.peak != nil && len(p) >= 2 {
		w.peak.ObservePCM16LE(p)
	}
	if w.limit > 0 && w.written >= w.limit {
		return 0, fmt.Errorf("recorder: capture exceeded max buffer limit (%d bytes)", w.limit)
	}
	toWrite := p
	if w.limit > 0 && w.written+int64(len(p)) > w.limit {
		toWrite = p[:w.limit-w.written]
	}
	n, err := w.file.Write(toWrite)
	w.written += int64(n)
	if err != nil {
		return n, err
	}
	if len(toWrite) < len(p) {
		return n, fmt.Errorf("recorder: capture exceeded max buffer limit (%d bytes)", w.limit)
	}
	return n, nil
}

type cappedBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit > 0 && b.buf.Len() >= b.limit {
		return len(p), nil
	}
	remaining := len(p)
	if b.limit > 0 && b.buf.Len()+remaining > b.limit {
		remaining = b.limit - b.buf.Len()
	}
	_, _ = b.buf.Write(p[:remaining])
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
