package recorder

import (
	"encoding/binary"
	"math"
	"sync/atomic"
)

type peakTracker struct {
	peak atomic.Int32
}

func (p *peakTracker) ObserveSamples(samples []int16) {
	var localMax int32
	for _, s := range samples {
		v := int32(s)
		if v < 0 {
			v = -v
		}
		if v > localMax {
			localMax = v
		}
	}
	p.update(localMax)
}

func (p *peakTracker) ObservePCM16LE(raw []byte) {
	var localMax int32
	for i := 0; i+1 < len(raw); i += 2 {
		v := int32(int16(binary.LittleEndian.Uint16(raw[i : i+2])))
		if v < 0 {
			v = -v
		}
		if v > localMax {
			localMax = v
		}
	}
	p.update(localMax)
}

func (p *peakTracker) update(localMax int32) {
	for {
		cur := p.peak.Load()
		if localMax <= cur {
			return
		}
		if p.peak.CompareAndSwap(cur, localMax) {
			return
		}
	}
}

func (p *peakTracker) SwapReset() int16 {
	v := p.peak.Swap(0)
	if v > math.MaxInt16 {
		return math.MaxInt16
	}
	return int16(v)
}

// pcmBytesToFloat32 decodes raw little-endian 16-bit signed integer or 32-bit float PCM bytes.
func pcmBytesToFloat32(raw []byte, bitsPerSample int, isFloat bool) []float32 {
	if bitsPerSample == 32 && isFloat {
		n := len(raw) / 4
		out := make([]float32, n)
		for i := range n {
			out[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4 : i*4+4]))
		}
		return out
	}
	if bitsPerSample == 16 && !isFloat {
		n := len(raw) / 2
		out := make([]float32, n)
		for i := range n {
			v := int16(binary.LittleEndian.Uint16(raw[i*2 : i*2+2]))
			out[i] = float32(v) / 32768.0
		}
		return out
	}
	if bitsPerSample == 24 && !isFloat {
		n := len(raw) / 3
		out := make([]float32, n)
		for i := range n {
			off := i * 3
			v := int32(raw[off]) | int32(raw[off+1])<<8 | int32(int8(raw[off+2]))<<16
			out[i] = float32(v) / 8388608.0
		}
		return out
	}
	return nil
}

// downmixAndResampleFloat32 averages interleaved multi-channel samples into mono
// and linearly resamples from srcRate to dstRate as 16-bit signed PCM.
func downmixAndResampleFloat32(samples []float32, channels, srcRate, dstRate int) []int16 {
	if len(samples) == 0 || channels <= 0 || srcRate <= 0 || dstRate <= 0 {
		return nil
	}
	srcFrames := len(samples) / channels
	if srcFrames == 0 {
		return nil
	}

	mono := make([]float32, srcFrames)
	invCh := float32(1.0) / float32(channels)
	for f := range srcFrames {
		var sum float32
		base := f * channels
		for c := range channels {
			sum += samples[base+c]
		}
		mono[f] = sum * invCh
	}

	if srcRate == dstRate {
		return float32SliceToInt16(mono)
	}

	dstFrames := int(math.Round(float64(srcFrames) * float64(dstRate) / float64(srcRate)))
	if dstFrames <= 0 {
		return nil
	}
	out := make([]int16, dstFrames)
	ratio := float64(srcRate) / float64(dstRate)
	for i := range dstFrames {
		pos := float64(i) * ratio
		idx := int(pos)
		if idx >= srcFrames-1 {
			out[i] = float32ToInt16(mono[srcFrames-1])
			continue
		}
		frac := float32(pos - float64(idx))
		val := mono[idx]*(1-frac) + mono[idx+1]*frac
		out[i] = float32ToInt16(val)
	}
	return out
}

func float32SliceToInt16(in []float32) []int16 {
	out := make([]int16, len(in))
	for i, v := range in {
		out[i] = float32ToInt16(v)
	}
	return out
}

func float32ToInt16(v float32) int16 {
	if v >= 1.0 {
		return math.MaxInt16
	}
	if v <= -1.0 {
		return math.MinInt16
	}
	if v >= 0 {
		return int16(v * float32(math.MaxInt16))
	}
	return int16(v * float32(-math.MinInt16))
}
