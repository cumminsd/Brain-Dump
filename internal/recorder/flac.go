package recorder

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"

	"github.com/tphakala/go-flac/pcm"
)

// EncodeWAVToFLAC encodes a 16-bit PCM RIFF/WAVE payload into a lossless FLAC
// stream with a seek table for responsive playback scrubbing.
func EncodeWAVToFLAC(wavBytes []byte) ([]byte, error) {
	if len(wavBytes) < wavHeaderSize || string(wavBytes[:4]) != "RIFF" || string(wavBytes[8:12]) != "WAVE" {
		return nil, errors.New("recorder: expected RIFF/WAVE audio for FLAC encoding")
	}
	audioFormat := int(binary.LittleEndian.Uint16(wavBytes[20:22]))
	channels := int(binary.LittleEndian.Uint16(wavBytes[22:24]))
	sampleRate := int(binary.LittleEndian.Uint32(wavBytes[24:28]))
	bitsPerSample := int(binary.LittleEndian.Uint16(wavBytes[34:36]))
	if audioFormat != 1 || channels <= 0 || sampleRate <= 0 || bitsPerSample != 16 {
		return nil, fmt.Errorf("recorder: unsupported WAV format for FLAC (fmt=%d ch=%d rate=%d bits=%d)", audioFormat, channels, sampleRate, bitsPerSample)
	}

	pcmData := extractWAVDataChunk(wavBytes)
	if len(pcmData) == 0 {
		return nil, errors.New("recorder: WAV data chunk is empty")
	}

	// Use a seekable temp file so go-flac patches STREAMINFO totals, MD5, and SEEKTABLE on Close().
	tmp, err := os.CreateTemp("", "braindump-flac-*.flac")
	if err != nil {
		return nil, fmt.Errorf("recorder: create temp flac: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}()

	cfg := pcm.Config{
		SampleRate: sampleRate,
		Channels:   channels,
		BitDepth:   bitsPerSample,
	}
	// Emit a compact seek table (every 10s, up to 360 points = ~6.5 KB) for longer recordings.
	if len(pcmData) > sampleRate*channels*2*10 {
		cfg.SeekTableInterval = sampleRate * 10
		cfg.SeekTableMaxPoints = 360
	}
	enc, err := pcm.NewEncoder(tmp, cfg)
	if err != nil {
		return nil, fmt.Errorf("recorder: init flac encoder: %w", err)
	}
	if _, err := enc.Write(pcmData); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("recorder: write flac pcm: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("recorder: finalize flac: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("recorder: close temp flac: %w", err)
	}
	return os.ReadFile(tmpPath)
}

// DecodeFLACToWAV decodes a lossless FLAC stream back into a 16-bit PCM RIFF/WAVE payload.
func DecodeFLACToWAV(flacBytes []byte) ([]byte, error) {
	pcmData, info, err := pcm.DecodeInterleaved(bytes.NewReader(flacBytes), pcm.WithConvertTo(16))
	if err != nil {
		return nil, fmt.Errorf("recorder: decode flac: %w", err)
	}
	if info.SampleRate <= 0 || info.Channels <= 0 {
		return nil, fmt.Errorf("recorder: invalid flac stream info (rate=%d ch=%d)", info.SampleRate, info.Channels)
	}

	dataLen := len(pcmData)
	out := make([]byte, wavHeaderSize+dataLen)
	byteRate := info.SampleRate * info.Channels * 2
	blockAlign := info.Channels * 2

	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], uint32(36+dataLen))
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16)
	binary.LittleEndian.PutUint16(out[20:22], 1)
	binary.LittleEndian.PutUint16(out[22:24], uint16(info.Channels))
	binary.LittleEndian.PutUint32(out[24:28], uint32(info.SampleRate))
	binary.LittleEndian.PutUint32(out[28:32], uint32(byteRate))
	binary.LittleEndian.PutUint16(out[32:34], uint16(blockAlign))
	binary.LittleEndian.PutUint16(out[34:36], 16)
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], uint32(dataLen))
	copy(out[wavHeaderSize:], pcmData)
	return out, nil
}

func extractWAVDataChunk(wav []byte) []byte {
	pos := 12
	for pos+8 <= len(wav) {
		chunkID := string(wav[pos : pos+4])
		chunkLen := int(binary.LittleEndian.Uint32(wav[pos+4 : pos+8]))
		if chunkID == "data" {
			start := pos + 8
			end := min(start+chunkLen, len(wav))
			return wav[start:end]
		}
		pos += 8 + chunkLen
		if chunkLen%2 == 1 {
			pos++
		}
	}
	return nil
}
