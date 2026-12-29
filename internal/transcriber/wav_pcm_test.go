package transcriber

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"github.com/tphakala/go-flac/pcm"
)

func TestDecodeWAVToFloat32(t *testing.T) {
	t.Parallel()

	// 16kHz mono 16-bit PCM WAV with 2 samples: +16384 (~0.5), -16384 (~-0.5)
	pcm := encodeMonoWAV([]int16{16384, -16384}, 16000)
	samples, rate, err := decodeWAVToFloat32(pcm)
	if err != nil {
		t.Fatalf("decodeWAVToFloat32: %v", err)
	}
	if rate != 16000 {
		t.Fatalf("rate = %d, want 16000", rate)
	}
	if len(samples) != 2 {
		t.Fatalf("len(samples) = %d, want 2", len(samples))
	}
	if math.Abs(float64(samples[0]-0.5)) > 0.001 || math.Abs(float64(samples[1]+0.5)) > 0.001 {
		t.Fatalf("samples = %+v, want [~0.5, ~-0.5]", samples)
	}

	// Stereo WAV downmixes to mono
	stereo := make([]byte, 44+4)
	copy(stereo, pcm[:44])
	binary.LittleEndian.PutUint16(stereo[22:24], 2)
	binary.LittleEndian.PutUint32(stereo[40:44], 4)
	binary.LittleEndian.PutUint16(stereo[44:46], uint16(16384))
	binary.LittleEndian.PutUint16(stereo[46:48], uint16(0))
	monoFromStereo, rate2, err := decodeWAVToFloat32(stereo)
	if err != nil || rate2 != 16000 || len(monoFromStereo) != 1 {
		t.Fatalf("stereo decode = (%+v, %d, %v)", monoFromStereo, rate2, err)
	}
	if math.Abs(float64(monoFromStereo[0]-0.25)) > 0.001 {
		t.Fatalf("downmixed sample = %v, want ~0.25", monoFromStereo[0])
	}
}

func TestDecodeAudioToFloat32_FLAC(t *testing.T) {
	t.Parallel()

	// Encode stereo 16kHz PCM [16384, 0] to FLAC and decode via decodeWAVToFloat32.
	pcmBytes := make([]byte, 4)
	binary.LittleEndian.PutUint16(pcmBytes[0:2], uint16(16384))
	binary.LittleEndian.PutUint16(pcmBytes[2:4], uint16(0))
	var buf bytes.Buffer
	if err := pcm.EncodeInterleaved(&buf, pcm.Config{
		SampleRate: 16000,
		Channels:   2,
		BitDepth:   16,
	}, pcmBytes); err != nil {
		t.Fatalf("pcm.EncodeInterleaved: %v", err)
	}

	samples, rate, err := decodeWAVToFloat32(buf.Bytes())
	if err != nil {
		t.Fatalf("decodeWAVToFloat32(FLAC): %v", err)
	}
	if rate != 16000 || len(samples) != 1 || math.Abs(float64(samples[0]-0.25)) > 0.001 {
		t.Fatalf("FLAC decode = (%+v, %d), want ([~0.25], 16000)", samples, rate)
	}
}
