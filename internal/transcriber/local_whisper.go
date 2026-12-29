package transcriber

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var whisperLinePattern = regexp.MustCompile(`^\[(\d{2}:\d{2}(?::\d{2})?[.,]\d{3})\s*-->\s*(\d{2}:\d{2}(?::\d{2})?[.,]\d{3})\]\s*(.*)$`)

var allowedWhisperBins = map[string]bool{
	"whisper-cli":     true,
	"whisper-cli.exe": true,
	"whisper-cpp":     true,
	"whisper-cpp.exe": true,
	"main":            true,
	"main.exe":        true,
}

// LocalWhisperConfig configures the offline whisper.cpp / whisper-cli adapter.
type LocalWhisperConfig struct {
	BinaryPath string
	ModelPath  string
	Language   string
	LookPath   func(string) (string, error)
	Stat       func(string) (os.FileInfo, error)
}

// LocalWhisperAdapter runs whisper.cpp / whisper-cli offline via an injected CommandRunner.
type LocalWhisperAdapter struct {
	binaryPath string
	modelPath  string
	language   string
	runner     CommandRunner
}

// NewLocalWhisperAdapter validates binaryPath and modelPath (fail-fast) and constructs the adapter.
func NewLocalWhisperAdapter(cfg LocalWhisperConfig, runner CommandRunner) (*LocalWhisperAdapter, error) {
	if runner == nil {
		return nil, ErrNilCommandRunner
	}

	lookPath := cfg.LookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	statFn := cfg.Stat
	if statFn == nil {
		statFn = os.Stat
	}

	bin := strings.TrimSpace(cfg.BinaryPath)
	if bin == "" {
		return nil, fmt.Errorf("%w: binaryPath is required", ErrInvalidConfig)
	}
	if err := validateBinaryPath(bin, lookPath, statFn); err != nil {
		return nil, err
	}

	model := strings.TrimSpace(cfg.ModelPath)
	if model == "" {
		return nil, fmt.Errorf("%w: modelPath is required", ErrInvalidConfig)
	}
	if err := validateRegularFile(model, "modelPath", statFn); err != nil {
		return nil, err
	}

	return &LocalWhisperAdapter{
		binaryPath: bin,
		modelPath:  model,
		language:   strings.TrimSpace(cfg.Language),
		runner:     runner,
	}, nil
}

func validateBinaryPath(bin string, lookPath func(string) (string, error), statFn func(string) (os.FileInfo, error)) error {
	base := strings.ToLower(filepath.Base(bin))
	if !allowedWhisperBins[base] {
		return fmt.Errorf("%w: unsupported whisper binary %q", ErrInvalidConfig, bin)
	}
	if strings.ContainsAny(bin, `/\`) {
		return validateRegularFile(bin, "binaryPath", statFn)
	}
	if _, err := lookPath(bin); err != nil {
		return fmt.Errorf("%w: binaryPath %q not found in PATH: %v", ErrInvalidConfig, bin, err)
	}
	return nil
}

func validateRegularFile(p, field string, statFn func(string) (os.FileInfo, error)) error {
	info, err := statFn(p)
	if err != nil {
		return fmt.Errorf("%w: %s %q: %v", ErrInvalidConfig, field, p, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%w: %s %q must be a file, not a directory", ErrInvalidConfig, field, p)
	}
	return nil
}

// Transcribe writes audioBytes to a temporary file, invokes whisper-cli, parses the output,
// and removes the temporary file before returning.
func (a *LocalWhisperAdapter) Transcribe(ctx context.Context, filename string, audioBytes []byte) (TranscriptResult, error) {
	if len(audioBytes) == 0 {
		return TranscriptResult{}, ErrEmptyAudio
	}
	if err := ctx.Err(); err != nil {
		return TranscriptResult{}, err
	}

	ext := filepath.Ext(strings.TrimSpace(filename))
	if ext == "" {
		ext = ".wav"
	}
	if bytes.HasPrefix(audioBytes, []byte("fLaC")) {
		wavBytes, decErr := decodeFLACToWAV(audioBytes)
		if decErr != nil {
			return TranscriptResult{}, fmt.Errorf("%w: %v", ErrTranscriptionFailed, decErr)
		}
		audioBytes = wavBytes
		ext = ".wav"
	}

	tmpFile, err := os.CreateTemp("", "braindump-whisper-*"+ext)
	if err != nil {
		return TranscriptResult{}, fmt.Errorf("%w: create temp audio file: %v", ErrTranscriptionFailed, err)
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if _, err := tmpFile.Write(audioBytes); err != nil {
		_ = tmpFile.Close()
		return TranscriptResult{}, fmt.Errorf("%w: write temp audio file: %v", ErrTranscriptionFailed, err)
	}
	if err := tmpFile.Close(); err != nil {
		return TranscriptResult{}, fmt.Errorf("%w: close temp audio file: %v", ErrTranscriptionFailed, err)
	}

	args := []string{"-m", a.modelPath, "-f", tmpPath}
	if a.language != "" {
		args = append(args, "-l", a.language)
	}

	out, err := a.runner.Run(ctx, a.binaryPath, args...)
	if err != nil {
		return TranscriptResult{}, fmt.Errorf("%w: whisper-cli failed: %v", ErrTranscriptionFailed, err)
	}

	res := parseWhisperOutput(out)
	res.Provider = ProviderLocalWhisper
	res.Model = filepath.Base(a.modelPath)
	return res, nil
}

func parseWhisperOutput(raw []byte) TranscriptResult {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return TranscriptResult{}
	}

	if trimmed[0] == '{' {
		if res, ok := parseWhisperJSON(trimmed); ok {
			return res
		}
	}

	lines := strings.Split(string(trimmed), "\n")
	var segments []Segment
	var parts []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if m := whisperLinePattern.FindStringSubmatch(line); len(m) == 4 {
			start, ok1 := parseTimestampSec(m[1])
			end, ok2 := parseTimestampSec(m[2])
			text := strings.TrimSpace(m[3])
			if ok1 && ok2 && text != "" {
				segments = append(segments, Segment{
					StartSec: start,
					EndSec:   end,
					Text:     text,
				})
				parts = append(parts, text)
				continue
			}
		}
		parts = append(parts, line)
	}

	return TranscriptResult{
		Text:     strings.Join(parts, " "),
		Segments: segments,
	}
}

type whisperCPPJSON struct {
	Text          string `json:"text"`
	Transcription []struct {
		Timestamps struct {
			From string `json:"from"`
			To   string `json:"to"`
		} `json:"timestamps"`
		Text string `json:"text"`
	} `json:"transcription"`
	Segments []struct {
		Start float64 `json:"start"`
		End   float64 `json:"end"`
		Text  string  `json:"text"`
	} `json:"segments"`
}

func parseWhisperJSON(raw []byte) (TranscriptResult, bool) {
	var doc whisperCPPJSON
	if err := json.Unmarshal(raw, &doc); err != nil {
		return TranscriptResult{}, false
	}

	var segments []Segment
	var parts []string

	for _, item := range doc.Transcription {
		start, ok1 := parseTimestampSec(item.Timestamps.From)
		end, ok2 := parseTimestampSec(item.Timestamps.To)
		text := strings.TrimSpace(item.Text)
		if ok1 && ok2 && text != "" {
			segments = append(segments, Segment{
				StartSec: start,
				EndSec:   end,
				Text:     text,
			})
			parts = append(parts, text)
		}
	}

	if len(segments) == 0 && len(doc.Segments) > 0 {
		for _, seg := range doc.Segments {
			text := strings.TrimSpace(seg.Text)
			if text == "" {
				continue
			}
			segments = append(segments, Segment{
				StartSec: seg.Start,
				EndSec:   seg.End,
				Text:     text,
			})
			parts = append(parts, text)
		}
	}

	fullText := strings.TrimSpace(doc.Text)
	if fullText == "" {
		fullText = strings.Join(parts, " ")
	}
	if fullText == "" && len(segments) == 0 {
		return TranscriptResult{}, false
	}

	return TranscriptResult{
		Text:     fullText,
		Segments: segments,
	}, true
}

func parseTimestampSec(ts string) (float64, bool) {
	ts = strings.ReplaceAll(strings.TrimSpace(ts), ",", ".")
	dotIdx := strings.IndexByte(ts, '.')
	if dotIdx < 0 {
		return 0, false
	}
	ms, err := strconv.Atoi(ts[dotIdx+1:])
	if err != nil {
		return 0, false
	}
	clockParts := strings.Split(ts[:dotIdx], ":")
	switch len(clockParts) {
	case 2:
		mins, err1 := strconv.Atoi(clockParts[0])
		secs, err2 := strconv.Atoi(clockParts[1])
		if err1 != nil || err2 != nil {
			return 0, false
		}
		return float64(mins*60+secs) + float64(ms)/1000.0, true
	case 3:
		hrs, err1 := strconv.Atoi(clockParts[0])
		mins, err2 := strconv.Atoi(clockParts[1])
		secs, err3 := strconv.Atoi(clockParts[2])
		if err1 != nil || err2 != nil || err3 != nil {
			return 0, false
		}
		return float64(hrs*3600+mins*60+secs) + float64(ms)/1000.0, true
	default:
		return 0, false
	}
}
