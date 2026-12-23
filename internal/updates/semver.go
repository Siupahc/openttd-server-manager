package updates

import (
	"strings"

	"golang.org/x/mod/semver"
)

// CompareSemver compares two versions of the form [v]MAJOR.MINOR.PATCH with an
// optional -prerelease, following the precedence rules of Semantic Versioning.
// It returns -1 if current is older than latest, 0 if they are equal and 1 if
// current is newer.
//
// A version that cannot be parsed (such as "dev") is older than any valid one.
// Two unparseable versions are equal.
func CompareSemver(current, latest string) int {
	// semver.Compare orders invalid versions, "" included, as documented here.
	return semver.Compare(canonicalForm(current), canonicalForm(latest))
}

// isNewer reports whether latest is an update for current.
func isNewer(current, latest string) bool {
	return CompareSemver(current, latest) < 0
}

// canonicalForm returns s with the "v" prefix package semver expects, or "" if
// s is not a full version: semver also accepts the shorthands vMAJOR and
// vMAJOR.MINOR.
func canonicalForm(s string) string {
	v := "v" + strings.TrimPrefix(strings.TrimSpace(s), "v")
	if semver.Canonical(v)+semver.Build(v) != v {
		return ""
	}
	return v
}
