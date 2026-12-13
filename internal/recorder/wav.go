package recorder

import (
	"encoding/binary"
	"io"
	"math"
)

const (
	wavHeaderSize           = 44
	wavNumChannels          = 2
	wavBitsPerSample        = 16
	wavBytesPerFrame        = wavNumChannels * (wavBitsPerSample / 8)
	wavStreamOutChunkBytes  = 64 << 10
	wavStreamMonoChunkBytes = wavStreamOutChunkBytes / 2

	normalizeTargetPeak = 23170.0 // -3 dBFS
	normalizeMinPeak    = 64      // ignore pure noise floor
	normalizeMaxGain    = 12.0    // +21.5 dB cap
)

// computePCM16Gain scans a mono 16-bit LE PCM stream from its current offset,
// restores the original seek position, and returns a peak-normalization gain
// targeting -3 dBFS (capped at +21.5 dB, or 1.0 for noise-floor signals).
func computePCM16Gain(r io.ReadSeeker) (float64, error) {
	startPos, err := r.Seek(0, io.SeekCurrent)
	if err != nil {
		return 1.0, err
	}
	defer func() {
		_, _ = r.Seek(startPos, io.SeekStart)
	}()

	buf := make([]byte, wavStreamMonoChunkBytes)
	var maxAbs int32
	for {
		n, readErr := readPCMChunk(r, buf)
		if readErr != nil {
			return 1.0, readErr
		}
		if n == 0 {
			break
		}
		for i := 0; i+1 < n; i += 2 {
			s := int32(int16(binary.LittleEndian.Uint16(buf[i : i+2])))
			if s < 0 {
				s = -s
			}
			if s > maxAbs {
				maxAbs = s
			}
		}
	}

	if maxAbs < normalizeMinPeak {
		return 1.0, nil
	}
	gain := normalizeTargetPeak / float64(maxAbs)
	if gain <= 1.0 {
		return 1.0, nil
	}
	if gain > normalizeMaxGain {
		return normalizeMaxGain, nil
	}
	return gain, nil
}

func scalePCM16Sample(lo, hi byte, gain float64) (byte, byte) {
	if gain == 1.0 {
		return lo, hi
	}
	s := float64(int16(binary.LittleEndian.Uint16([]byte{lo, hi}))) * gain
	if s > math.MaxInt16 {
		s = math.MaxInt16
	} else if s < math.MinInt16 {
		s = math.MinInt16
	}
	var out [2]byte
	binary.LittleEndian.PutUint16(out[:], uint16(int16(math.Round(s))))
	return out[0], out[1]
}

func writeWAVHeader(buf []byte, sampleRate int, dataSize uint32) {
	byteRate := uint32(sampleRate) * wavBytesPerFrame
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
}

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
	buf := make([]byte, wavHeaderSize+int(dataSize))
	writeWAVHeader(buf[:wavHeaderSize], sampleRate, dataSize)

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

func readPCMChunk(r io.Reader, buf []byte) (int, error) {
	n, err := io.ReadFull(r, buf)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return n &^ 1, nil
	}
	return n &^ 1, err
}

// StreamDualChannelWAV interleaves mic and speaker 16-bit LE PCM streams in bounded
// 64 KiB chunks directly to dst, then updates the RIFF and data chunk sizes in place.
func StreamDualChannelWAV(dst io.WriteSeeker, mic, speaker io.Reader, sampleRate int) (int, int, error) {
	return StreamDualChannelWAVWithGain(dst, mic, speaker, sampleRate, 1.0, 1.0)
}

// StreamDualChannelWAVWithGain interleaves mic and speaker 16-bit LE PCM streams
// while applying independent per-channel gain multipliers.
func StreamDualChannelWAVWithGain(dst io.WriteSeeker, mic, speaker io.Reader, sampleRate int, micGain, spkGain float64) (int, int, error) {
	if sampleRate <= 0 {
		return 0, 0, ErrInvalidSampleRate
	}
	startPos, err := dst.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, 0, err
	}

	var hdr [wavHeaderSize]byte
	writeWAVHeader(hdr[:], sampleRate, 0)
	if _, err := dst.Write(hdr[:]); err != nil {
		return 0, 0, err
	}

	micBuf := make([]byte, wavStreamMonoChunkBytes)
	spkBuf := make([]byte, wavStreamMonoChunkBytes)
	outBuf := make([]byte, wavStreamOutChunkBytes)

	const maxFrames = (math.MaxUint32 - 36) / wavBytesPerFrame
	var totalFrames int

	for {
		micN, err := readPCMChunk(mic, micBuf)
		if err != nil {
			return 0, 0, err
		}
		spkN, err := readPCMChunk(speaker, spkBuf)
		if err != nil {
			return 0, 0, err
		}
		if micN == 0 && spkN == 0 {
			break
		}

		frames := max(micN/2, spkN/2)
		if totalFrames+frames > maxFrames {
			return 0, 0, ErrInvalidSampleRate
		}

		outLen := frames * wavBytesPerFrame
		clear(outBuf[:outLen])
		for i := range frames {
			off := i * wavBytesPerFrame
			if i*2+1 < micN {
				outBuf[off], outBuf[off+1] = scalePCM16Sample(micBuf[i*2], micBuf[i*2+1], micGain)
			}
			if i*2+1 < spkN {
				outBuf[off+2], outBuf[off+3] = scalePCM16Sample(spkBuf[i*2], spkBuf[i*2+1], spkGain)
			}
		}
		if _, err := dst.Write(outBuf[:outLen]); err != nil {
			return 0, 0, err
		}
		totalFrames += frames
	}

	dataSize := uint32(totalFrames * wavBytesPerFrame)
	var sizeBuf [4]byte

	if _, err := dst.Seek(startPos+4, io.SeekStart); err != nil {
		return 0, 0, err
	}
	binary.LittleEndian.PutUint32(sizeBuf[:], 36+dataSize)
	if _, err := dst.Write(sizeBuf[:]); err != nil {
		return 0, 0, err
	}

	if _, err := dst.Seek(startPos+40, io.SeekStart); err != nil {
		return 0, 0, err
	}
	binary.LittleEndian.PutUint32(sizeBuf[:], dataSize)
	if _, err := dst.Write(sizeBuf[:]); err != nil {
		return 0, 0, err
	}

	if _, err := dst.Seek(startPos+int64(wavHeaderSize)+int64(dataSize), io.SeekStart); err != nil {
		return 0, 0, err
	}
	return totalFrames, wavHeaderSize + int(dataSize), nil
}
