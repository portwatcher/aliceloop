package update

import (
	"strconv"
	"strings"
)

// semver is a semantic version: major.minor.patch and an optional
// pre-release ("0.2.0-rc.1"); build metadata ("+abc") is ignored.
type semver struct {
	core [3]int
	pre  []string
}

// parseVersion reads a version with or without a leading v.
func parseVersion(s string) (semver, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	s, _, _ = strings.Cut(s, "+")
	core, pre, hasPre := strings.Cut(s, "-")
	var v semver
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || (len(p) > 1 && p[0] == '0') {
			return v, false
		}
		v.core[i] = n
	}
	if hasPre {
		v.pre = strings.Split(pre, ".")
		for _, id := range v.pre {
			if id == "" {
				return v, false
			}
		}
	}
	return v, true
}

// compare orders a and b by semver precedence: -1, 0 or 1.
func (a semver) compare(b semver) int {
	for i := range a.core {
		if a.core[i] != b.core[i] {
			return sign(a.core[i] - b.core[i])
		}
	}
	// A pre-release ranks below its release.
	switch {
	case len(a.pre) == 0 && len(b.pre) == 0:
		return 0
	case len(a.pre) == 0:
		return 1
	case len(b.pre) == 0:
		return -1
	}
	for i := 0; i < len(a.pre) && i < len(b.pre); i++ {
		x, xerr := strconv.Atoi(a.pre[i])
		y, yerr := strconv.Atoi(b.pre[i])
		switch {
		case xerr == nil && yerr == nil:
			if x != y {
				return sign(x - y)
			}
		case xerr == nil:
			return -1 // numeric identifiers rank below alphanumeric ones
		case yerr == nil:
			return 1
		default:
			if c := strings.Compare(a.pre[i], b.pre[i]); c != 0 {
				return c
			}
		}
	}
	return sign(len(a.pre) - len(b.pre))
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}

// Newer reports whether latest is a later version than current; a version
// that does not parse is never newer, and anything is newer than a
// current version that does not parse.
func Newer(latest, current string) bool {
	l, ok := parseVersion(latest)
	if !ok {
		return false
	}
	c, ok := parseVersion(current)
	return !ok || l.compare(c) > 0
}

// Dev reports whether version marks a build the release workflow did not
// publish: one built from source (0.0.0-dev), by hand from the workflow
// (0.0.0-dev.<commit>), or with no version at all. A dev build checks for
// releases but never replaces itself with one.
func Dev(version string) bool {
	v, ok := parseVersion(version)
	return !ok || (len(v.pre) > 0 && strings.HasPrefix(v.pre[0], "dev"))
}

// prerelease reports whether version carries a pre-release.
func prerelease(version string) bool {
	v, ok := parseVersion(version)
	return ok && len(v.pre) > 0
}
