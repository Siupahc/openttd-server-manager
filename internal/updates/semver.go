package updates

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// semver is a parsed version. Build metadata is dropped: it has no precedence.
type semver struct {
	core       [3]uint64 // major, minor, patch
	prerelease []string  // dot-separated identifiers; empty for a stable version
}

// CompareSemver compares two versions of the form [v]MAJOR.MINOR.PATCH with an
// optional -prerelease, following the precedence rules of Semantic Versioning.
// It returns -1 if current is older than latest, 0 if they are equal and 1 if
// current is newer.
//
// A version that cannot be parsed (such as "dev") is older than any valid one.
// Two unparseable versions are equal.
func CompareSemver(current, latest string) int {
	a, aOK := parseSemver(current)
	b, bOK := parseSemver(latest)
	switch {
	case !aOK && !bOK:
		return 0
	case !aOK:
		return -1
	case !bOK:
		return 1
	}
	if n := slices.Compare(a.core[:], b.core[:]); n != 0 {
		return n
	}
	switch {
	case len(a.prerelease) == 0 && len(b.prerelease) == 0:
		return 0
	case len(a.prerelease) == 0:
		return 1
	case len(b.prerelease) == 0:
		return -1
	}
	return slices.CompareFunc(a.prerelease, b.prerelease, compareIdentifier)
}

// isNewer reports whether latest is an update for current.
func isNewer(current, latest string) bool {
	return CompareSemver(current, latest) < 0
}

// compareIdentifier orders two prerelease identifiers: numbers numerically and
// before words, words lexically.
func compareIdentifier(a, b string) int {
	aNum, bNum := isDigits(a), isDigits(b)
	switch {
	case aNum && bNum:
		a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
		return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
	case aNum:
		return -1
	case bNum:
		return 1
	}
	return strings.Compare(a, b)
}

func parseSemver(s string) (semver, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	s, build, hasBuild := strings.Cut(s, "+")
	if hasBuild && !validIdentifiers(build) {
		return semver{}, false
	}
	s, prerelease, hasPrerelease := strings.Cut(s, "-")

	var v semver
	parts := strings.Split(s, ".")
	if len(parts) != len(v.core) {
		return semver{}, false
	}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return semver{}, false
		}
		v.core[i] = n
	}
	if hasPrerelease {
		if !validIdentifiers(prerelease) {
			return semver{}, false
		}
		v.prerelease = strings.Split(prerelease, ".")
	}
	return v, true
}

// validIdentifiers reports whether s is a dot-separated list of non-empty
// identifiers made of ASCII letters, digits and hyphens.
func validIdentifiers(s string) bool {
	for id := range strings.SplitSeq(s, ".") {
		if id == "" || strings.ContainsFunc(id, func(r rune) bool {
			return !(r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
		}) {
			return false
		}
	}
	return true
}

func isDigits(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' })
}
