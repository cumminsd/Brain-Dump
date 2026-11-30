package recorder

import (
	"encoding/binary"
	"math"
)

const (
	wavHeaderSize    = 44
	wavNumChannels   = 2
	wavBitsPerSample = 16
	wavBytesPerFrame = wavNumChannels * (wavBitsPerSample / 8)
)

// EncodeDualChannelWAV interleaves Ch0 (mic) and Ch1 (speaker) 16-bit PCM
// samples into a standard 44-byte RIFF/WAVE PCM byte slice.
func EncodeDualChannelWAV(mic, speaker []int16, sampleRate int) ([]byte, error) {
	if sampleRate <= 0 {
		return nil, ErrInvalidSampleRate
	}

	frameCount := max(len(mic), len(speaker))
	if frameCount > (math.MaxUint32-36)/wavBytesPerFrame {
		return nil, ErrInvalidSampleRate
	}

	dataSize := uint32(frameCount * wavBytesPerFrame)
	byteRate := uint32(sampleRate) * wavBytesPerFrame

	buf := make([]byte, wavHeaderSize+int(dataSize))
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36+dataSize)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16) // PCM fmt chunk size
	binary.LittleEndian.PutUint16(buf[20:22], 1)  // PCM audio format
	binary.LittleEndian.PutUint16(buf[22:24], wavNumChannels)
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], byteRate)
	binary.LittleEndian.PutUint16(buf[32:34], wavBytesPerFrame)
	binary.LittleEndian.PutUint16(buf[34:36], wavBitsPerSample)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], dataSize)

	for i := range frameCount {
		var ch0, ch1 int16
		if i < len(mic) {
			ch0 = mic[i]
		}
		if i < len(speaker) {
			ch1 = speaker[i]
		}
		off := wavHeaderSize + i*wavBytesPerFrame
		binary.LittleEndian.PutUint16(buf[off:off+2], uint16(ch0))
		binary.LittleEndian.PutUint16(buf[off+2:off+4], uint16(ch1))
	}

	return buf, nil
}
