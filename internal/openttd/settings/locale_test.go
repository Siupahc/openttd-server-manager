package settings

import (
	"slices"
	"strings"
	"testing"
)

func TestLanguages(t *testing.T) {
	t.Parallel()
	if got := Languages(); !slices.Equal(got, []string{"en", "cs"}) {
		t.Errorf("Languages() = %v", got)
	}
	for language, want := range map[string]bool{"en": true, "cs": true, "": false, "de": false, "CS": false} {
		if got := ValidLanguage(language); got != want {
			t.Errorf("ValidLanguage(%q) = %v, want %v", language, got, want)
		}
	}
}

// TestEnglishIsLeftAlone covers English and the languages the catalogs do not
// exist in: both get the catalog as it is written.
func TestEnglishIsLeftAlone(t *testing.T) {
	t.Parallel()
	b := Newest(FlavorVanilla)
	defs, categories := CatalogFor(b), CategoriesFor(b)
	for _, language := range []string{"en", "", "de"} {
		got := LocalizeCatalog(defs, b.Flavor(), language)
		for i, d := range got {
			if d.Label != defs[i].Label || d.Description != defs[i].Description || d.UnitLabel != "" {
				t.Fatalf("language %q changed %s: %+v", language, d.ID, d)
			}
		}
		if !slices.Equal(LocalizeCategories(categories, language), categories) {
			t.Errorf("language %q changed the categories", language)
		}
	}
}

// TestLocalizeKeepsTheCatalog checks that only texts change, and that the
// catalog a translation is made from stays English.
func TestLocalizeKeepsTheCatalog(t *testing.T) {
	t.Parallel()
	b := Newest(FlavorJGRPP)
	defs := CatalogFor(b)
	before := make([]SettingDef, len(defs))
	for i, d := range defs {
		before[i] = d.clone()
	}
	got := LocalizeCatalog(defs, b.Flavor(), "cs")
	if len(got) != len(defs) {
		t.Fatalf("%d settings became %d", len(defs), len(got))
	}
	for i, d := range got {
		en := before[i]
		if defs[i].Label != en.Label || defs[i].Description != en.Description || defs[i].UnitLabel != "" {
			t.Fatalf("%s: the English catalog was modified", en.ID)
		}
		for j, option := range defs[i].Options {
			if option != en.Options[j] {
				t.Fatalf("%s: option %s of the English catalog was modified", en.ID, option.Value)
			}
		}
		if d.ID != en.ID || d.Unit != en.Unit || d.Type != en.Type || d.Category != en.Category ||
			d.ApplyMode != en.ApplyMode || len(d.Options) != len(en.Options) {
			t.Errorf("%s: more than its texts changed", en.ID)
		}
		for j, option := range d.Options {
			if option.Value != en.Options[j].Value {
				t.Errorf("%s: option %d has the value %q, want %q", en.ID, j, option.Value, en.Options[j].Value)
			}
		}
	}
}

// TestCzechIsComplete checks every setting of every supported release: its
// label, description and options have a Czech text, with none of the control
// codes of OpenTTD's language files left in. `go run ./internal/openttd/settings/genlocale`
// makes the file; see CLAUDE.md.
func TestCzechIsComplete(t *testing.T) {
	t.Parallel()
	locale := loadLocales()["cs"]
	clean := func(where, text string) {
		t.Helper()
		switch {
		case strings.TrimSpace(text) == "":
			t.Errorf("%s: no Czech text", where)
		case strings.ContainsAny(text, "{}"):
			t.Errorf("%s: a control code is left in %q", where, text)
		case text != strings.TrimSpace(text):
			t.Errorf("%s: %q has space around it", where, text)
		}
	}
	for _, version := range supportedReleases(t) {
		b := BuildOf(version)
		flavor := b.Flavor()
		for _, c := range CategoriesFor(b) {
			tr := locale.Categories[c.ID]
			clean(version+" category "+c.ID+" label", tr.Label)
			clean(version+" category "+c.ID+" description", tr.Description)
		}
		defs := CatalogFor(b)
		for i, d := range LocalizeCatalog(defs, flavor, "cs") {
			tr := locale.Settings[d.ID]
			if flavor == FlavorJGRPP {
				if extra := locale.JGRPP[d.ID]; extra.Label != "" {
					tr.Label = extra.Label
				}
				if extra := locale.JGRPP[d.ID]; extra.Description != "" {
					tr.Description = extra.Description
				}
			}
			where := version + " " + d.ID
			clean(where+" label", tr.Label)
			clean(where+" description", tr.Description)
			if d.Label != tr.Label || d.Description != tr.Description {
				t.Errorf("%s: LocalizeCatalog gave %q / %q, the locale has %q / %q", where, d.Label, d.Description, tr.Label, tr.Description)
			}
			for j, option := range d.Options {
				// Numbers and sizes are not in the locale: they read the same
				// in every language. A name such as "TerraGenesis" is, as itself.
				english := defs[i].Options[j].Label
				translated := locale.Settings[d.ID].Options[option.Value] != "" ||
					(flavor == FlavorJGRPP && locale.JGRPP[d.ID].Options[option.Value] != "")
				if !translated && !sameInEveryLanguage(english) {
					t.Errorf("%s: option %s (%q) has no Czech text", where, option.Value, english)
				}
				clean(where+" option "+option.Value, option.Label)
			}
			if d.Unit != "" && locale.Units[d.Unit] == "" {
				t.Errorf("%s: the unit %q has no Czech text", where, d.Unit)
			}
		}
	}
}

// sameInEveryLanguage reports whether an option label has no word to
// translate, such as "256" or "64x64".
func sameInEveryLanguage(label string) bool {
	return !strings.ContainsFunc(label, func(r rune) bool {
		return (r >= 'a' && r <= 'z' && r != 'x') || (r >= 'A' && r <= 'Z')
	})
}

func TestCzechUnits(t *testing.T) {
	t.Parallel()
	b := Newest(FlavorVanilla)
	for _, d := range LocalizeCatalog(CatalogFor(b), b.Flavor(), "cs") {
		switch d.Unit {
		case "":
			if d.UnitLabel != "" {
				t.Errorf("%s: a unit label %q without a unit", d.ID, d.UnitLabel)
			}
		case "tiles":
			if d.UnitLabel != "polí" {
				t.Errorf("%s: tiles are %q", d.ID, d.UnitLabel)
			}
		}
	}
}
