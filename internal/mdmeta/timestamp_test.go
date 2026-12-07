package mdmeta

import (
	"testing"
	"time"
)

func TestParseTimestamp(t *testing.T) {
	cases := []struct {
		in      string
		wantErr bool
		wantYr  int
	}{
		{"2026-12-05T14:30:00Z", false, 2026},
		{"2026-12-05T14:30:00.123456Z", false, 2026},
		{"2026-12-05T14:30:00-07:00", false, 2026},
		{"2026-12-05T14:30:00", false, 2026},
		{"2026-12-05 14:30:00", false, 2026},
		{"2026-12-05 14:30", false, 2026},
		{"not-a-date", true, 0},
	}

	for _, tc := range cases {
		got, err := ParseTimestamp(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParseTimestamp(%q) expected error, got %v", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseTimestamp(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got.Year() != tc.wantYr {
			t.Errorf("ParseTimestamp(%q) year = %d, want %d", tc.in, got.Year(), tc.wantYr)
		}
	}
}

func TestParseTimestampInLocation(t *testing.T) {
	loc := time.FixedZone("MST", -7*3600)

	// Naive timestamp uses supplied location
	got, err := ParseTimestampInLocation("2026-12-05T14:30:00", loc)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, off := got.Zone(); off != -7*3600 {
		t.Errorf("expected MST offset -25200, got %d", off)
	}

	// RFC3339 preserves explicit zone
	gotUTC, err := ParseTimestampInLocation("2026-12-05T14:30:00Z", loc)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, off := gotUTC.Zone(); off != 0 {
		t.Errorf("expected UTC offset 0, got %d", off)
	}
}

func TestParseEventTimestampFromPath(t *testing.T) {
	ts, ok := ParseEventTimestampFromPath("events/2026-12-05T09-15-30.md")
	if !ok {
		t.Fatalf("expected ok=true")
	}
	if ts.Year() != 2026 || ts.Month() != 12 || ts.Day() != 5 || ts.Hour() != 9 || ts.Minute() != 15 || ts.Second() != 30 {
		t.Errorf("unexpected time: %v", ts)
	}

	tsShort, ok := ParseEventTimestampFromPath(`events\2026-12-05T09-15.md`)
	if !ok || tsShort.Hour() != 9 || tsShort.Minute() != 15 {
		t.Errorf("unexpected short time: %v, ok=%v", tsShort, ok)
	}

	if _, ok := ParseEventTimestampFromPath("notes/not-an-event.md"); ok {
		t.Errorf("expected ok=false for non-timestamp path")
	}
}

func TestParseEventFilename(t *testing.T) {
	cases := []struct {
		path     string
		wantOK   bool
		wantDate string
	}{
		{"events/2026-12-05T09-15-30.md", true, "2026-12-05"},
		{"events/2026-12-05T09-15-30-standup_1.md", true, "2026-12-05"},
		{"events/2026-12-05T09-15.md", true, "2026-12-05"},
		{"events\\2026-12-05T09-15-30.MD", true, "2026-12-05"},
		{"notes/2026-12-05T09-15-30.md", false, ""},
		{"events/sub/2026-12-05T09-15-30.md", false, ""},
		{"events/2026-12-05T09-15-30-.md", false, ""},
		{"events/2026-12-05T09-15-30_bad.md", false, ""},
		{"events/2026-12-05T09-15-30-bad!char.md", false, ""},
		{"events/2026-12-05T09-15-30.txt", false, ""},
	}

	for _, tc := range cases {
		dateISO, occurredISO, ok := ParseEventFilename(tc.path)
		if ok != tc.wantOK {
			t.Errorf("ParseEventFilename(%q) ok = %v, want %v", tc.path, ok, tc.wantOK)
			continue
		}
		if ok {
			if dateISO != tc.wantDate {
				t.Errorf("ParseEventFilename(%q) dateISO = %q, want %q", tc.path, dateISO, tc.wantDate)
			}
			if _, err := time.Parse(time.RFC3339, occurredISO); err != nil {
				t.Errorf("ParseEventFilename(%q) invalid RFC3339 %q: %v", tc.path, occurredISO, err)
			}
		}
	}
}
