//go:build linux

package main

import "testing"

func TestParseCtrlTabDirection(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		keyval  uint32
		state   uint32
		wantDir int
		wantOK  bool
	}{
		{"Ctrl+Tab forward", gdkKeyTab, gdkControlMask, 1, true},
		{"Ctrl+Shift+Tab with Tab keyval", gdkKeyTab, gdkControlMask | gdkShiftMask, -1, true},
		{"Ctrl+Shift+Tab with ISO_Left_Tab keyval", gdkKeyISOLeftTab, gdkControlMask | gdkShiftMask, -1, true},
		{"Ctrl+ISO_Left_Tab without shift bit", gdkKeyISOLeftTab, gdkControlMask, -1, true},
		{"Plain Tab ignored", gdkKeyTab, 0, 0, false},
		{"Alt+Ctrl+Tab ignored", gdkKeyTab, gdkControlMask | gdkAltMask, 0, false},
		{"Super+Ctrl+Tab ignored", gdkKeyTab, gdkControlMask | gdkSuperMask, 0, false},
		{"Other key with Ctrl ignored", 'a', gdkControlMask, 0, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, ok := parseCtrlTabDirection(tc.keyval, tc.state)
			if ok != tc.wantOK || dir != tc.wantDir {
				t.Fatalf("parseCtrlTabDirection(0x%x, 0x%x) = (%d, %v), want (%d, %v)",
					tc.keyval, tc.state, dir, ok, tc.wantDir, tc.wantOK)
			}
		})
	}
}
