package versions

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Flavor is the OpenTTD distribution a version belongs to.
type Flavor string

const (
	// FlavorVanilla is the official OpenTTD, versions like "15.3".
	FlavorVanilla Flavor = "vanilla"
	// FlavorJGRPP is JGR's Patch Pack, versions like "jgrpp-0.74.0": the name
	// of its GitHub release tag, which also names its installation directory.
	FlavorJGRPP Flavor = "jgrpp"
)

const (
	// maxVersionLen is the longest accepted version string.
	maxVersionLen = 40
	// minVanilla is the oldest supported vanilla release: older ones lack
	// AdminJoinSecure, without which the manager cannot connect to them.
	minVanilla = "15.0-beta1"
	// minJGRPP is the oldest supported JGRPP release. 0.65.4 is
	// the first one with sha256 digests on its GitHub assets, a dedicated linux
	// build, AdminJoinSecure and ini_version 7.
	minJGRPP = jgrppPrefix + "0.65.4"

	jgrppPrefix = "jgrpp-"

	channelStable  = "stable"
	channelTesting = "testing"
)

// brokenReleases are recent enough, but nobody can play on them: the server kicks
// every player who founds a company. JGRPP 0.66.1 fixed it.
var brokenReleases = []string{"jgrpp-0.66-rc1", "jgrpp-0.66.0"}

var (
	versionPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)+(-[A-Za-z0-9.]+)?$`)
	jgrppPattern   = regexp.MustCompile(`^jgrpp-[0-9]+(\.[0-9]+)+(-[A-Za-z0-9.]+)?$`)
)

// FlavorOf returns the flavor of a version. Anything that is not a JGRPP
// version is vanilla, including the empty string. A leading "OpenTTD ", as
// printed by "openttd -h", is ignored.
func FlavorOf(version string) Flavor {
	v := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(version), "OpenTTD "))
	if strings.HasPrefix(v, jgrppPrefix) {
		return FlavorJGRPP
	}
	return FlavorVanilla
}

// StripFlavor removes the "jgrpp-" prefix of a JGRPP version, leaving the plain
// number that both flavors have in common.
func StripFlavor(version string) string {
	return strings.TrimPrefix(version, jgrppPrefix)
}

// ValidateVersion reports whether v is a well formed release version, such as
// "15.3", "16.0-RC2" or "jgrpp-0.74.0". A valid version is also safe to use as
// a single path element and URL segment. The error matches ErrInvalidVersion.
func ValidateVersion(v string) error {
	if len(v) > maxVersionLen || strings.Contains(v, "..") ||
		!(versionPattern.MatchString(v) || jgrppPattern.MatchString(v)) {
		return fmt.Errorf("%w: %q", ErrInvalidVersion, v)
	}
	return nil
}

// channelOf returns the release channel of a valid version. The flavor prefix
// is not a pre-release marker, so it is removed before looking for the dash.
func channelOf(v string) string {
	if strings.Contains(StripFlavor(v), "-") {
		return channelTesting
	}
	return channelStable
}

// CheckSupported reports whether a valid version can be managed: it is recent
// enough and not broken. The error matches ErrInvalidVersion.
func CheckSupported(v string) error {
	oldest := minVanilla
	if FlavorOf(v) == FlavorJGRPP {
		oldest = minJGRPP
	}
	if Compare(v, oldest) < 0 {
		return fmt.Errorf("%w: %s is too old, the manager needs %s or newer", ErrInvalidVersion, v, oldest)
	}
	if slices.Contains(brokenReleases, v) {
		return fmt.Errorf("%w: %s is not supported, its servers kick every player who founds a company", ErrInvalidVersion, v)
	}
	return nil
}

// ReleaseOf returns the release that a build with a valid version comes from.
// Pre-releases are releases of their own, while any other suffix marks a modified
// build ("16.0-m") or a package ("16.0-1") of the release before it.
func ReleaseOf(v string) string {
	release, suffix, _ := strings.Cut(StripFlavor(v), "-")
	if name, _ := splitSuffix(suffix); suffix == "" || suffixRank(name) > 0 {
		return v
	}
	if FlavorOf(v) == FlavorJGRPP {
		return jgrppPrefix + release
	}
	return release
}

// Compare orders two valid versions (see ValidateVersion), older first. A final
// release is newer than its release candidates, which are newer than its betas.
//
// Versions of different flavors have no natural order, as their numbers are
// unrelated. To keep sorting deterministic, every vanilla version is older than
// every JGRPP version.
func Compare(a, b string) int {
	aFlavor, bFlavor := FlavorOf(a), FlavorOf(b)
	if aFlavor != bFlavor {
		if aFlavor == FlavorVanilla {
			return -1
		}
		return 1
	}
	a, b = StripFlavor(a), StripFlavor(b)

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
