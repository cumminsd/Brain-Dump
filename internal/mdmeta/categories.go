package mdmeta

import "strings"

// DefaultEventCategory is the canonical fallback category ID for Events.
const DefaultEventCategory = "other"

// EventCategories lists all canonical Event category IDs.
var EventCategories = []string{
	"phone-call",
	"in-person-meeting",
	"online-meeting",
	"combined-meeting",
	"one-on-one",
	"workshop",
	"interview",
	"presentation",
	"incident",
	"research",
	"journal-entry",
	"idea",
	"personal",
	"doctor-medical",
	"other",
}

var eventCategorySet = func() map[string]struct{} {
	m := make(map[string]struct{}, len(EventCategories))
	for _, id := range EventCategories {
		m[id] = struct{}{}
	}
	return m
}()

// NormalizeEventCategory normalizes a raw event category string to a canonical
// category ID, falling back to DefaultEventCategory if empty or unknown.
func NormalizeEventCategory(raw string) string {
	cleaned := strings.ToLower(strings.TrimSpace(raw))
	if _, ok := eventCategorySet[cleaned]; ok {
		return cleaned
	}
	return DefaultEventCategory
}
