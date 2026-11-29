package weblinks

import (
	"html"
	"net/url"
	"regexp"
	"strings"
)

const (
	maxTitleRunes       = 200
	maxDescriptionRunes = 300
)

// Metadata is what we extract from a page's <head>.
type Metadata struct {
	Title       string
	Description string
	FaviconURL  string
}

var (
	headEndRe = regexp.MustCompile(`(?i)</head\s*>|<body[\s>]`)
	titleRe   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title\s*>`)
	metaRe    = regexp.MustCompile(`(?is)<meta\s[^>]*>`)
	linkRe    = regexp.MustCompile(`(?is)<link\s[^>]*>`)
	attrRe    = regexp.MustCompile(`(?is)([a-zA-Z_:][-a-zA-Z0-9_:.]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
)

// ParseMetadata extracts title, description and favicon from the <head> of an HTML document.
// og:title / og:description win over <title> / meta description. Relative favicon URLs are
// resolved against baseURL; when no usable icon is declared, /favicon.ico is used.
func ParseMetadata(doc []byte, baseURL string) Metadata {
	head := string(doc)
	if loc := headEndRe.FindStringIndex(head); loc != nil {
		head = head[:loc[0]]
	}
	base, _ := url.Parse(baseURL)

	var htmlTitle, ogTitle, desc, ogDesc, icon, fallbackIcon string
	if m := titleRe.FindStringSubmatch(head); m != nil {
		htmlTitle = clean(m[1], maxTitleRunes)
	}
	for _, tag := range metaRe.FindAllString(head, -1) {
		attrs := parseAttrs(tag)
		key := strings.ToLower(firstNonEmpty(attrs["property"], attrs["name"]))
		switch key {
		case "og:title":
			ogTitle = clean(attrs["content"], maxTitleRunes)
		case "og:description":
			ogDesc = clean(attrs["content"], maxDescriptionRunes)
		case "description":
			desc = clean(attrs["content"], maxDescriptionRunes)
		}
	}
	for _, tag := range linkRe.FindAllString(head, -1) {
		attrs := parseAttrs(tag)
		href := resolveHTTP(base, attrs["href"])
		if href == "" {
			continue
		}
		for _, rel := range strings.Fields(strings.ToLower(attrs["rel"])) {
			switch rel {
			case "icon":
				if icon == "" {
					icon = href
				}
			case "apple-touch-icon":
				if fallbackIcon == "" {
					fallbackIcon = href
				}
			}
		}
	}

	return Metadata{
		Title:       firstNonEmpty(ogTitle, htmlTitle),
		Description: firstNonEmpty(ogDesc, desc),
		FaviconURL:  firstNonEmpty(icon, fallbackIcon, resolveHTTP(base, "/favicon.ico")),
	}
}

func parseAttrs(tag string) map[string]string {
	attrs := make(map[string]string)
	for _, m := range attrRe.FindAllStringSubmatch(tag, -1) {
		name := strings.ToLower(m[1])
		if _, seen := attrs[name]; !seen {
			attrs[name] = firstNonEmpty(m[2], m[3], m[4])
		}
	}
	return attrs
}

// clean unescapes entities, collapses whitespace and bounds the length in runes.
func clean(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(html.UnescapeString(s)), " ")
	if r := []rune(s); len(r) > maxRunes {
		return string(r[:maxRunes])
	}
	return s
}

// resolveHTTP resolves ref against base and returns it only if the result is http(s).
func resolveHTTP(base *url.URL, ref string) string {
	ref = strings.TrimSpace(ref)
	if base == nil || ref == "" {
		return ""
	}
	u, err := base.Parse(ref)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.String()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
