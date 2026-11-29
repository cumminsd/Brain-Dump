package weblinks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/darin/braindump/internal/ports"
)

var (
	ErrNilHTTPClient    = errors.New("weblinks: HTTP client is required")
	ErrNilHostGuard     = errors.New("weblinks: host guard is required")
	ErrInvalidLimits    = errors.New("weblinks: timeout and max body bytes must be positive")
	ErrBlockedHost      = errors.New("weblinks: host is not allowed (loopback, private or link-local)")
	ErrNotHTML          = errors.New("weblinks: response is not HTML")
	ErrBadStatus        = errors.New("weblinks: unexpected HTTP status")
	ErrTooManyRedirects = errors.New("weblinks: too many redirects")
)

const (
	maxRedirects = 5
	userAgent    = "BookmarkCardFetcher/1.0"
)

// Page is a fetched HTML document and the URL it was finally served from.
type Page struct {
	FinalURL string
	HTML     []byte
}

// PageFetcher retrieves a page for unfurling.
type PageFetcher interface {
	Fetch(ctx context.Context, rawURL string) (Page, error)
}

// HTTPDoer is the subset of *http.Client the fetcher needs.
type HTTPDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

// HostGuard rejects hosts that must not be contacted. Production wiring injects
// BlockPrivateHosts; a test that targets a loopback server injects an allow-all guard.
type HostGuard func(host string) error

// IsBlockedIP reports whether ip is loopback, private, link-local, multicast,
// unspecified, carrier-grade NAT or reserved.
func IsBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		return ip4[0] == 0 || ip4[0] >= 240 || (ip4[0] == 100 && ip4[1]&0xC0 == 64)
	}
	return false
}

// BlockPrivateHosts rejects IP literals in blocked ranges and localhost names. Hostnames
// that resolve to blocked IPs are stopped at dial time by NewSafeHTTPClient.
func BlockPrivateHosts(host string) error {
	h := strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return fmt.Errorf("%w: %s", ErrBlockedHost, host)
	}
	if ip := net.ParseIP(h); ip != nil && IsBlockedIP(ip) {
		return fmt.Errorf("%w: %s", ErrBlockedHost, host)
	}
	return nil
}

// NewSafeHTTPClient returns a client that refuses to connect to blocked IPs (checked on
// the resolved address, so DNS rebinding and redirects cannot bypass it), ignores proxy
// environment variables, and validates every redirect hop.
func NewSafeHTTPClient() *http.Client {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return fmt.Errorf("%w: %s", ErrBlockedHost, address)
			}
			if IsBlockedIP(net.ParseIP(host)) {
				return fmt.Errorf("%w: %s", ErrBlockedHost, host)
			}
			return nil
		},
	}
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           dialer.DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 10 * time.Second,
			DisableKeepAlives:     true,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return ErrTooManyRedirects
			}
			if err := ports.ValidateExternalURL(req.URL.String()); err != nil {
				return err
			}
			return BlockPrivateHosts(req.URL.Hostname())
		},
	}
}

// HTTPFetcher is a PageFetcher over net/http with bounded time and size.
type HTTPFetcher struct {
	client   HTTPDoer
	guard    HostGuard
	timeout  time.Duration
	maxBytes int64
}

func NewHTTPFetcher(client HTTPDoer, guard HostGuard, timeout time.Duration, maxBytes int64) (*HTTPFetcher, error) {
	if client == nil {
		return nil, ErrNilHTTPClient
	}
	if guard == nil {
		return nil, ErrNilHostGuard
	}
	if timeout <= 0 || maxBytes <= 0 {
		return nil, ErrInvalidLimits
	}
	return &HTTPFetcher{client: client, guard: guard, timeout: timeout, maxBytes: maxBytes}, nil
}

func (f *HTTPFetcher) Fetch(ctx context.Context, rawURL string) (Page, error) {
	if err := ports.ValidateExternalURL(rawURL); err != nil {
		return Page{}, err
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return Page{}, ports.ErrDisallowedURLScheme
	}
	if err := f.guard(u.Hostname()); err != nil {
		return Page{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, f.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Page{}, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")

	resp, err := f.client.Do(req)
	if err != nil {
		return Page{}, fmt.Errorf("weblinks: fetch: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return Page{}, fmt.Errorf("%w: %d", ErrBadStatus, resp.StatusCode)
	}
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mediaType != "text/html" && mediaType != "application/xhtml+xml" {
		return Page{}, fmt.Errorf("%w: %q", ErrNotHTML, mediaType)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, f.maxBytes))
	if err != nil {
		return Page{}, fmt.Errorf("weblinks: read body: %w", err)
	}
	return Page{FinalURL: resp.Request.URL.String(), HTML: body}, nil
}
