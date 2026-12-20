package settings

import (
	"slices"

	"openttd-server-manager/internal/openttd/versions"
)

// Build names the OpenTTD release whose settings are described: a flavor and
// one of its versions. The zero Build is the newest vanilla release.
type Build struct {
	flavor Flavor
	// version is a valid version of flavor, or empty for the newest release the
	// catalog knows.
	version string
}

// BuildOf returns the build of a version such as "16.0" or "jgrpp-0.74.0", whose
// name tells the flavor. A version that does not name a release, such as the
// empty string or a nightly build, gets the newest catalog of its flavor, and so
// does one that is newer than the catalog. A modified build or a package ("16.0-m",
// "16.0-1") is taken for the release it comes from.
func BuildOf(version string) Build {
	b := Build{flavor: FlavorVanilla}
	if versions.FlavorOf(version) == versions.FlavorJGRPP {
		b.flavor = FlavorJGRPP
	}
	if versions.ValidateVersion(version) == nil {
		b.version = versions.ReleaseOf(version)
	}
	return b
}

// Newest returns the newest release of flavor the catalog knows.
func Newest(flavor Flavor) Build {
	return Build{flavor: flavor}
}

// Flavor returns the flavor of b.
func (b Build) Flavor() Flavor {
	if b.flavor == "" {
		return FlavorVanilla
	}
	return b.flavor
}

// Version returns the release b names, or "" if it is the newest one.
func (b Build) Version() string { return b.version }

// before reports whether b is older than version.
func (b Build) before(version string) bool {
	return b.version != "" && versions.Compare(b.version, version) < 0
}

// history tells how a setting differed in the releases before the newest one,
// which the lists of settings describe.
type history struct {
	// since is the first release with the setting; empty if all supported ones
	// have it.
	since string
	// until is the first release without the setting; empty if it still exists.
	until string
	// earlier lists former attributes, newest first. Each entry applies to all
	// releases before its version, on top of the ones listed before it.
	earlier []former
}

// former is what differed in the releases before a version.
type former struct {
	before string
	change func(SettingDef) SettingDef
}

// at returns d the way b has it, and whether b has it at all.
func (h history) at(b Build, d SettingDef) (SettingDef, bool) {
	if h.since != "" && b.before(h.since) || h.until != "" && !b.before(h.until) {
		return SettingDef{}, false
	}
	for _, f := range h.earlier {
		if b.before(f.before) {
			d = f.change(d)
		}
	}
	return d, true
}

// catalog returns the settings of b in display order, which are not to be
// modified (see clone), and whether its flavor exists.
func (b Build) catalog() ([]SettingDef, bool) {
	var all []SettingDef
	var histories map[string]history
	switch b.Flavor() {
	case FlavorVanilla:
		all, histories = catalog, vanillaHistory
	case FlavorJGRPP:
		all, histories = catalogJGRPP, jgrppHistory
	default:
		return nil, false
	}
	defs := make([]SettingDef, 0, len(all))
	for _, d := range all {
		if d, ok := histories[d.ID].at(b, d); ok {
			defs = append(defs, d)
		}
	}
	return defs, true
}

// find returns the setting of defs with the given "<section>.<key>" ID.
func find(defs []SettingDef, id string) (SettingDef, bool) {
	i := slices.IndexFunc(defs, func(d SettingDef) bool { return d.ID == id })
	if i < 0 {
		return SettingDef{}, false
	}
	return defs[i], true
}

// CategoriesFor returns the setting categories of a build in display order, or
// nil for an unknown flavor.
func CategoriesFor(b Build) []CategoryInfo {
	switch b.Flavor() {
	case FlavorVanilla:
		return slices.Clone(categories)
	case FlavorJGRPP:
		return slices.Clone(categoriesJGRPP)
	}
	return nil
}

// CatalogFor returns every editable setting of a build in display order, or nil
// for an unknown flavor. The result is a copy.
func CatalogFor(b Build) []SettingDef {
	defs, _ := b.catalog()
	for i, d := range defs {
		defs[i] = d.clone()
	}
	return defs
}

// LookupFor returns the setting of a build with the given "<section>.<key>" ID.
func LookupFor(b Build, id string) (SettingDef, bool) {
	defs, _ := b.catalog()
	d, ok := find(defs, id)
	return d.clone(), ok
}
