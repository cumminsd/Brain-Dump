package ports_test

import (
	"context"
	"errors"
	"testing"

	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

func TestMindFS_ConfinementAndProtectedEventsGuard(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fs := testkit.NewInMemoryMindFS()

	t.Run("writes and reads regular Note atomically", func(t *testing.T) {
		err := fs.WriteFileAtomic(ctx, "Projects/Project-Alpha.md", []byte("# Alpha\n"), ports.WriteScopeUser)
		if err != nil {
			t.Fatalf("unexpected write error: %v", err)
		}

		got, err := fs.ReadFile(ctx, "Projects/Project-Alpha.md")
		if err != nil {
			t.Fatalf("unexpected read error: %v", err)
		}
		if string(got) != "# Alpha\n" {
			t.Fatalf("got %q, want %q", string(got), "# Alpha\n")
		}
	})

	t.Run("rejects path traversal outside Mind root", func(t *testing.T) {
		err := fs.WriteFileAtomic(ctx, "../escape.md", []byte("bad"), ports.WriteScopeUser)
		if !errors.Is(err, ports.ErrPathOutsideMind) {
			t.Fatalf("expected ErrPathOutsideMind, got %v", err)
		}
	})

	t.Run("blocks direct user writes into guarded events directory", func(t *testing.T) {
		err := fs.WriteFileAtomic(ctx, "events/2026-11-28T10-00-00.md", []byte("event"), ports.WriteScopeUser)
		if !errors.Is(err, ports.ErrProtectedEventsDir) {
			t.Fatalf("expected ErrProtectedEventsDir, got %v", err)
		}
	})

	t.Run("blocks direct user writes into protected .braindump directory", func(t *testing.T) {
		err := fs.WriteFileAtomic(ctx, ".braindump/wal/evil.md", []byte("bad"), ports.WriteScopeUser)
		if !errors.Is(err, ports.ErrProtectedSystemDir) {
			t.Fatalf("expected ErrProtectedSystemDir, got %v", err)
		}
	})

	t.Run("allows EventService scope to write inside guarded events directory", func(t *testing.T) {
		err := fs.WriteFileAtomic(ctx, "events/2026-11-28T10-00-00.md", []byte("# Sync\n"), ports.WriteScopeEventEngine)
		if err != nil {
			t.Fatalf("expected EventEngine write to succeed, got %v", err)
		}
	})
}

func TestBrowserOpener_SchemeAllowlist(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	opener := testkit.NewFakeBrowserOpener()

	if err := opener.OpenURL(ctx, "javascript:alert(1)"); !errors.Is(err, ports.ErrDisallowedURLScheme) {
		t.Fatalf("expected ErrDisallowedURLScheme for javascript URL, got %v", err)
	}
	if err := opener.OpenURL(ctx, "file:///etc/passwd"); !errors.Is(err, ports.ErrDisallowedURLScheme) {
		t.Fatalf("expected ErrDisallowedURLScheme for file URL, got %v", err)
	}
	if err := opener.OpenURL(ctx, "https://gocloud.dev/howto/blob/"); err != nil {
		t.Fatalf("expected https URL to succeed, got %v", err)
	}
	if len(opener.OpenedURLs()) != 1 || opener.OpenedURLs()[0] != "https://gocloud.dev/howto/blob/" {
		t.Fatalf("unexpected opened URLs: %v", opener.OpenedURLs())
	}
}

func TestCanonicalExternalURL(t *testing.T) {
	t.Parallel()

	got, err := ports.CanonicalExternalURL("  HTTPS://Example.com/a b?q=1 ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "https://Example.com/a%20b?q=1" {
		t.Fatalf("got %q", got)
	}

	for _, bad := range []string{"file:///etc/passwd", "", "javascript:alert(1)"} {
		if _, err := ports.CanonicalExternalURL(bad); !errors.Is(err, ports.ErrDisallowedURLScheme) {
			t.Fatalf("%q: got %v, want ErrDisallowedURLScheme", bad, err)
		}
	}
}

func TestValidatePublicExternalURL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		rawURL  string
		want    string
		wantErr error
	}{
		// Valid public URLs
		{
			name:   "valid https URL",
			rawURL: "https://example.com/path?a=1",
			want:   "https://example.com/path?a=1",
		},
		{
			name:   "valid http URL with whitespace and mixed-case scheme",
			rawURL: "  HTTPS://Example.Com/a b?q=1 ",
			want:   "https://Example.Com/a%20b?q=1",
		},
		{
			name:   "valid public IPv4",
			rawURL: "http://93.184.216.34/index.html",
			want:   "http://93.184.216.34/index.html",
		},
		{
			name:   "valid public IPv6",
			rawURL: "https://[2606:2800:220:1:248:1893:25c8:1946]/",
			want:   "https://[2606:2800:220:1:248:1893:25c8:1946]/",
		},
		{
			name:   "valid public domain with trailing dot",
			rawURL: "https://example.com./docs",
			want:   "https://example.com./docs",
		},

		// Non-HTTP(S) schemes
		{
			name:    "empty string",
			rawURL:  "",
			wantErr: ports.ErrDisallowedURLScheme,
		},
		{
			name:    "whitespace only",
			rawURL:  "   ",
			wantErr: ports.ErrDisallowedURLScheme,
		},
		{
			name:    "file scheme",
			rawURL:  "file:///etc/passwd",
			wantErr: ports.ErrDisallowedURLScheme,
		},
		{
			name:    "javascript scheme",
			rawURL:  "javascript:alert(1)",
			wantErr: ports.ErrDisallowedURLScheme,
		},
		{
			name:    "ftp scheme",
			rawURL:  "ftp://example.com/file.txt",
			wantErr: ports.ErrDisallowedURLScheme,
		},
		{
			name:    "data scheme",
			rawURL:  "data:text/plain,hello",
			wantErr: ports.ErrDisallowedURLScheme,
		},
		{
			name:    "https missing host",
			rawURL:  "https:///path",
			wantErr: ports.ErrDisallowedURLScheme,
		},

		// Loopback hosts & IPs
		{
			name:    "localhost",
			rawURL:  "http://localhost/admin",
			wantErr: ports.ErrDisallowedURLHost,
		},
		{
			name:    "localhost with trailing dot",
			rawURL:  "https://LOCALHOST./admin",
			wantErr: ports.ErrDisallowedURLHost,
		},
		{
			name:    "subdomain of localhost",
			rawURL:  "http://api.localhost:8080/v1",
			wantErr: ports.ErrDisallowedURLHost,
		},
		{
			name:    "IPv4 loopback 127.0.0.1",
			rawURL:  "http://127.0.0.1:8080/",
			wantErr: ports.ErrDisallowedURLHost,
		},
		{
			name:    "IPv4 loopback 127.0.0.5",
			rawURL:  "http://127.0.0.5/health",
			wantErr: ports.ErrDisallowedURLHost,
		},
		{
			name:    "IPv6 loopback",
			rawURL:  "https://[::1]:8443/metrics",
			wantErr: ports.ErrDisallowedURLHost,
		},

		// RFC1918 & IPv6 ULA private networks
		{
			name:    "RFC1918 10.0.0.0/8",
			rawURL:  "http://10.0.0.1/internal",
			wantErr: ports.ErrDisallowedURLHost,
		},
		{
			name:    "RFC1918 172.16.0.0/12",
			rawURL:  "http://172.16.0.1/internal",
			wantErr: ports.ErrDisallowedURLHost,
		},
		{
			name:    "RFC1918 192.168.0.0/16",
			rawURL:  "http://192.168.1.1/router",
			wantErr: ports.ErrDisallowedURLHost,
		},
		{
			name:    "IPv6 ULA fc00::/7",
			rawURL:  "http://[fd12:3456:789a::1]/",
			wantErr: ports.ErrDisallowedURLHost,
		},

		// Link-local (cloud metadata SSRF) & unspecified / multicast
		{
			name:    "AWS/GCP metadata 169.254.169.254",
			rawURL:  "http://169.254.169.254/latest/meta-data/",
			wantErr: ports.ErrDisallowedURLHost,
		},
		{
			name:    "IPv6 link-local",
			rawURL:  "http://[fe80::1]/",
			wantErr: ports.ErrDisallowedURLHost,
		},
		{
			name:    "IPv4 unspecified 0.0.0.0",
			rawURL:  "http://0.0.0.0:9000/",
			wantErr: ports.ErrDisallowedURLHost,
		},
		{
			name:    "IPv6 unspecified ::",
			rawURL:  "http://[::]/",
			wantErr: ports.ErrDisallowedURLHost,
		},
		{
			name:    "IPv4 multicast",
			rawURL:  "http://224.0.0.1/",
			wantErr: ports.ErrDisallowedURLHost,
		},

		// .local and .internal suffixes (including trailing dot)
		{
			name:    ".local suffix",
			rawURL:  "https://printer.local/status",
			wantErr: ports.ErrDisallowedURLHost,
		},
		{
			name:    ".local suffix with trailing dot",
			rawURL:  "https://printer.LOCAL./status",
			wantErr: ports.ErrDisallowedURLHost,
		},
		{
			name:    ".internal suffix",
			rawURL:  "http://metadata.google.internal/computeMetadata/v1/",
			wantErr: ports.ErrDisallowedURLHost,
		},
		{
			name:    ".internal suffix with trailing dot",
			rawURL:  "http://db.prod.internal./query",
			wantErr: ports.ErrDisallowedURLHost,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ports.ValidatePublicExternalURL(tc.rawURL)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ValidatePublicExternalURL(%q): err=%v, wantErr=%v", tc.rawURL, err, tc.wantErr)
			}
			if tc.wantErr == nil && got != tc.want {
				t.Fatalf("ValidatePublicExternalURL(%q): got=%q, want=%q", tc.rawURL, got, tc.want)
			}
		})
	}
}
