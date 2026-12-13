package recorder

import (
	"math"
	"testing"
)

func TestDownmixAndResampleFloat32(t *testing.T) {
	t.Parallel()

	t.Run("downmixes stereo 48kHz to mono 16kHz", func(t *testing.T) {
		t.Parallel()
		// 4800 frames @ 48kHz = 100ms -> should produce ~1600 frames @ 16kHz
		const srcFrames = 4800
		stereo := make([]float32, srcFrames*2)
		for i := range srcFrames {
			stereo[i*2] = 0.5
			stereo[i*2+1] = -0.1
		}
		// Average per frame = 0.2 -> int16 ~ 0.2 * 32767 = 6553
		out := downmixAndResampleFloat32(stereo, 2, 48000, 16000)
		if len(out) != 1600 {
			t.Fatalf("len(out) = %d, want 1600", len(out))
		}
		for i, s := range out {
			if math.Abs(float64(s-6553)) > 2 {
				t.Fatalf("sample[%d] = %d, want ~6553", i, s)
			}
		}
	})

	t.Run("clamps out-of-range float32 samples", func(t *testing.T) {
		t.Parallel()
		out := downmixAndResampleFloat32([]float32{2.5, -2.5}, 1, 16000, 16000)
		if len(out) != 2 || out[0] != 32767 || out[1] != -32768 {
			t.Fatalf("out = %+v, want [32767, -32768]", out)
		}
	})

	t.Run("converts int16 interleaved to float32", func(t *testing.T) {
		t.Parallel()
		raw := []byte{0x00, 0x40, 0x00, 0xc0} // +16384 (~0.5), -16384 (~-0.5)
		f := pcmBytesToFloat32(raw, 16, false)
		if len(f) != 2 {
			t.Fatalf("len = %d, want 2", len(f))
		}
		if math.Abs(float64(f[0]-0.5)) > 0.001 || math.Abs(float64(f[1]+0.5)) > 0.001 {
			t.Fatalf("f = %+v, want [~0.5, ~-0.5]", f)
		}
	})

	t.Run("converts 24-bit signed PCM to float32", func(t *testing.T) {
		t.Parallel()
		// +0x400000 (+0.5) and -0x400000 (0xc00000, -0.5) in 24-bit little-endian.
		raw := []byte{0x00, 0x00, 0x40, 0x00, 0x00, 0xc0}
		f := pcmBytesToFloat32(raw, 24, false)
		if len(f) != 2 {
			t.Fatalf("len = %d, want 2", len(f))
		}
		if math.Abs(float64(f[0]-0.5)) > 0.001 || math.Abs(float64(f[1]+0.5)) > 0.001 {
			t.Fatalf("f = %+v, want [~0.5, ~-0.5]", f)
		}
	})
}
