package updater

import (
	"fmt"
	"strconv"
	"strings"
)

// SemVer represents a parsed Semantic Version 2.0.0 value.
type SemVer struct {
	Major      uint64
	Minor      uint64
	Patch      uint64
	Prerelease string
	Build      string
}

// String returns the canonical "vMAJOR.MINOR.PATCH[-PRERELEASE]" string.
func (v SemVer) String() string {
	base := fmt.Sprintf("v%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.Prerelease != "" {
		return base + "-" + v.Prerelease
	}
	return base
}

// ParseSemVer strictly parses a semantic version with an optional leading "v".
func ParseSemVer(raw string) (SemVer, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return SemVer{}, ErrInvalidVersion
	}
	s = strings.TrimPrefix(s, "v")
	if s == "" {
		return SemVer{}, ErrInvalidVersion
	}

	var build string
	if plusIdx := strings.IndexByte(s, '+'); plusIdx >= 0 {
		build = s[plusIdx+1:]
		if build == "" || !isValidDotIdentifiers(build, false) {
			return SemVer{}, ErrInvalidVersion
		}
		s = s[:plusIdx]
	}

	var prerelease string
	if dashIdx := strings.IndexByte(s, '-'); dashIdx >= 0 {
		prerelease = s[dashIdx+1:]
		if prerelease == "" || !isValidDotIdentifiers(prerelease, true) {
			return SemVer{}, ErrInvalidVersion
		}
		s = s[:dashIdx]
	}

	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return SemVer{}, ErrInvalidVersion
	}

	major, err := parseStrictUint(parts[0])
	if err != nil {
		return SemVer{}, ErrInvalidVersion
	}
	minor, err := parseStrictUint(parts[1])
	if err != nil {
		return SemVer{}, ErrInvalidVersion
	}
	patch, err := parseStrictUint(parts[2])
	if err != nil {
		return SemVer{}, ErrInvalidVersion
	}

	return SemVer{
		Major:      major,
		Minor:      minor,
		Patch:      patch,
		Prerelease: prerelease,
		Build:      build,
	}, nil
}

// Compare compares v against other according to SemVer 2.0.0 precedence rules.
// Returns -1 if v < other, 0 if v == other, +1 if v > other.
func (v SemVer) Compare(other SemVer) int {
	if v.Major != other.Major {
		return cmpUint(v.Major, other.Major)
	}
	if v.Minor != other.Minor {
		return cmpUint(v.Minor, other.Minor)
	}
	if v.Patch != other.Patch {
		return cmpUint(v.Patch, other.Patch)
	}

	// Normal version has higher precedence than a prerelease version.
	if v.Prerelease == "" && other.Prerelease == "" {
		return 0
	}
	if v.Prerelease == "" {
		return 1
	}
	if other.Prerelease == "" {
		return -1
	}

	aSegs := strings.Split(v.Prerelease, ".")
	bSegs := strings.Split(other.Prerelease, ".")
	limit := len(aSegs)
	if len(bSegs) < limit {
		limit = len(bSegs)
	}
	for i := 0; i < limit; i++ {
		if aSegs[i] == bSegs[i] {
			continue
		}
		aNum, aIsNum := tryUint(aSegs[i])
		bNum, bIsNum := tryUint(bSegs[i])
		switch {
		case aIsNum && bIsNum:
			return cmpUint(aNum, bNum)
		case aIsNum && !bIsNum:
			// Numeric identifiers have lower precedence than non-numeric identifiers.
			return -1
		case !aIsNum && bIsNum:
			return 1
		default:
			if aSegs[i] < bSegs[i] {
				return -1
			}
			return 1
		}
	}
	return cmpUint(uint64(len(aSegs)), uint64(len(bSegs)))
}

// CompareSemVer parses and compares two semantic version strings.
func CompareSemVer(a, b string) (int, error) {
	va, err := ParseSemVer(a)
	if err != nil {
		return 0, err
	}
	vb, err := ParseSemVer(b)
	if err != nil {
		return 0, err
	}
	return va.Compare(vb), nil
}

func parseStrictUint(s string) (uint64, error) {
	if s == "" {
		return 0, ErrInvalidVersion
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, ErrInvalidVersion
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, ErrInvalidVersion
		}
	}
	return strconv.ParseUint(s, 10, 64)
}

func tryUint(s string) (uint64, bool) {
	u, err := parseStrictUint(s)
	return u, err == nil
}

func isValidDotIdentifiers(s string, rejectLeadingZeroNumeric bool) bool {
	segs := strings.Split(s, ".")
	for _, seg := range segs {
		if seg == "" {
			return false
		}
		allDigits := true
		for i := 0; i < len(seg); i++ {
			c := seg[i]
			isDigit := c >= '0' && c <= '9'
			isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
			if !isDigit && !isAlpha && c != '-' {
				return false
			}
			if !isDigit {
				allDigits = false
			}
		}
		if rejectLeadingZeroNumeric && allDigits && len(seg) > 1 && seg[0] == '0' {
			return false
		}
	}
	return true
}

func cmpUint(a, b uint64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
