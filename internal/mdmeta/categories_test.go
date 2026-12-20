package mdmeta_test

import (
	"strings"
	"testing"

	"github.com/darin/braindump/internal/mdmeta"
)

func TestNormalizeEventCategory(t *testing.T) {
	t.Parallel()

	if len(mdmeta.EventCategories) != 15 {
		t.Fatalf("expected 15 canonical categories, got %d", len(mdmeta.EventCategories))
	}
	for _, cat := range mdmeta.EventCategories {
		if got := mdmeta.NormalizeEventCategory(cat); got != cat {
			t.Fatalf("round-trip failed for %q: got %q", cat, got)
		}
		if got := mdmeta.NormalizeEventCategory("  " + strings.ToUpper(cat) + " "); got != cat {
			t.Fatalf("case-insensitive round-trip failed for %q: got %q", cat, got)
		}
	}
	if got := mdmeta.NormalizeEventCategory(""); got != mdmeta.DefaultEventCategory {
		t.Fatalf("expected default %q, got %q", mdmeta.DefaultEventCategory, got)
	}
	if got := mdmeta.NormalizeEventCategory("nonexistent-category"); got != mdmeta.DefaultEventCategory {
		t.Fatalf("expected unknown category to fall back to %q, got %q", mdmeta.DefaultEventCategory, got)
	}
}
