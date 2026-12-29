package assets

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/darin/braindump/internal/ports"
)

var (
	ErrNilOpener         = errors.New("assets: ExternalFileOpener dependency is required")
	ErrExecutableBlocked = errors.New("assets: file type is not on the external-open allowlist")
)

// ExternalFileOpener launches a Mind file in the OS default application. The adapter
// resolves the Mind-relative path against its root; ExternalOpenService has already
// verified confinement and existence before calling it.
type ExternalFileOpener interface {
	OpenFile(ctx context.Context, mindRelPath string) error
}

// CustomAppFileOpener is an optional extension of ExternalFileOpener that launches
// a Mind file with a user-configured application binary or bundle instead of the OS default.
type CustomAppFileOpener interface {
	ExternalFileOpener
	OpenFileWithApp(ctx context.Context, mindRelPath, appPath string) error
}

// safeOpenExts is the allowlist of document, image, audio, and HTML types that may be handed to the
// OS default handler. Anything else (scripts, shortcuts, SVG, archives, extensionless
// files, the "other" category) must be opened by the user outside the app.
var safeOpenExts = map[string]struct{}{
	".pdf": {}, ".docx": {}, ".doc": {}, ".xlsx": {}, ".xls": {}, ".csv": {}, ".pptx": {}, ".ppt": {},
	".png": {}, ".jpg": {}, ".jpeg": {}, ".gif": {}, ".webp": {},
	".opus": {}, ".wav": {}, ".mp3": {}, ".m4a": {}, ".flac": {},
	".html": {}, ".htm": {},
}

// ExternalOpenService guards ExternalFileOpener with Mind confinement checks.
type ExternalOpenService struct {
	fs     ports.MindFS
	opener ExternalFileOpener
}

func NewExternalOpenService(fs ports.MindFS, opener ExternalFileOpener) (*ExternalOpenService, error) {
	if fs == nil {
		return nil, ErrNilMindFS
	}
	if opener == nil {
		return nil, ErrNilOpener
	}
	return &ExternalOpenService{fs: fs, opener: opener}, nil
}

// Open verifies relPath stays inside the Mind, exists, and has an allowlisted extension.
func (s *ExternalOpenService) Open(ctx context.Context, relPath string) error {
	return s.OpenWithApp(ctx, relPath, "")
}

// OpenWithApp verifies relPath and launches it with appPath when non-empty (or the OS default otherwise).
func (s *ExternalOpenService) OpenWithApp(ctx context.Context, relPath, appPath string) error {
	clean, err := ports.NormalizeMindPath(relPath, ports.WriteScopeUser, false)
	if err != nil {
		return err
	}
	// Trailing dots/spaces are ignored by Windows, so "a.sh." must be judged as ".sh".
	ext := strings.ToLower(path.Ext(strings.TrimRight(clean, ". ")))
	if _, ok := safeOpenExts[ext]; !ok {
		return fmt.Errorf("%w: %s", ErrExecutableBlocked, clean)
	}
	if _, err := s.fs.ReadFile(ctx, clean); err != nil {
		return err
	}
	trimmedApp := strings.TrimSpace(appPath)
	if trimmedApp != "" {
		if custom, ok := s.opener.(CustomAppFileOpener); ok {
			return custom.OpenFileWithApp(ctx, clean, trimmedApp)
		}
	}
	return s.opener.OpenFile(ctx, clean)
}
