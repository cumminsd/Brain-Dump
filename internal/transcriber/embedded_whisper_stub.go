//go:build !whisper_cgo || !cgo

package transcriber

import "errors"

// ErrEmbeddedWhisperUnavailable indicates the binary was built without -tags whisper_cgo.
var ErrEmbeddedWhisperUnavailable = errors.New("transcriber: embedded whisper.cpp is not compiled into this build")

// EmbeddedWhisperAvailable reports whether in-process CGo whisper.cpp is compiled in.
func EmbeddedWhisperAvailable() bool {
	return false
}

// NewEmbeddedWhisperAdapter returns ErrEmbeddedWhisperUnavailable when built without -tags whisper_cgo.
func NewEmbeddedWhisperAdapter(_ string) (Transcriber, error) {
	return nil, ErrEmbeddedWhisperUnavailable
}
