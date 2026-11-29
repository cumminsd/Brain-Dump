// Package weblinks unfurls external URLs into privacy-safe Web Bookmark Cards and caches
// them inside the Mind so cards render offline after the first successful fetch.
package weblinks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/darin/braindump/internal/ports"
)

var (
	ErrNilFetcher = errors.New("weblinks: PageFetcher dependency is required")
	ErrNilMindFS  = errors.New("weblinks: MindFS dependency is required")
)

const cacheDir = ".braindump/cache/bookmarks"

// Card is the data a `![Title](https://...)` bookmark card renders from.
type Card struct {
	URL         string `json:"url"`
	Domain      string `json:"domain"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	FaviconURL  string `json:"faviconUrl,omitempty"`
	// Fallback is true when the page could not be fetched and nothing was cached.
	// Fallback cards are never persisted; Reason says why the fetch failed.
	Fallback bool   `json:"fallback,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// Service resolves bookmark cards through the cache, then the network.
type Service struct {
	fetcher PageFetcher
	fs      ports.MindFS
}

func NewService(fetcher PageFetcher, fs ports.MindFS) (*Service, error) {
	if fetcher == nil {
		return nil, ErrNilFetcher
	}
	if fs == nil {
		return nil, ErrNilMindFS
	}
	return &Service{fetcher: fetcher, fs: fs}, nil
}

// Card returns the bookmark card for rawURL. Order: validate, cache, fetch (and cache).
// Policy rejections (bad scheme, blocked host) and caller cancellation are returned as
// errors. Any other fetch failure (offline, timeout, non-HTML, HTTP error) degrades to a
// minimal {url, domain, fallback title} card that is not cached, so a later call retries.
func (s *Service) Card(ctx context.Context, rawURL string) (Card, error) {
	rawURL = strings.TrimSpace(rawURL)
	if err := ports.ValidateExternalURL(rawURL); err != nil {
		return Card{}, err
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return Card{}, ports.ErrDisallowedURLScheme
	}
	domain := strings.ToLower(parsed.Hostname())
	cachePath := cacheFile(rawURL)

	if cached, ok, err := s.readCache(ctx, cachePath, rawURL); err != nil {
		return Card{}, err
	} else if ok {
		return cached, nil
	}

	page, err := s.fetcher.Fetch(ctx, rawURL)
	if err != nil {
		if errors.Is(err, ErrBlockedHost) || errors.Is(err, context.Canceled) || ctx.Err() != nil {
			return Card{}, err
		}
		return Card{URL: rawURL, Domain: domain, Title: domain, Fallback: true, Reason: err.Error()}, nil
	}

	base := page.FinalURL
	if base == "" {
		base = rawURL
	}
	meta := ParseMetadata(page.HTML, base)
	card := Card{
		URL:         rawURL,
		Domain:      domain,
		Title:       firstNonEmpty(meta.Title, domain),
		Description: meta.Description,
		FaviconURL:  meta.FaviconURL,
	}
	data, err := json.Marshal(card)
	if err != nil {
		return Card{}, fmt.Errorf("weblinks: encode card: %w", err)
	}
	if err := s.fs.WriteFileAtomic(ctx, cachePath, data, ports.WriteScopeSystem); err != nil {
		return Card{}, fmt.Errorf("weblinks: write cache: %w", err)
	}
	return card, nil
}

// readCache returns a cached card. A missing, undecodable, or mismatched entry is a cache
// miss (the cache is derived data and is rewritten on the next successful fetch); real
// I/O errors are returned.
func (s *Service) readCache(ctx context.Context, cachePath, rawURL string) (Card, bool, error) {
	data, err := s.fs.ReadFile(ctx, cachePath)
	if errors.Is(err, ports.ErrFileNotFound) {
		return Card{}, false, nil
	}
	if err != nil {
		return Card{}, false, fmt.Errorf("weblinks: read cache: %w", err)
	}
	var card Card
	if json.Unmarshal(data, &card) != nil || card.URL != rawURL || card.Fallback {
		return Card{}, false, nil
	}
	return card, true, nil
}

func cacheFile(rawURL string) string {
	sum := sha256.Sum256([]byte(rawURL))
	return cacheDir + "/" + hex.EncodeToString(sum[:]) + ".json"
}
