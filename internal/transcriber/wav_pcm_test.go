package transcriber

import (
	"encoding/binary"
	"math"
	"testing"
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
