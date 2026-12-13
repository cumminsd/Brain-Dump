package transcriber

import (
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strings"
)

const (
	minChannelRMS          = 5.0
	speakerClusterThresh   = 0.35
	maxLocalSpeakers       = 6
)

type stereoSplitResult struct {
	isStereo   bool
	sampleRate int
	micWAV     []byte
	speakerWAV []byte
	micPCM     []int16
	speakerPCM []int16
	micActive  bool
	spkActive  bool
}

// splitDualChannelWAV splits a 16-bit stereo RIFF/WAVE recording into separate
// mono WAVs (Ch0 = microphone, Ch1 = speaker loopback) and checks activity.
func splitDualChannelWAV(wav []byte) stereoSplitResult {
	if len(wav) < 44 || string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return stereoSplitResult{}
	}
	channels := int(binary.LittleEndian.Uint16(wav[22:24]))
	sampleRate := int(binary.LittleEndian.Uint32(wav[24:28]))
	bitsPerSample := int(binary.LittleEndian.Uint16(wav[34:36]))
	if channels != 2 || sampleRate <= 0 || bitsPerSample != 16 {
		return stereoSplitResult{}
	}

	// Find "data" chunk (usually at offset 36, but scan safely).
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
	if dataStart < 0 || dataSize < 4 {
		return stereoSplitResult{}
	}

	frames := dataSize / 4
	micPCM := make([]int16, frames)
	spkPCM := make([]int16, frames)
	var micSumSq, spkSumSq float64
	for i := range frames {
		off := dataStart + i*4
		l := int16(binary.LittleEndian.Uint16(wav[off : off+2]))
		r := int16(binary.LittleEndian.Uint16(wav[off+2 : off+4]))
		micPCM[i] = l
		spkPCM[i] = r
		micSumSq += float64(l) * float64(l)
		spkSumSq += float64(r) * float64(r)
	}

	micRMS := math.Sqrt(micSumSq / float64(frames))
	spkRMS := math.Sqrt(spkSumSq / float64(frames))

	return stereoSplitResult{
		isStereo:   true,
		sampleRate: sampleRate,
		micWAV:     encodeMonoWAV(micPCM, sampleRate),
		speakerWAV: encodeMonoWAV(spkPCM, sampleRate),
		micPCM:     micPCM,
		speakerPCM: spkPCM,
		micActive:  micRMS >= minChannelRMS,
		spkActive:  spkRMS >= minChannelRMS,
	}
}

func encodeMonoWAV(samples []int16, sampleRate int) []byte {
	dataSize := uint32(len(samples) * 2)
	buf := make([]byte, 44+int(dataSize))
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36+dataSize)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], 1)
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(sampleRate*2))
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], dataSize)
	for i, s := range samples {
		binary.LittleEndian.PutUint16(buf[44+i*2:46+i*2], uint16(s))
	}
	return buf
}

type voiceCentroid struct {
	label string
	feat  [3]float64
	count int
}

// diarizeSpeakerSegments assigns Speaker 1..N labels to unattributed segments
// using local acoustic features (zero-crossing rate, spectral tilt, log energy).
func diarizeSpeakerSegments(segments []Segment, pcm []int16, sampleRate int) []Segment {
	if len(segments) == 0 {
		return nil
	}
	out := make([]Segment, len(segments))
	copy(out, segments)
	if len(pcm) == 0 || sampleRate <= 0 {
		for i := range out {
			if strings.TrimSpace(out[i].Speaker) == "" {
				out[i].Speaker = "Speaker 1"
			}
		}
		return out
	}

	var clusters []voiceCentroid
	for i := range out {
		if strings.TrimSpace(out[i].Speaker) != "" {
			continue
		}
		startIdx := max(0, int(math.Floor(out[i].StartSec*float64(sampleRate))))
		endIdx := min(len(pcm), int(math.Ceil(out[i].EndSec*float64(sampleRate))))
		if endIdx <= startIdx {
			startIdx = 0
			endIdx = len(pcm)
		}
		feat := extractAcousticFeatures(pcm[startIdx:endIdx], sampleRate)

		bestIdx := -1
		bestDist := math.MaxFloat64
		for c := range clusters {
			d := featureDistance(feat, clusters[c].feat)
			if d < bestDist {
				bestDist = d
				bestIdx = c
			}
		}

		if bestIdx >= 0 && (bestDist <= speakerClusterThresh || len(clusters) >= maxLocalSpeakers) {
			out[i].Speaker = clusters[bestIdx].label
			n := float64(clusters[bestIdx].count)
			for k := range 3 {
				clusters[bestIdx].feat[k] = (clusters[bestIdx].feat[k]*n + feat[k]) / (n + 1)
			}
			clusters[bestIdx].count++
		} else {
			label := fmt.Sprintf("Speaker %d", len(clusters)+1)
			clusters = append(clusters, voiceCentroid{
				label: label,
				feat:  feat,
				count: 1,
			})
			out[i].Speaker = label
		}
	}
	return out
}

func extractAcousticFeatures(win []int16, sampleRate int) [3]float64 {
	if len(win) < 2 {
		return [3]float64{}
	}
	var zcr int
	var sumSq float64
	var diffSq float64
	prev := float64(win[0]) / 32768.0
	for i := 1; i < len(win); i++ {
		cur := float64(win[i]) / 32768.0
		if (prev >= 0 && cur < 0) || (prev < 0 && cur >= 0) {
			zcr++
		}
		sumSq += cur * cur
		d := cur - prev
		diffSq += d * d
		prev = cur
	}
	dur := float64(len(win)) / float64(sampleRate)
	zcrRate := (float64(zcr) / max(dur, 0.01)) / 1000.0 // kHz zero crossings
	rms := math.Sqrt(sumSq / float64(len(win)))
	logEnergy := math.Log10(rms*100.0 + 1.0)
	highFreqRatio := math.Sqrt(diffSq / max(sumSq, 1e-9))
	return [3]float64{zcrRate, highFreqRatio, logEnergy}
}

func featureDistance(a, b [3]float64) float64 {
	d0 := a[0] - b[0]
	d1 := a[1] - b[1]
	d2 := (a[2] - b[2]) * 0.35
	return math.Sqrt(d0*d0 + d1*d1 + d2*d2)
}

func mergeTranscriptSegments(micSegs, spkSegs []Segment) []Segment {
	merged := make([]Segment, 0, len(micSegs)+len(spkSegs))
	merged = append(merged, micSegs...)
	merged = append(merged, spkSegs...)
	sort.SliceStable(merged, func(i, j int) bool {
		return merged[i].StartSec < merged[j].StartSec
	})
	return merged
}
