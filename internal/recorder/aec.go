package recorder

import (
	"encoding/binary"
	"math"
	"math/cmplx"
)

const (
	aecMinActiveRMS    = 120.0 // minimum speaker RMS to consider a segment active for delay/adaptation
	aecPreMarginMs     = 16    // shift reference slightly earlier so early reflections fall inside filter tail
	aecMaxLagBackMs    = 80    // max negative lag search (speaker captured slightly after mic)
	aecMaxLagForwardMs = 250   // max positive lag search (speaker captured before mic + acoustic path)
	aecBaseStepSize    = 0.42  // nominal FDAF NLMS step size
	aecDoubleTalkStep  = 0.04  // conservative step size during detected near-end double-talk
	aecMinResidualGain = 0.12  // -18.4 dB floor to prevent musical-noise clipping artifacts
)

// ProcessDualChannelWAV applies configured post-capture audio processing
// (acoustic echo cancellation + optional residual echo suppression) in-place
// on a standard 16-bit stereo PCM WAV (Ch0=mic, Ch1=speaker).
func ProcessDualChannelWAV(wavBytes []byte, opts ProcessingOptions) ([]byte, error) {
	if !opts.EchoCancellation {
		return wavBytes, nil
	}
	if len(wavBytes) < wavHeaderSize || string(wavBytes[:4]) != "RIFF" || string(wavBytes[8:12]) != "WAVE" {
		return wavBytes, nil
	}
	channels := int(binary.LittleEndian.Uint16(wavBytes[22:24]))
	sampleRate := int(binary.LittleEndian.Uint32(wavBytes[24:28]))
	bitsPerSample := int(binary.LittleEndian.Uint16(wavBytes[34:36]))
	if channels != wavNumChannels || bitsPerSample != wavBitsPerSample || sampleRate <= 0 {
		return wavBytes, nil
	}

	pcmBytes := len(wavBytes) - wavHeaderSize
	frameCount := pcmBytes / wavBytesPerFrame
	if frameCount < 16 {
		return wavBytes, nil
	}

	mic := make([]int16, frameCount)
	speaker := make([]int16, frameCount)
	for i := range frameCount {
		off := wavHeaderSize + i*wavBytesPerFrame
		mic[i] = int16(binary.LittleEndian.Uint16(wavBytes[off : off+2]))
		speaker[i] = int16(binary.LittleEndian.Uint16(wavBytes[off+2 : off+4]))
	}

	ApplyAEC(mic, speaker, sampleRate, opts)

	out := make([]byte, len(wavBytes))
	copy(out[:wavHeaderSize], wavBytes[:wavHeaderSize])
	for i := range frameCount {
		off := wavHeaderSize + i*wavBytesPerFrame
		binary.LittleEndian.PutUint16(out[off:off+2], uint16(mic[i]))
		binary.LittleEndian.PutUint16(out[off+2:off+4], uint16(speaker[i]))
	}
	return out, nil
}

// ApplyAEC removes speaker acoustic bleed (speaker -> mic) in-place from mic
// using bulk delay alignment + overlap-save frequency-domain NLMS, and optionally
// applies spectral residual echo suppression.
func ApplyAEC(mic, speaker []int16, sampleRate int, opts ProcessingOptions) {
	if !opts.EchoCancellation || sampleRate <= 0 {
		return
	}
	n := min(len(mic), len(speaker))
	if n < 256 {
		return
	}

	delaySamples := estimateBulkDelay(mic[:n], speaker[:n], sampleRate)
	preMargin := (sampleRate * aecPreMarginMs) / 1000
	alignedShift := delaySamples - preMargin

	// Choose an overlap-save FFT block covering ~64 ms of echo tail at 16 kHz
	// (fast convergence: ~15.6 updates/sec).
	fftN := nextPow2(max(1024, (sampleRate*128)/1000))
	if fftN > 4096 {
		fftN = 4096
	}
	blockSize := fftN / 2

	xBuf := make([]float64, fftN)
	weights := make([]complex128, fftN)
	power := make([]float64, fftN)
	timeBuf := make([]complex128, fftN)
	ePad := make([]complex128, fftN)

	// Optional residual suppression state (per-bin smoothed gain).
	resGain := make([]float64, fftN)
	for i := range resGain {
		resGain[i] = 1.0
	}

	const eps = 1e-6
	const powerAlpha = 0.85

	for start := 0; start < n; start += blockSize {
		end := min(start+blockSize, n)
		curLen := end - start

		// Shift previous block into first half of xBuf, load new aligned speaker block into second half.
		copy(xBuf[:blockSize], xBuf[blockSize:])
		var spkEnergy float64
		for i := range blockSize {
			var sv float64
			if i < curLen {
				refIdx := (start + i) - alignedShift
				if refIdx >= 0 && refIdx < n {
					sv = float64(speaker[refIdx]) / 32768.0
				}
			}
			xBuf[blockSize+i] = sv
			spkEnergy += sv * sv
		}

		for i := range fftN {
			timeBuf[i] = complex(xBuf[i], 0)
		}
		X := fft(timeBuf)

		// Predict echo y = IFFT(W * X), valid samples are the second half [blockSize:fftN].
		Y := make([]complex128, fftN)
		for k := range fftN {
			Y[k] = weights[k] * X[k]
		}
		yTime := ifft(Y)

		var micEnergy, errEnergy, echoEnergy float64
		errBlock := make([]float64, blockSize)
		for i := range curLen {
			m := float64(mic[start+i]) / 32768.0
			y := real(yTime[blockSize+i])
			e := m - y
			errBlock[i] = e
			micEnergy += m * m
			errEnergy += e * e
			echoEnergy += y * y
		}

		// Update adaptive weights when speaker is active.
		if spkEnergy > float64(curLen)*(aecMinActiveRMS/32768.0)*(aecMinActiveRMS/32768.0)*0.25 {
			for k := range fftN {
				px := real(X[k])*real(X[k]) + imag(X[k])*imag(X[k])
				if power[k] == 0 {
					power[k] = px
				} else {
					power[k] = powerAlpha*power[k] + (1.0-powerAlpha)*px
				}
			}
			var meanPower float64
			for k := range fftN {
				meanPower += power[k]
			}
			meanPower /= float64(fftN)
			regFloor := 0.02*meanPower + eps

			step := aecBaseStepSize
			// Double-talk protection: if near-end energy significantly exceeds estimated echo,
			// lower step size to avoid cancelling the local speaker's voice.
			if micEnergy > 2.4*max(echoEnergy, spkEnergy*0.18) && errEnergy > 0.65*micEnergy {
				step = aecDoubleTalkStep
			}

			for i := range blockSize {
				ePad[i] = 0
				ePad[blockSize+i] = complex(errBlock[i], 0)
			}
			E := fft(ePad)

			for k := range fftN {
				grad := cmplx.Conj(X[k]) * E[k]
				norm := max(power[k], regFloor)
				weights[k] += complex(step/norm, 0) * grad
			}

			// Gradient constraint: zero non-causal second half of impulse response in time domain.
			wTime := ifft(weights)
			for i := blockSize; i < fftN; i++ {
				wTime[i] = 0
			}
			weights = fft(wTime)
		}

		// Apply optional spectral residual echo suppression on the error block.
		if opts.ResidualEchoSuppression && spkEnergy > 1e-7 {
			for i := range blockSize {
				ePad[i] = 0
				ePad[blockSize+i] = complex(errBlock[i], 0)
			}
			E := fft(ePad)
			for k := range fftN {
				ePow := real(E[k])*real(E[k]) + imag(E[k])*imag(E[k])
				yPow := real(Y[k])*real(Y[k]) + imag(Y[k])*imag(Y[k])
				target := 1.0
				if ePow > 0 && yPow > 0 {
					// Wiener-like post-filter targeting residual echo/nonlinear bleed.
					overSub := 1.6 * yPow
					if ePow <= overSub {
						target = aecMinResidualGain
					} else {
						target = (ePow - overSub) / ePow
						if target < aecMinResidualGain {
							target = aecMinResidualGain
						}
					}
				}
				resGain[k] = 0.55*resGain[k] + 0.45*target
				E[k] *= complex(resGain[k], 0)
			}
			eClean := ifft(E)
			for i := range curLen {
				errBlock[i] = real(eClean[blockSize+i])
			}
		}

		for i := range curLen {
			v := math.Round(errBlock[i] * 32768.0)
			if v > math.MaxInt16 {
				v = math.MaxInt16
			} else if v < math.MinInt16 {
				v = math.MinInt16
			}
			mic[start+i] = int16(v)
		}
	}
}

// estimateBulkDelay finds the dominant acoustic + buffer lag (in samples) between
// speaker (reference) and mic using downsampled normalized cross-correlation over
// the first active speaker segments.
func estimateBulkDelay(mic, speaker []int16, sampleRate int) int {
	const decimate = 4
	n := min(len(mic), len(speaker))
	if n < sampleRate/2 {
		return 0
	}

	// Scan up to the first 30 seconds to find an active speaker window (~2 seconds).
	maxScan := min(n, sampleRate*30)
	dsLen := maxScan / decimate
	if dsLen < 64 {
		return 0
	}
	dsRate := sampleRate / decimate
	if dsRate <= 0 {
		return 0
	}

	dsMic := make([]float64, dsLen)
	dsSpk := make([]float64, dsLen)
	for i := range dsLen {
		base := i * decimate
		var mSum, sSum float64
		for j := range decimate {
			mSum += math.Abs(float64(mic[base+j]))
			sSum += math.Abs(float64(speaker[base+j]))
		}
		dsMic[i] = mSum / decimate
		dsSpk[i] = sSum / decimate
	}

	minLag := -(dsRate * aecMaxLagBackMs) / 1000
	maxLag := (dsRate * aecMaxLagForwardMs) / 1000
	if minLag >= maxLag {
		return 0
	}

	bestLag := 0
	bestCorr := 0.0
	const activeThresh = aecMinActiveRMS * 0.25
	for lag := minLag; lag <= maxLag; lag++ {
		var count float64
		var sumM, sumS, sumMM, sumSS, sumMS float64
		for i := range dsLen {
			s := dsSpk[i]
			if s < activeThresh {
				continue
			}
			mIdx := i + lag
			if mIdx < 0 || mIdx >= dsLen {
				continue
			}
			m := dsMic[mIdx]
			count++
			sumM += m
			sumS += s
			sumMM += m * m
			sumSS += s * s
			sumMS += m * s
		}
		if count < 32 {
			continue
		}
		num := count*sumMS - sumM*sumS
		denM := count*sumMM - sumM*sumM
		denS := count*sumSS - sumS*sumS
		if denM <= 0 || denS <= 0 {
			continue
		}
		corr := num / math.Sqrt(denM*denS)
		if corr > bestCorr {
			bestCorr = corr
			bestLag = lag
		}
	}

	if bestCorr < 0.2 {
		return 0
	}
	return bestLag * decimate
}

func nextPow2(v int) int {
	p := 1
	for p < v {
		p <<= 1
	}
	return p
}

// fft computes an out-of-place radix-2 Cooley-Tukey FFT (len(in) must be a power of 2).
func fft(in []complex128) []complex128 {
	return fftCore(in, false)
}

func ifft(in []complex128) []complex128 {
	out := fftCore(in, true)
	scale := complex(1.0/float64(len(in)), 0)
	for i := range out {
		out[i] *= scale
	}
	return out
}

func fftCore(in []complex128, inverse bool) []complex128 {
	n := len(in)
	out := make([]complex128, n)
	copy(out, in)

	// Bit-reversal permutation.
	j := 0
	for i := 1; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			out[i], out[j] = out[j], out[i]
		}
	}

	sign := -1.0
	if inverse {
		sign = 1.0
	}
	for size := 2; size <= n; size <<= 1 {
		half := size >> 1
		angle := sign * 2 * math.Pi / float64(size)
		wStep := complex(math.Cos(angle), math.Sin(angle))
		for start := 0; start < n; start += size {
			w := complex(1, 0)
			for k := range half {
				u := out[start+k]
				t := w * out[start+k+half]
				out[start+k] = u + t
				out[start+k+half] = u - t
				w *= wStep
			}
		}
	}
	return out
}
