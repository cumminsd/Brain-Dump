package transcriber

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// decodeWAVToFloat32 parses a 16-bit PCM RIFF/WAVE file, downmixes multi-channel
// frames to mono, and returns normalized float32 samples in [-1.0, 1.0].
func decodeWAVToFloat32(wav []byte) ([]float32, int, error) {
	if len(wav) < 44 || string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return nil, 0, errors.New("transcriber: expected RIFF/WAVE audio")
	}
	audioFormat := int(binary.LittleEndian.Uint16(wav[20:22]))
	channels := int(binary.LittleEndian.Uint16(wav[22:24]))
	sampleRate := int(binary.LittleEndian.Uint32(wav[24:28]))
	bitsPerSample := int(binary.LittleEndian.Uint16(wav[34:36]))
	if audioFormat != 1 || channels <= 0 || sampleRate <= 0 || bitsPerSample != 16 {
		return nil, 0, fmt.Errorf("transcriber: unsupported WAV format (fmt=%d ch=%d rate=%d bits=%d)", audioFormat, channels, sampleRate, bitsPerSample)
	}

	dataStart := -1
	dataSize := 0
	pos := 12
	for pos+8 <= len(wav) {
		chunkID := string(wav[pos : pos+4])
		chunkLen := int(binary.LittleEndian.Uint32(wav[pos+4 : pos+8]))
		if chunkID == "data" {
			dataStart = pos + 8
			dataSize = min(chunkLen, len(wav)-dataStart)
			break
		}
		pos += 8 + chunkLen
		if chunkLen%2 == 1 {
			pos++
		}
	}
	if dataStart < 0 || dataSize <= 0 {
		return nil, 0, errors.New("transcriber: WAV data chunk missing or empty")
	}

	frameBytes := channels * 2
	frames := dataSize / frameBytes
	out := make([]float32, frames)
	invCh := float32(1.0) / float32(channels)
	for f := range frames {
		var sum float32
		base := dataStart + f*frameBytes
		for c := range channels {
			s := int16(binary.LittleEndian.Uint16(wav[base+c*2 : base+c*2+2]))
			sum += float32(s) / 32768.0
		}
		out[f] = sum * invCh
	}
	return out, sampleRate, nil
}
