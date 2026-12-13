package transcriber

import (
	"context"
	"encoding/binary"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func buildStereoWAVForTest(mic, spk []int16, sampleRate int) []byte {
	n := max(len(mic), len(spk))
	dataSize := uint32(n * 4)
	buf := make([]byte, 44+int(dataSize))
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36+dataSize)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], 2)
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(sampleRate*4))
	binary.LittleEndian.PutUint16(buf[32:34], 4)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], dataSize)
	for i := range n {
		var l, r int16
		if i < len(mic) {
			l = mic[i]
		}
		if i < len(spk) {
			r = spk[i]
		}
		off := 44 + i*4
		binary.LittleEndian.PutUint16(buf[off:off+2], uint16(l))
		binary.LittleEndian.PutUint16(buf[off+2:off+4], uint16(r))
	}
	return buf
}

func makeSinePCM(freqHz float64, amp float64, sampleRate int, durationSec float64) []int16 {
	n := int(float64(sampleRate) * durationSec)
	out := make([]int16, n)
	for i := range n {
		v := amp * math.Sin(2*math.Pi*freqHz*float64(i)/float64(sampleRate))
		out[i] = int16(v * 32767)
	}
	return out
}

func TestLocalAcousticDiarizer_SeparatesDistinctVoices(t *testing.T) {
	t.Parallel()
	const sr = 16000
	// 0-1s: low voice (130Hz), 1-2s: high voice (380Hz), 2-3s: low voice again (135Hz)
	pcm := make([]int16, 0, sr*3)
	pcm = append(pcm, makeSinePCM(130, 0.5, sr, 1.0)...)
	pcm = append(pcm, makeSinePCM(380, 0.5, sr, 1.0)...)
	pcm = append(pcm, makeSinePCM(135, 0.5, sr, 1.0)...)

	segs := []Segment{
		{StartSec: 0, EndSec: 1, Text: "Hello from speaker A"},
		{StartSec: 1, EndSec: 2, Text: "Reply from speaker B"},
		{StartSec: 2, EndSec: 3, Text: "Follow up from speaker A"},
	}

	got := diarizeSpeakerSegments(segs, pcm, sr)
	if len(got) != 3 {
		t.Fatalf("len(got) = %d, want 3", len(got))
	}
	if got[0].Speaker != "Speaker 1" || got[1].Speaker != "Speaker 2" || got[2].Speaker != "Speaker 1" {
		t.Fatalf("unexpected speaker clustering: [%s, %s, %s]", got[0].Speaker, got[1].Speaker, got[2].Speaker)
	}
}

type channelAwareFakeTranscriber struct {
	calls int
}

func (f *channelAwareFakeTranscriber) Transcribe(_ context.Context, filename string, _ []byte) (TranscriptResult, error) {
	f.calls++
	if strings.Contains(filename, "mic") {
		return TranscriptResult{
			Provider: "local-whisper",
			Model:    "base",
			Segments: []Segment{
				{StartSec: 0.5, EndSec: 1.5, Text: "Hi, I am recording"},
			},
		}, nil
	}
	return TranscriptResult{
		Provider: "local-whisper",
		Model:    "base",
		Segments: []Segment{
			{StartSec: 0.0, EndSec: 1.0, Text: "Welcome to the call"},
			{StartSec: 1.6, EndSec: 2.6, Text: "Thanks for joining"},
		},
	}, nil
}

func TestService_TranscribeAndAppend_DualChannelWithLocalDiarizationFallback(t *testing.T) {
	t.Parallel()
	const sr = 16000
	mic := makeSinePCM(160, 0.4, sr, 3.0)
	var spk []int16
	spk = append(spk, makeSinePCM(120, 0.4, sr, 1.5)...)
	spk = append(spk, makeSinePCM(400, 0.4, sr, 1.5)...)
	wav := buildStereoWAVForTest(mic, spk, sr)

	fs := testkit.NewInMemoryMindFS()
	_ = fs.WriteFileAtomic(context.Background(), "assets/audio/call.wav", wav, ports.WriteScopeUser)
	_ = fs.WriteFileAtomic(context.Background(), "events/2026-12-11T15-00.md", []byte("---\ntitle: Call\n---\n\nNotes\n"), ports.WriteScopeEventEngine)

	tr := &channelAwareFakeTranscriber{}
	svc, err := NewService(fs, tr, testkit.NewFixedClock(time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)), testkit.NewInMemoryEventBus())
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	res, err := svc.TranscribeAndAppend(context.Background(), "assets/audio/call.wav", "events/2026-12-11T15-00.md")
	if err != nil {
		t.Fatalf("TranscribeAndAppend: %v", err)
	}
	if tr.calls != 2 {
		t.Fatalf("expected 2 channel transcriptions (mic + speaker), got %d", tr.calls)
	}
	if len(res.Segments) != 3 {
		t.Fatalf("expected 3 merged segments, got %d", len(res.Segments))
	}
	if res.Segments[0].Speaker != "Speaker 1" || res.Segments[1].Speaker != "Me" || res.Segments[2].Speaker != "Speaker 2" {
		t.Fatalf("unexpected speakers: %+v", res.Segments)
	}

	raw, _ := fs.ReadFile(context.Background(), "events/2026-12-11T15-00.md")
	content := string(raw)
	if !strings.Contains(content, "- **[00:00] Speaker 1:** Welcome to the call") ||
		!strings.Contains(content, "- **[00:00] Me:** Hi, I am recording") ||
		!strings.Contains(content, "- **[00:01] Speaker 2:** Thanks for joining") {
		t.Fatalf("unexpected formatted transcript:\n%s", content)
	}
}
