package recorder

import (
	"math"
	"testing"
)

func synthSpeechLikeSignal(sampleRate int, seconds float64, baseFreq float64) []int16 {
	n := int(float64(sampleRate) * seconds)
	out := make([]int16, n)
	for i := range n {
		t := float64(i) / float64(sampleRate)
		// Syllable-like amplitude envelope + harmonic stack so cross-correlation
		// and adaptive filtering behave like real voice rather than a pure sine.
		env := 0.5 * (1.0 + math.Sin(2*math.Pi*3.2*t))
		wave := 0.50*math.Sin(2*math.Pi*baseFreq*t) +
			0.30*math.Sin(2*math.Pi*(baseFreq*2.13)*t+0.4) +
			0.20*math.Sin(2*math.Pi*(baseFreq*3.47)*t+1.1)
		s := env * wave * 14000.0
		if s > math.MaxInt16 {
			s = math.MaxInt16
		} else if s < math.MinInt16 {
			s = math.MinInt16
		}
		out[i] = int16(math.Round(s))
	}
	return out
}

func rmsRange(samples []int16, start, end int) float64 {
	if start < 0 {
		start = 0
	}
	if end > len(samples) {
		end = len(samples)
	}
	if end <= start {
		return 0
	}
	var sum float64
	for i := start; i < end; i++ {
		v := float64(samples[i])
		sum += v * v
	}
	return math.Sqrt(sum / float64(end-start))
}

func TestApplyAEC_DisabledLeavesAudioUnchanged(t *testing.T) {
	const sampleRate = 16000
	spk := synthSpeechLikeSignal(sampleRate, 1.0, 210)
	mic := make([]int16, len(spk))
	for i := range mic {
		if i >= 320 {
			mic[i] = int16(float64(spk[i-320]) * 0.5)
		}
	}
	orig := append([]int16(nil), mic...)

	ApplyAEC(mic, spk, sampleRate, ProcessingOptions{
		EchoCancellation:        false,
		ResidualEchoSuppression: true,
	})

	for i := range mic {
		if mic[i] != orig[i] {
			t.Fatalf("sample %d changed when EchoCancellation=false: got %d, want %d", i, mic[i], orig[i])
		}
	}
}

func TestApplyAEC_RemovesDelayedEchoAndPreservesNearEndVoice(t *testing.T) {
	const (
		sampleRate = 16000
		delay      = 960 // 60 ms acoustic + buffer delay
	)
	// 0..2.5s: remote speaker active, near-end silent (pure echo in mic)
	// 2.5..4.0s: remote speaker silent, near-end user speaking
	total := sampleRate * 4
	spkPart := synthSpeechLikeSignal(sampleRate, 2.5, 195)
	nearPart := synthSpeechLikeSignal(sampleRate, 1.5, 340)

	spk := make([]int16, total)
	copy(spk, spkPart)

	mic := make([]int16, total)
	for i := delay + 11; i < len(spkPart)+delay && i < total; i++ {
		echo := 0.48*float64(spk[i-delay]) + 0.14*float64(spk[i-delay-11])
		mic[i] = int16(math.Round(echo))
	}
	nearStart := int(2.6 * float64(sampleRate))
	for i := 0; i < len(nearPart) && nearStart+i < total; i++ {
		mic[nearStart+i] = nearPart[i]
	}

	// Measure after initial 0.5s convergence window (0.8s..2.4s)
	echoEvalStart := int(0.8 * float64(sampleRate))
	echoEvalEnd := int(2.4 * float64(sampleRate))
	beforeEchoRMS := rmsRange(mic, echoEvalStart, echoEvalEnd)
	beforeNearRMS := rmsRange(mic, nearStart, total)

	ApplyAEC(mic, spk, sampleRate, ProcessingOptions{
		EchoCancellation:        true,
		ResidualEchoSuppression: false,
	})

	afterEchoRMS := rmsRange(mic, echoEvalStart, echoEvalEnd)
	afterNearRMS := rmsRange(mic, nearStart, total)

	echoReductionDB := 20 * math.Log10(beforeEchoRMS/math.Max(afterEchoRMS, 1e-6))
	if echoReductionDB < 15.0 {
		t.Fatalf("expected >= 15 dB echo reduction, got %.2f dB (beforeRMS=%.1f afterRMS=%.1f)", echoReductionDB, beforeEchoRMS, afterEchoRMS)
	}

	nearChangeDB := math.Abs(20 * math.Log10(math.Max(afterNearRMS, 1e-6)/beforeNearRMS))
	if nearChangeDB > 1.5 {
		t.Fatalf("expected near-end voice preserved within 1.5 dB, changed by %.2f dB (before=%.1f after=%.1f)", nearChangeDB, beforeNearRMS, afterNearRMS)
	}
}

func TestApplyAEC_ResidualSuppressionReducesNonlinearEchoFurther(t *testing.T) {
	const (
		sampleRate = 16000
		delay      = 480 // 30 ms
	)
	spk := synthSpeechLikeSignal(sampleRate, 2.5, 220)
	baseMic := make([]int16, len(spk))
	for i := delay; i < len(spk); i++ {
		x := float64(spk[i-delay])
		// Linear echo + slight nonlinear speaker clipping distortion.
		nl := 0.35*x + 0.000015*x*math.Abs(x)
		baseMic[i] = int16(math.Round(nl))
	}

	linearOnly := append([]int16(nil), baseMic...)
	ApplyAEC(linearOnly, spk, sampleRate, ProcessingOptions{
		EchoCancellation:        true,
		ResidualEchoSuppression: false,
	})

	withResidual := append([]int16(nil), baseMic...)
	ApplyAEC(withResidual, spk, sampleRate, ProcessingOptions{
		EchoCancellation:        true,
		ResidualEchoSuppression: true,
	})

	evalStart := int(0.8 * float64(sampleRate))
	rmsLinear := rmsRange(linearOnly, evalStart, len(linearOnly))
	rmsResidual := rmsRange(withResidual, evalStart, len(withResidual))

	if rmsResidual >= rmsLinear*0.75 {
		t.Fatalf("expected residual echo suppression to further reduce nonlinear echo (linearOnly=%.1f, withResidual=%.1f)", rmsLinear, rmsResidual)
	}
}

func TestProcessDualChannelWAV_PreservesHeaderAndHandlesShortWAV(t *testing.T) {
	wav, err := EncodeDualChannelWAV([]int16{100, -100, 200}, []int16{50, -50, 100}, 16000)
	if err != nil {
		t.Fatalf("EncodeDualChannelWAV: %v", err)
	}
	out, err := ProcessDualChannelWAV(wav, DefaultProcessingOptions())
	if err != nil {
		t.Fatalf("ProcessDualChannelWAV: %v", err)
	}
	if len(out) != len(wav) || string(out[:4]) != "RIFF" {
		t.Fatalf("unexpected processed WAV len=%d want=%d", len(out), len(wav))
	}
}
