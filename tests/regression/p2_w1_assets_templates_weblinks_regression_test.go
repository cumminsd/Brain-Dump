//go:build regression

package regression_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/assets"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/templates"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/weblinks"
)

func TestPhase2W1_Regression_FilenameGoldens(t *testing.T) {
	t.Parallel()
	golden := []struct{ in, want string }{
		{"Screenshot 2026-11-28 at 2.30.05 PM.PNG", "Screenshot-2026-11-28-at-2.30.05-PM.png"},
		{"../../.ssh/id_rsa", "id_rsa"},
		{"report.final.v2.XLSX", "report.final.v2.xlsx"},
		{"..", "file"},
		{"日本語 メモ.docx", "日本語-メモ.docx"},
		{"name with <script>.pdf", "name-with-script.pdf"},
		{"trailing.dots...", "trailing.dots"},
	}
	for _, g := range golden {
		if got := assets.SanitizeFilename(g.in); got != g.want {
			t.Errorf("SanitizeFilename(%q) = %q, want %q", g.in, got, g.want)
		}
	}
}

func TestPhase2W1_Regression_TraversalNamesStayInsideAssets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()
	router, _ := assets.NewRouter(fs, testkit.NewFixedClock(time.Now()))
	for _, name := range []string{"../../events/x.png", `..\..\events\x.md`, "/etc/passwd", "events/2026-01-01T00-00-00.md"} {
		res, err := router.Route(ctx, name, []byte("x"))
		if err != nil {
			t.Fatalf("Route(%q): %v", name, err)
		}
		if !strings.HasPrefix(res.RelPath, "assets/") || strings.Contains(res.RelPath, "..") {
			t.Errorf("Route(%q) escaped: %s", name, res.RelPath)
		}
	}
	files, _ := fs.ListFiles(ctx)
	for _, f := range files {
		if !strings.HasPrefix(f.RelPath, "assets/") {
			t.Errorf("stray file %s", f.RelPath)
		}
	}
}

func TestPhase2W1_Regression_TemplateAndLinkGoldens(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, _ := templates.NewService(testkit.NewFixedClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)))
	if got := svc.Render("{{title}}{{title}} {{ date}} {{date}}} {{open", "T"); got != "TT 2026-01-02 2026-01-02} {{open" {
		t.Errorf("Render golden = %q", got)
	}

	fs := testkit.NewInMemoryMindFS()
	for _, link := range []string{"events/sub/x", "[[events/2026-11-28T10-00-00|alias]]", `events\x`} {
		if _, err := svc.MaterializeUnresolvedLink(ctx, fs, link, ""); !errors.Is(err, ports.ErrProtectedEventsDir) {
			t.Errorf("%q: want ErrProtectedEventsDir, got %v", link, err)
		}
	}
	// Names that merely start with "events" (even "events.md") are ordinary Notes, not the guarded dir.
	note, err := svc.MaterializeUnresolvedLink(ctx, fs, "[[events-planning]]", "")
	if err != nil || note.RelPath != "events-planning.md" {
		t.Errorf("events-planning: %+v %v", note, err)
	}
	// Unicode and spaces in the target survive.
	note, err = svc.MaterializeUnresolvedLink(ctx, fs, "[[Café Notes/Zoë Smith#Top|Z]]", "")
	if err != nil || note.RelPath != "Café Notes/Zoë Smith.md" || note.Content != "# Zoë Smith\n" {
		t.Errorf("unicode: %+v %v", note, err)
	}
}

func TestPhase2W1_Regression_MetadataGoldens(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, html string
		want       weblinks.Metadata
	}{
		{"single-quoted, unquoted, reversed attrs",
			`<head><meta content='A &lt;b&gt; desc' name=description><link href=/f.ico rel="shortcut icon"></head>`,
			weblinks.Metadata{Description: "A <b> desc", FaviconURL: "https://ex.com/f.ico"}},
		{"multiline title",
			"<head><title>\n  Line one\n  line two\n</title></head>",
			weblinks.Metadata{Title: "Line one line two", FaviconURL: "https://ex.com/favicon.ico"}},
		{"apple-touch-icon only",
			`<head><link rel="apple-touch-icon" href="/a.png"></head>`,
			weblinks.Metadata{FaviconURL: "https://ex.com/a.png"}},
		{"data URI icon rejected",
			`<head><link rel="icon" href="data:image/png;base64,AAAA"></head>`,
			weblinks.Metadata{FaviconURL: "https://ex.com/favicon.ico"}},
		{"truncated document without </head>",
			`<head><title>Cut off`,
			weblinks.Metadata{FaviconURL: "https://ex.com/favicon.ico"}},
		{"cross-origin protocol-relative icon",
			`<head><link rel="icon" href="//cdn.ex.net/i.png"></head>`,
			weblinks.Metadata{FaviconURL: "https://cdn.ex.net/i.png"}},
	}
	for _, c := range cases {
		if got := weblinks.ParseMetadata([]byte(c.html), "https://ex.com/p"); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestPhase2W1_Regression_SSRFLiteralGoldens(t *testing.T) {
	t.Parallel()
	for _, h := range []string{"127.0.0.1", "127.1.2.3", "0.0.0.0", "10.255.255.255", "172.31.0.1", "192.168.0.1",
		"169.254.169.254", "[::1]", "[::ffff:10.0.0.1]", "[fd00::1]", "100.100.100.200", "LOCALHOST", "api.localhost", "localhost."} {
		if err := weblinks.BlockPrivateHosts(h); !errors.Is(err, weblinks.ErrBlockedHost) {
			t.Errorf("%q not blocked: %v", h, err)
		}
	}
	for _, h := range []string{"172.32.0.1", "11.0.0.1", "93.184.216.34", "example.com"} {
		if err := weblinks.BlockPrivateHosts(h); err != nil {
			t.Errorf("%q wrongly blocked: %v", h, err)
		}
	}
}
