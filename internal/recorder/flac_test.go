package recorder

import (
	"bytes"
	"testing"
)

func TestEncodeWAVToFLAC_AndDecodeBackToWAV_LosslessRoundTrip(t *testing.T) {
	t.Parallel()

	mic := make([]int16, 1600)
	spk := make([]int16, 1600)
	for i := range mic {
		mic[i] = int16((i % 97) * 200)
		spk[i] = int16(-((i % 53) * 150))
	}
	origWAV, err := EncodeDualChannelWAV(mic, spk, DefaultSampleRate)
	if err != nil {
		t.Fatalf("EncodeDualChannelWAV() error = %v", err)
	}

	flacBytes, err := EncodeWAVToFLAC(origWAV)
	if err != nil {
		t.Fatalf("EncodeWAVToFLAC() error = %v", err)
	}
	if !bytes.HasPrefix(flacBytes, []byte("fLaC")) {
		t.Fatalf("expected fLaC header, got %q", flacBytes[:min(4, len(flacBytes))])
	}
	if len(flacBytes) >= len(origWAV) {
		t.Fatalf("expected FLAC (%d bytes) to be smaller than WAV (%d bytes)", len(flacBytes), len(origWAV))
	}

	decodedWAV, err := DecodeFLACToWAV(flacBytes)
	if err != nil {
		t.Fatalf("DecodeFLACToWAV() error = %v", err)
	}
	if !bytes.Equal(decodedWAV, origWAV) {
		t.Fatalf("lossless round-trip mismatch: decoded len=%d, orig len=%d", len(decodedWAV), len(origWAV))
	}
}
