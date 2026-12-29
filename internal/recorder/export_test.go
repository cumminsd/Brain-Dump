package recorder

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAvailableExportFormats(t *testing.T) {
	t.Parallel()

	noFFmpeg := AvailableExportFormats(func(string) (string, error) {
		return "", errors.New("not found")
	})
	if len(noFFmpeg) != 1 || noFFmpeg[0] != "wav" {
		t.Fatalf("expected [wav] without ffmpeg, got %v", noFFmpeg)
	}

	withFFmpeg := AvailableExportFormats(func(file string) (string, error) {
		if file == "ffmpeg" {
			return "/usr/bin/ffmpeg", nil
		}
		return "", errors.New("not found")
	})
	if len(withFFmpeg) != 4 || withFFmpeg[0] != "wav" {
		t.Fatalf("expected [wav mp3 ogg m4a] with ffmpeg, got %v", withFFmpeg)
	}
}

func TestExportAudioToFile_FLACToWAV(t *testing.T) {
	t.Parallel()

	origWAV, err := EncodeDualChannelWAV([]int16{100, -200, 300}, []int16{-100, 200, -300}, DefaultSampleRate)
	if err != nil {
		t.Fatal(err)
	}
	flacBytes, err := EncodeWAVToFLAC(origWAV)
	if err != nil {
		t.Fatal(err)
	}

	destPath := filepath.Join(t.TempDir(), "exported.wav")
	if err := ExportAudioBytesToFile(flacBytes, ".flac", destPath, "wav", nil); err != nil {
		t.Fatalf("ExportAudioBytesToFile(wav) error = %v", err)
	}
	got, err := os.ReadFile(destPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, origWAV) {
		t.Fatalf("exported WAV mismatch: got %d bytes, want %d bytes", len(got), len(origWAV))
	}
}
