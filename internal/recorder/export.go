package recorder

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/darin/braindump/internal/fsutil"
)

// AvailableExportFormats returns audio export formats supported on this host.
// "wav" is always available (pure Go); "mp3", "ogg", and "m4a" are included
// when ffmpeg is found on PATH.
func AvailableExportFormats(lookPath func(string) (string, error)) []string {
	formats := []string{"wav"}
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if p, err := lookPath("ffmpeg"); err == nil && strings.TrimSpace(p) != "" {
		formats = append(formats, "mp3", "ogg", "m4a")
	}
	return formats
}

// ExportAudioBytesToFile converts srcBytes (FLAC or WAV) to targetFormat and
// writes the result atomically to destPath.
func ExportAudioBytesToFile(
	srcBytes []byte,
	srcExt string,
	destPath string,
	targetFormat string,
	lookPath func(string) (string, error),
) error {
	cleanDest := strings.TrimSpace(destPath)
	if cleanDest == "" {
		return errors.New("recorder: destination path is required")
	}
	format := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(targetFormat), "."))
	if format == "" {
		format = strings.ToLower(strings.TrimPrefix(filepath.Ext(cleanDest), "."))
	}
	if len(srcBytes) == 0 {
		return errors.New("recorder: source audio is empty")
	}

	isFLAC := bytes.HasPrefix(srcBytes, []byte("fLaC")) || strings.EqualFold(srcExt, ".flac")

	if format == "wav" {
		var wavOut []byte
		if isFLAC {
			var err error
			wavOut, err = DecodeFLACToWAV(srcBytes)
			if err != nil {
				return err
			}
		} else {
			wavOut = srcBytes
		}
		return writeFileAtomicPath(cleanDest, wavOut)
	}

	switch format {
	case "mp3", "ogg", "m4a", "flac":
	default:
		return fmt.Errorf("recorder: unsupported export format %q", format)
	}

	if format == "flac" && isFLAC {
		return writeFileAtomicPath(cleanDest, srcBytes)
	}
	if format == "flac" && !isFLAC {
		flacOut, err := EncodeWAVToFLAC(srcBytes)
		if err != nil {
			return err
		}
		return writeFileAtomicPath(cleanDest, flacOut)
	}

	if lookPath == nil {
		lookPath = exec.LookPath
	}
	ffmpegPath, err := lookPath("ffmpeg")
	if err != nil || strings.TrimSpace(ffmpegPath) == "" {
		return fmt.Errorf("recorder: ffmpeg is required to export as .%s (export as .wav works without ffmpeg)", format)
	}

	inExt := srcExt
	if inExt == "" {
		if isFLAC {
			inExt = ".flac"
		} else {
			inExt = ".wav"
		}
	}
	tmpIn, err := os.CreateTemp("", "braindump-export-in-*"+inExt)
	if err != nil {
		return err
	}
	inPath := tmpIn.Name()
	defer func() {
		_ = tmpIn.Close()
		_ = os.Remove(inPath)
	}()
	if _, err := tmpIn.Write(srcBytes); err != nil {
		return err
	}
	if err := tmpIn.Close(); err != nil {
		return err
	}

	tmpOutPath := cleanDest + ".tmp." + format
	defer func() { _ = os.Remove(tmpOutPath) }()

	args := []string{"-y", "-i", inPath}
	switch format {
	case "mp3":
		args = append(args, "-c:a", "libmp3lame", "-q:a", "2")
	case "ogg":
		args = append(args, "-c:a", "libopus", "-b:a", "64k")
	case "m4a":
		args = append(args, "-c:a", "aac", "-b:a", "128k")
	}
	args = append(args, tmpOutPath)

	cmd := exec.Command(ffmpegPath, args...)
	if out, runErr := cmd.CombinedOutput(); runErr != nil {
		return fmt.Errorf("recorder: ffmpeg export failed: %w (%s)", runErr, strings.TrimSpace(string(out)))
	}
	return fsutil.RenameWithRetry(tmpOutPath, cleanDest)
}

func writeFileAtomicPath(destPath string, data []byte) error {
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".export-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := fsutil.RenameWithRetry(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
