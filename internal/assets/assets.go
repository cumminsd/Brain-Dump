// Package assets routes attachments (pasted images, dropped files, recordings)
// into the typed assets/<category>/ folders of a Mind.
package assets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strings"
	"sync"
	"unicode"

	"github.com/darin/braindump/internal/ports"
)

var (
	ErrNilMindFS    = errors.New("assets: MindFS dependency is required")
	ErrNilClock     = errors.New("assets: Clock dependency is required")
	ErrEmptyContent = errors.New("assets: content must not be empty")
)

// Category is a typed sub-folder under assets/.
type Category string

const (
	CategoryImages     Category = "images"
	CategoryPDFs       Category = "pdfs"
	CategoryWord       Category = "word"
	CategoryExcel      Category = "excel"
	CategoryPowerPoint Category = "powerpoint"
	CategoryAudio      Category = "audio"
	CategoryOther      Category = "other"
)

var extCategories = map[string]Category{
	".png": CategoryImages, ".jpg": CategoryImages, ".jpeg": CategoryImages,
	".gif": CategoryImages, ".webp": CategoryImages, ".svg": CategoryImages,
	".pdf":  CategoryPDFs,
	".docx": CategoryWord, ".doc": CategoryWord,
	".xlsx": CategoryExcel, ".xls": CategoryExcel, ".csv": CategoryExcel,
	".pptx": CategoryPowerPoint, ".ppt": CategoryPowerPoint,
	".opus": CategoryAudio, ".wav": CategoryAudio, ".mp3": CategoryAudio, ".m4a": CategoryAudio,
}

const (
	assetsRoot     = "assets"
	shortSHALen    = 8
	maxStemRunes   = 100
	pasteTimeStamp = "2006-01-02T15-04-05"
)

// CategoryForFilename deterministically maps a filename's extension to its category.
func CategoryForFilename(name string) Category {
	if c, ok := extCategories[strings.ToLower(path.Ext(name))]; ok {
		return c
	}
	return CategoryOther
}

// SanitizeFilename reduces an arbitrary client-supplied name to a safe base filename.
func SanitizeFilename(name string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)

	stem = cleanSegment(stem)
	ext = strings.ToLower(cleanSegment(ext))
	if ext != "" {
		ext = "." + strings.TrimLeft(ext, ".-")
		if ext == "." {
			ext = ""
		}
	}
	if r := []rune(stem); len(r) > maxStemRunes {
		stem = string(r[:maxStemRunes])
	}
	if stem == "" {
		stem = "file"
	}
	return stem + ext
}

// cleanSegment keeps letters, digits, '.', '_' and '-'; everything else collapses to a single '-'.
func cleanSegment(s string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '.':
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-.")
}

// Result describes where an asset landed and the Markdown to insert for it.
type Result struct {
	RelPath       string
	Category      Category
	Created       bool // false when identical content already existed at RelPath
	LinkMarkdown  string
	EmbedMarkdown string
}

// Router stores attachments deterministically inside a Mind.
type Router struct {
	fs    ports.MindFS
	clock ports.Clock
	// mu serializes check-then-write so concurrent routes of the same name cannot overwrite each other.
	mu sync.Mutex
}

func NewRouter(fs ports.MindFS, clock ports.Clock) (*Router, error) {
	if fs == nil {
		return nil, ErrNilMindFS
	}
	if clock == nil {
		return nil, ErrNilClock
	}
	return &Router{fs: fs, clock: clock}, nil
}

// RoutePastedImage stores clipboard PNG bytes as assets/images/paste-<timestamp>.png.
func (r *Router) RoutePastedImage(ctx context.Context, data []byte) (Result, error) {
	return r.Route(ctx, "paste-"+r.clock.Now().Format(pasteTimeStamp)+".png", data)
}

// Route writes data under assets/<category>/<sanitized name>. Identical content at the
// target is reused; differing content gets a "-<short sha256>" suffix. Existing assets
// are never overwritten.
func (r *Router) Route(ctx context.Context, filename string, data []byte) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if len(data) == 0 {
		return Result{}, ErrEmptyContent
	}
	name := SanitizeFilename(filename)
	cat := CategoryForFilename(name)
	sum := sha256.Sum256(data)
	short := hex.EncodeToString(sum[:])[:shortSHALen]

	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	candidates := []string{name, stem + "-" + short + ext}

	r.mu.Lock()
	defer r.mu.Unlock()

	for i, candidate := range candidates {
		rel := path.Join(assetsRoot, string(cat), candidate)
		existing, err := r.fs.ReadFile(ctx, rel)
		switch {
		case errors.Is(err, ports.ErrFileNotFound):
			if err := r.fs.WriteFileAtomic(ctx, rel, data, ports.WriteScopeUser); err != nil {
				return Result{}, fmt.Errorf("assets: write %s: %w", rel, err)
			}
			return newResult(rel, cat, true), nil
		case err != nil:
			return Result{}, fmt.Errorf("assets: inspect %s: %w", rel, err)
		case bytes.Equal(existing, data):
			return newResult(rel, cat, false), nil
		case i == len(candidates)-1:
			return Result{}, fmt.Errorf("assets: %s exists with different content", rel)
		}
	}
	return Result{}, errors.New("assets: unreachable")
}

func newResult(rel string, cat Category, created bool) Result {
	return Result{
		RelPath:       rel,
		Category:      cat,
		Created:       created,
		LinkMarkdown:  "[[" + rel + "]]",
		EmbedMarkdown: "![[" + rel + "]]",
	}
}
