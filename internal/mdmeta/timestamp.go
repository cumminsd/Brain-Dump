package mdmeta

import (
	"fmt"
	"path"
	"strings"
	"time"
)

var (
	rfc3339Layouts = []string{
		time.RFC3339Nano,
		time.RFC3339,
	}
	naiveTimestampLayouts = []string{
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
	}
)

// ParseTimestamp parses a timestamp string using RFC3339 or naive ISO layouts in UTC.
func ParseTimestamp(s string) (time.Time, error) {
	return ParseTimestampInLocation(s, time.UTC)
}

// ParseTimestampInLocation parses a timestamp string using RFC3339/RFC3339Nano
// (preserving explicit offsets) or naive ISO layouts in the given location.
func ParseTimestampInLocation(s string, loc *time.Location) (time.Time, error) {
	trimmed := strings.TrimSpace(s)
	for _, layout := range rfc3339Layouts {
		if t, err := time.Parse(layout, trimmed); err == nil {
			return t, nil
		}
	}
	if loc == nil {
		loc = time.UTC
	}
	for _, layout := range naiveTimestampLayouts {
		if t, err := time.ParseInLocation(layout, trimmed, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid timestamp: %q", s)
}

// ParseEventStemTimestamp parses a leading YYYY-MM-DDTHH-mm-ss or YYYY-MM-DDTHH-mm
// timestamp from an Event filename stem in time.Local, returning the parsed time
// and the index where any optional suffix begins.
func ParseEventStemTimestamp(stem string) (parsed time.Time, suffixStart int, ok bool) {
	if len(stem) >= 19 {
		if t, err := time.ParseInLocation("2006-01-02T15-04-05", stem[:19], time.Local); err == nil {
			return t, 19, true
		}
	}
	if len(stem) >= 16 {
		if t, err := time.ParseInLocation("2006-01-02T15-04", stem[:16], time.Local); err == nil {
			return t, 16, true
		}
	}
	return time.Time{}, 0, false
}

// ParseEventTimestampFromPath extracts the filename stem from relPath and parses
// its leading event timestamp in time.Local.
func ParseEventTimestampFromPath(relPath string) (time.Time, bool) {
	base := path.Base(strings.ReplaceAll(relPath, "\\", "/"))
	stem := strings.TrimSuffix(base, path.Ext(base))
	parsed, _, ok := ParseEventStemTimestamp(stem)
	return parsed, ok
}

// ParseEventFilename validates canonical Event paths (events/YYYY-MM-DDTHH-mm-ss[-suffix].md)
// and derives the calendar date (YYYY-MM-DD) and RFC3339 timestamp.
func ParseEventFilename(relPath string) (dateISO string, occurredISO string, ok bool) {
	clean := path.Clean(strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/"))
	dir, base := path.Split(clean)
	if dir != "events/" || !strings.HasSuffix(strings.ToLower(base), ".md") {
		return "", "", false
	}
	stem := base[:len(base)-3]
	parsed, suffixStart, ok := ParseEventStemTimestamp(stem)
	if !ok {
		return "", "", false
	}
	if len(stem) > suffixStart {
		if stem[suffixStart] != '-' || len(stem) == suffixStart+1 {
			return "", "", false
		}
		for i := suffixStart + 1; i < len(stem); i++ {
			ch := stem[i]
			if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_') {
				return "", "", false
			}
		}
	}
	return parsed.Format("2006-01-02"), parsed.Format(time.RFC3339), true
}
