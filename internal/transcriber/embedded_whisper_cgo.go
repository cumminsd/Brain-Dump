//go:build whisper_cgo && cgo

package transcriber

/*
#cgo CFLAGS: -I${SRCDIR}/../../third_party/whisper.cpp/include -I${SRCDIR}/../../third_party/whisper.cpp/ggml/include
#cgo LDFLAGS: ${SRCDIR}/../../third_party/whisper.cpp/build/src/libwhisper.a ${SRCDIR}/../../third_party/whisper.cpp/build/ggml/src/libggml.a ${SRCDIR}/../../third_party/whisper.cpp/build/ggml/src/libggml-base.a ${SRCDIR}/../../third_party/whisper.cpp/build/ggml/src/libggml-cpu.a -lm -lstdc++ -lpthread
#cgo darwin LDFLAGS: -framework Accelerate -framework Metal -framework Foundation

#include <stdlib.h>
#include "whisper.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"
)

// EmbeddedWhisperAvailable reports whether in-process CGo whisper.cpp is compiled in.
func EmbeddedWhisperAvailable() bool {
	return true
}

// EmbeddedWhisperAdapter runs whisper.cpp directly in-process via CGo.
type EmbeddedWhisperAdapter struct {
	modelPath string
	modelName string
}

// NewEmbeddedWhisperAdapter constructs an in-process whisper.cpp Transcriber for modelPath.
func NewEmbeddedWhisperAdapter(modelPath string) (*EmbeddedWhisperAdapter, error) {
	clean := strings.TrimSpace(modelPath)
	if clean == "" {
		return nil, fmt.Errorf("%w: whisper model is required (install a Whisper model in Preferences -> AI)", ErrInvalidConfig)
	}
	info, err := os.Stat(clean)
	if err != nil || info.IsDir() {
		return nil, fmt.Errorf("%w: whisper model %q not found", ErrInvalidConfig, clean)
	}
	return &EmbeddedWhisperAdapter{
		modelPath: clean,
		modelName: strings.TrimSuffix(filepath.Base(clean), filepath.Ext(clean)),
	}, nil
}

// Transcribe runs whisper.cpp in-process on WAV audio bytes and returns timestamped segments.
func (a *EmbeddedWhisperAdapter) Transcribe(ctx context.Context, _ string, audioBytes []byte) (TranscriptResult, error) {
	if len(audioBytes) == 0 {
		return TranscriptResult{}, ErrEmptyAudio
	}
	if err := ctx.Err(); err != nil {
		return TranscriptResult{}, err
	}

	samples, sampleRate, err := decodeWAVToFloat32(audioBytes)
	if err != nil {
		return TranscriptResult{}, err
	}
	if sampleRate != 16000 {
		return TranscriptResult{}, fmt.Errorf("%w: embedded whisper requires 16000 Hz WAV, got %d Hz", ErrInvalidConfig, sampleRate)
	}
	if len(samples) == 0 {
		return TranscriptResult{Provider: ProviderLocalWhisper, Model: a.modelName}, nil
	}

	cModelPath := C.CString(a.modelPath)
	defer C.free(unsafe.Pointer(cModelPath))

	cparams := C.whisper_context_default_params()
	wctx := C.whisper_init_from_file_with_params(cModelPath, cparams)
	if wctx == nil {
		return TranscriptResult{}, fmt.Errorf("%w: failed to initialize whisper model %q", ErrTranscriptionFailed, a.modelPath)
	}
	defer C.whisper_free(wctx)

	wparams := C.whisper_full_default_params(C.WHISPER_SAMPLING_GREEDY)
	threads := runtime.NumCPU()
	if threads > 8 {
		threads = 8
	}
	if threads < 1 {
		threads = 1
	}
	wparams.n_threads = C.int(threads)
	wparams.print_progress = C.bool(false)
	wparams.print_realtime = C.bool(false)
	wparams.print_timestamps = C.bool(false)

	rc := C.whisper_full(
		wctx,
		wparams,
		(*C.float)(unsafe.Pointer(&samples[0])),
		C.int(len(samples)),
	)
	if rc != 0 {
		return TranscriptResult{}, fmt.Errorf("%w: whisper_full returned %d", ErrTranscriptionFailed, int(rc))
	}

	nSegs := int(C.whisper_full_n_segments(wctx))
	segments := make([]Segment, 0, nSegs)
	var textParts []string
	for i := range nSegs {
		t0 := float64(C.whisper_full_get_segment_t0(wctx, C.int(i))) / 100.0
		t1 := float64(C.whisper_full_get_segment_t1(wctx, C.int(i))) / 100.0
		cTxt := C.whisper_full_get_segment_text(wctx, C.int(i))
		if cTxt == nil {
			continue
		}
		txt := strings.TrimSpace(C.GoString(cTxt))
		if txt == "" {
			continue
		}
		segments = append(segments, Segment{
			StartSec: t0,
			EndSec:   t1,
			Text:     txt,
		})
		textParts = append(textParts, txt)
	}

	if err := ctx.Err(); err != nil {
		return TranscriptResult{}, errors.Join(ErrTranscriptionFailed, err)
	}

	return TranscriptResult{
		Text:     strings.Join(textParts, " "),
		Segments: segments,
		Provider: ProviderLocalWhisper,
		Model:    a.modelName,
	}, nil
}
