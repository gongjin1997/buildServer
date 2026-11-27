package offline

import (
	"strconv"
	"strings"
)

// ValidReleaseID reports whether id is a safe, valid release identifier.
func ValidReleaseID(id string) bool {
	return releaseID.MatchString(id)
}

type parsedVersion struct {
	core [3]int
	pre  []string
	ok   bool
}

func parseVersion(raw string) parsedVersion {
	s := strings.TrimSpace(raw)
	if len(s) > 1 && (s[0] == 'v' || s[0] == 'V') && s[1] >= '0' && s[1] <= '9' {
		s = s[1:]
	}
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	mainPart, prePart, hasPre := strings.Cut(s, "-")
	parts := strings.Split(mainPart, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return parsedVersion{}
	}
	var pv parsedVersion
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return parsedVersion{}
		}
		pv.core[i] = n
	}
	pv.ok = true
	if hasPre && prePart != "" {
		pv.pre = strings.FieldsFunc(prePart, func(r rune) bool { return r == '.' || r == '-' })
	}
	return pv
}

// CompareReleaseVersion compares two release identifiers using SemVer-aware ordering
// where stable releases sort higher than pre-releases of the same core version
// (e.g. 4.0.0-dev.1-20261124.5 < 4.0.0-rc.1 < 4.0.0).
// Returns -1 if a < b, 0 if a == b, and 1 if a > b.
func CompareReleaseVersion(a, b string) int {
	if a == b {
		return 0
	}
	pa, pb := parseVersion(a), parseVersion(b)
	if pa.ok && pb.ok {
		for i := 0; i < 3; i++ {
			if pa.core[i] != pb.core[i] {
				if pa.core[i] < pb.core[i] {
					return -1
				}
				return 1
			}
		}
		if len(pa.pre) == 0 && len(pb.pre) == 0 {
			return 0
		}
		if len(pa.pre) == 0 {
			return 1
		}
		if len(pb.pre) == 0 {
			return -1
		}
		for i := 0; i < len(pa.pre) && i < len(pb.pre); i++ {
			if c := compareIdentifier(pa.pre[i], pb.pre[i]); c != 0 {
				return c
			}
		}
		if len(pa.pre) != len(pb.pre) {
			if len(pa.pre) < len(pb.pre) {
				return -1
			}
			return 1
		}
		return 0
	}
	return compareNatural(a, b)
}

func compareIdentifier(a, b string) int {
	na, ea := strconv.ParseInt(a, 10, 64)
	nb, eb := strconv.ParseInt(b, 10, 64)
	if ea == nil && eb == nil {
		if na < nb {
			return -1
		}
		if na > nb {
			return 1
		}
		return 0
	}
	if ea == nil {
		return -1
	}
	if eb == nil {
		return 1
	}
	return strings.Compare(a, b)
}

func compareNatural(a, b string) int {
	pa := strings.FieldsFunc(a, func(r rune) bool { return r == '.' || r == '-' || r == '_' })
	pb := strings.FieldsFunc(b, func(r rune) bool { return r == '.' || r == '-' || r == '_' })
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if c := compareIdentifier(pa[i], pb[i]); c != 0 {
			return c
		}
	}
	if len(pa) < len(pb) {
		return -1
	}
	if len(pa) > len(pb) {
		return 1
	}
	return strings.Compare(a, b)
}
