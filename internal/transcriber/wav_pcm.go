package transcriber

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/tphakala/go-flac/pcm"
)

// decodeWAVToFloat32 parses a 16-bit PCM RIFF/WAVE or lossless FLAC payload,
// downmixes multi-channel frames to mono, and returns normalized float32 samples in [-1.0, 1.0].
func decodeWAVToFloat32(audio []byte) ([]float32, int, error) {
	if bytes.HasPrefix(audio, []byte("fLaC")) {
		pcmBytes, info, err := pcm.DecodeInterleaved(bytes.NewReader(audio), pcm.WithConvertTo(16))
		if err != nil {
			return nil, 0, fmt.Errorf("transcriber: decode FLAC: %w", err)
		}
		if info.SampleRate <= 0 || info.Channels <= 0 {
			return nil, 0, fmt.Errorf("transcriber: invalid FLAC stream info (rate=%d ch=%d)", info.SampleRate, info.Channels)
		}
		return pcm16LEToMonoFloat32(pcmBytes, info.Channels), info.SampleRate, nil
	}
	wav := audio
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

	return pcm16LEToMonoFloat32(wav[dataStart:dataStart+dataSize], channels), sampleRate, nil
}

func decodeFLACToWAV(flacBytes []byte) ([]byte, error) {
	pcmData, info, err := pcm.DecodeInterleaved(bytes.NewReader(flacBytes), pcm.WithConvertTo(16))
	if err != nil {
		return nil, fmt.Errorf("transcriber: decode FLAC: %w", err)
	}
	if info.SampleRate <= 0 || info.Channels <= 0 {
		return nil, fmt.Errorf("transcriber: invalid FLAC stream info (rate=%d ch=%d)", info.SampleRate, info.Channels)
	}
	dataLen := len(pcmData)
	out := make([]byte, 44+dataLen)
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
	copy(out[44:], pcmData)
	return out, nil
}

func pcm16LEToMonoFloat32(pcmBytes []byte, channels int) []float32 {
	frameBytes := channels * 2
	frames := len(pcmBytes) / frameBytes
	out := make([]float32, frames)
	invCh := float32(1.0) / float32(channels)
	for f := range frames {
		var sum float32
		base := f * frameBytes
		for c := range channels {
			s := int16(binary.LittleEndian.Uint16(pcmBytes[base+c*2 : base+c*2+2]))
			sum += float32(s) / 32768.0
		}
		out[f] = sum * invCh
	}
	return out
}
