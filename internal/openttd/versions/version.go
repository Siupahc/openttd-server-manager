package versions

import (
	"cmp"
	"fmt"
	"regexp"
	"strings"
)

const (
	// maxVersionLen is the longest accepted version string.
	maxVersionLen = 32
	// minMajor is the oldest major release offered by the catalog: older ones
	// lack AdminJoinSecure and ini_version 7, which the manager relies on.
	minMajor = "14"

	channelStable  = "stable"
	channelTesting = "testing"
)

var versionPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)+(-[A-Za-z0-9.]+)?$`)

// ValidateVersion reports whether v is a well formed release version, such as
// "15.3" or "16.0-RC2". A valid version is also safe to use as a single path
// element and URL segment. The error matches ErrInvalidVersion.
func ValidateVersion(v string) error {
	if len(v) > maxVersionLen || strings.Contains(v, "..") || !versionPattern.MatchString(v) {
		return fmt.Errorf("%w: %q", ErrInvalidVersion, v)
	}
	return nil
}

// channelOf returns the release channel of a valid version.
func channelOf(v string) string {
	if strings.Contains(v, "-") {
		return channelTesting
	}
	return channelStable
}

// supportedRelease reports whether a valid version is recent enough to be
// managed.
func supportedRelease(v string) bool {
	major, _, _ := strings.Cut(v, ".")
	return compareDigits(major, minMajor) >= 0
}

// compareVersions orders two valid versions, older first. A final release is
// newer than its release candidates, which are newer than its betas.
func compareVersions(a, b string) int {
	aCore, aSuffix, aPre := strings.Cut(a, "-")
	bCore, bSuffix, bPre := strings.Cut(b, "-")

	aParts, bParts := strings.Split(aCore, "."), strings.Split(bCore, ".")
	for i := range max(len(aParts), len(bParts)) {
		var x, y string // a missing part counts as zero
		if i < len(aParts) {
			x = aParts[i]
		}
		if i < len(bParts) {
			y = bParts[i]
		}
		if c := compareDigits(x, y); c != 0 {
			return c
		}
	}
	switch {
	case aPre && !bPre:
		return -1
	case !aPre && bPre:
		return 1
	}
	return cmp.Or(compareSuffixes(aSuffix, bSuffix), strings.Compare(a, b))
}

// compareDigits compares two decimal numbers of any length.
func compareDigits(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
}

// compareSuffixes orders pre-release suffixes: alpha < beta < RC, then by the
// numbers that follow, so that RC10 is newer than RC2.
func compareSuffixes(a, b string) int {
	aName, aRest := splitSuffix(a)
	bName, bRest := splitSuffix(b)
	if c := cmp.Or(cmp.Compare(suffixRank(aName), suffixRank(bName)), strings.Compare(aName, bName)); c != 0 {
		return c
	}
	aParts, bParts := strings.Split(aRest, "."), strings.Split(bRest, ".")
	for i := range min(len(aParts), len(bParts)) {
		if c := compareDigits(aParts[i], bParts[i]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(aParts), len(bParts))
}

// splitSuffix separates the leading word of a suffix from what follows it.
func splitSuffix(s string) (name, rest string) {
	i := strings.IndexFunc(s, func(r rune) bool { return r == '.' || (r >= '0' && r <= '9') })
	if i < 0 {
		return strings.ToLower(s), ""
	}
	return strings.ToLower(s[:i]), strings.TrimPrefix(s[i:], ".")
}

func suffixRank(name string) int {
	switch name {
	case "alpha":
		return 1
	case "beta":
		return 2
	case "rc":
		return 3
	}
	return 0
}
