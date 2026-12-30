// Command genlocale writes the translation of the settings catalog into one
// language, from the language files of OpenTTD and of JGR's Patch Pack:
//
//	go run ./internal/openttd/settings/genlocale \
//	    -openttd <OpenTTD source tree> -jgrpp <JGRPP source tree> \
//	    -lang czech -code cs
//
// The settings tables of both projects (src/table/settings/*.ini) name the
// strings of every setting: its name (str), its help text (strhelp) and the
// first of the names of its values (strval). Those are looked up in
// src/lang/<lang>.txt, and for JGRPP in src/lang/extra/<lang>.txt too.
//
// What OpenTTD has no string for (the network settings, which its GUI does not
// list, and what the manager describes in its own words), or translates in a
// way that does not fit, comes from locales/<code>.manual.json, which wins over
// the language files. The result is locales/<code>.json, which the settings
// package embeds. Run it from the root of the repository, and again whenever a
// release is added to the catalog; -check fails if something has no translation.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"openttd-server-manager/internal/openttd/settings"
)

const (
	settingsDir  = "internal/openttd/settings"
	releasesFile = settingsDir + "/testdata/releases.tsv"
)

func main() {
	openttd := flag.String("openttd", "", "source tree of OpenTTD")
	jgrpp := flag.String("jgrpp", "", "source tree of JGR's Patch Pack")
	lang := flag.String("lang", "czech", "name of the language file, without .txt")
	code := flag.String("code", "cs", "code of the language, which names the output")
	check := flag.Bool("check", false, "fail if a text has no translation")
	report := flag.Bool("report", false, "print where every translation comes from")
	flag.Parse()
	if err := run(*openttd, *jgrpp, *lang, *code, *check, *report); err != nil {
		fmt.Fprintln(os.Stderr, "genlocale:", err)
		os.Exit(1)
	}
}

func run(openttdDir, jgrppDir, lang, code string, check, report bool) error {
	if openttdDir == "" || jgrppDir == "" {
		return errors.New("-openttd and -jgrpp are required")
	}
	vanilla, err := loadSource(openttdDir, lang, false)
	if err != nil {
		return fmt.Errorf("OpenTTD: %w", err)
	}
	patched, err := loadSource(jgrppDir, lang, true)
	if err != nil {
		return fmt.Errorf("JGRPP: %w", err)
	}
	manual := settings.Locale{}
	manualFile := filepath.Join(settingsDir, "locales", code+".manual.json")
	if err := readJSON(manualFile, &manual); err != nil {
		return err
	}
	releases, err := readReleases()
	if err != nil {
		return err
	}

	out := settings.Locale{
		Categories: manual.Categories,
		Units:      manual.Units,
		Settings:   map[string]settings.LocaleSetting{},
		JGRPP:      map[string]settings.LocaleSetting{},
	}
	g := generator{report: report}
	// Newest first, so that a setting is described the way its newest release has it.
	for _, flavor := range []settings.Flavor{settings.FlavorVanilla, settings.FlavorJGRPP} {
		versions := slices.Clone(releases[flavor])
		slices.Reverse(versions)
		src := vanilla
		if flavor == settings.FlavorJGRPP {
			src = patched
		}
		for _, version := range versions {
			for _, def := range settings.CatalogFor(settings.BuildOf(version)) {
				// A setting both flavors have is translated from OpenTTD, and
				// JGRPP only adds what it has more of or says differently.
				into, base := out.Settings, settings.LocaleSetting{}
				if flavor == settings.FlavorJGRPP {
					if b, shared := out.Settings[def.ID]; shared {
						into, base = out.JGRPP, b
					}
				}
				tr := g.translate(def, src, pick(manual, flavor, def.ID), into[def.ID], base)
				if flavor == settings.FlavorJGRPP && len(base.Label) > 0 {
					tr = difference(tr, base)
					if tr.Label == "" && tr.Description == "" && len(tr.Options) == 0 {
						continue
					}
				}
				into[def.ID] = tr
			}
		}
	}

	g.checkRest(out, releases)
	sort.Strings(g.missing)
	for _, m := range g.missing {
		fmt.Fprintln(os.Stderr, "missing:", m)
	}
	if check && len(g.missing) > 0 {
		return fmt.Errorf("%d texts have no translation", len(g.missing))
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(settingsDir, "locales", code+".json"), append(data, '\n'), 0o644)
}

// pick returns what the manual file says about a setting of a flavor.
func pick(manual settings.Locale, flavor settings.Flavor, id string) settings.LocaleSetting {
	m := manual.Settings[id]
	if flavor != settings.FlavorJGRPP {
		return m
	}
	over, ok := manual.JGRPP[id]
	if !ok {
		return m
	}
	if over.Label != "" {
		m.Label = over.Label
	}
	if over.Description != "" {
		m.Description = over.Description
	}
	if len(over.Options) > 0 {
		merged := map[string]string{}
		for k, v := range m.Options {
			merged[k] = v
		}
		for k, v := range over.Options {
			merged[k] = v
		}
		m.Options = merged
	}
	return m
}

// difference returns what tr says that base does not.
func difference(tr, base settings.LocaleSetting) settings.LocaleSetting {
	var d settings.LocaleSetting
	if tr.Label != base.Label {
		d.Label = tr.Label
	}
	if tr.Description != base.Description {
		d.Description = tr.Description
	}
	for value, label := range tr.Options {
		if base.Options[value] != label {
			if d.Options == nil {
				d.Options = map[string]string{}
			}
			d.Options[value] = label
		}
	}
	return d
}

type generator struct {
	report  bool
	missing []string
}

func (g *generator) miss(format string, args ...any) {
	m := fmt.Sprintf(format, args...)
	if !slices.Contains(g.missing, m) {
		g.missing = append(g.missing, m)
	}
}

// translate returns the translation of def: what manual says, else what the
// language files of src say, on top of what an earlier (newer) release gave.
func (g *generator) translate(def settings.SettingDef, src *source, manual, have, base settings.LocaleSetting) settings.LocaleSetting {
	tr := have
	entry, known := src.table[def.ID]

	if tr.Label == "" {
		switch {
		case manual.Label != "":
			tr.Label = manual.Label
		case known && src.has(entry.str):
			tr.Label = label(src.local[entry.str])
			g.note(def.ID, "label", def.Label, src.english[entry.str], tr.Label)
		default:
			tr.Label = base.Label
		}
		if tr.Label == "" {
			g.miss("%s label (%q)", def.ID, def.Label)
		}
	}
	if tr.Description == "" {
		switch {
		case manual.Description != "":
			tr.Description = manual.Description
		case known && src.has(entry.strhelp):
			tr.Description = clean(src.local[entry.strhelp])
			g.note(def.ID, "description", def.Description, src.english[entry.strhelp], tr.Description)
		default:
			tr.Description = base.Description
		}
		if tr.Description == "" {
			g.miss("%s description (%q)", def.ID, def.Description)
		}
	}
	if strings.Contains(tr.Label+tr.Description, "{") {
		g.miss("%s has a control code left: %q / %q", def.ID, tr.Label, tr.Description)
	}

	for i, option := range def.Options {
		if _, done := tr.Options[option.Value]; done {
			continue
		}
		text := manual.Options[option.Value]
		if text == "" && isNumber(option.Label) {
			continue // A plain number reads the same in every language.
		}
		if text == "" && known {
			text = g.option(def, src, entry, i, option)
		}
		if text == "" {
			text = base.Options[option.Value]
		}
		if text == "" {
			g.miss("%s option %s (%q)", def.ID, option.Value, option.Label)
			continue
		}
		if tr.Options == nil {
			tr.Options = map[string]string{}
		}
		tr.Options[option.Value] = text
	}
	return tr
}

// option looks for the string of a value of an enum: the one that says the
// same in English among the strings around the setting's, else the one at the
// position of the value after strval.
func (g *generator) option(def settings.SettingDef, src *source, entry tableEntry, index int, option settings.EnumOption) string {
	want := normalize(option.Label)
	var candidates []string
	if at, ok := src.position[entry.strval]; ok {
		position := index
		if n, err := strconv.Atoi(option.Value); err == nil && entry.min != nil {
			position = n - *entry.min
		}
		if position >= 0 && at+position < len(src.order) {
			candidates = append(candidates, src.order[at+position])
		}
		for i := max(0, at-8); i < min(len(src.order), at+24); i++ {
			candidates = append(candidates, src.order[i])
		}
	}
	prefix := strings.TrimSuffix(entry.str, "_HELPTEXT")
	if prefix != "" && prefix != "STR_NULL" {
		for _, id := range src.all {
			if strings.HasPrefix(id, prefix+"_") {
				candidates = append(candidates, id)
			}
		}
	}
	for _, id := range candidates {
		if normalize(clean(src.english[id])) == want && src.has(id) {
			text := clean(src.local[id])
			g.note(def.ID, "option "+option.Value, option.Label, src.english[id], text)
			return text
		}
	}
	return ""
}

func (g *generator) note(id, what, ours, theirs, translation string) {
	if g.report {
		fmt.Fprintf(os.Stderr, "%s %s\n    manager: %s\n    openttd: %s\n    locale:  %s\n", id, what, ours, clean(theirs), translation)
	}
}

// checkRest reports the categories and units that have no translation.
func (g *generator) checkRest(out settings.Locale, releases map[settings.Flavor][]string) {
	for flavor := range releases {
		for _, c := range settings.CategoriesFor(settings.Newest(flavor)) {
			if t := out.Categories[c.ID]; t.Label == "" || t.Description == "" {
				g.miss("category %s (%q, %q)", c.ID, c.Label, c.Description)
			}
		}
		for _, version := range releases[flavor] {
			for _, def := range settings.CatalogFor(settings.BuildOf(version)) {
				if _, ok := out.Units[def.Unit]; def.Unit != "" && !ok {
					g.miss("unit %q", def.Unit)
				}
			}
		}
	}
}

// tableEntry is what a settings table says about a setting.
type tableEntry struct {
	str, strhelp, strval string
	min                  *int
}

// source is the settings tables and the language files of a project.
type source struct {
	table map[string]tableEntry
	// english and local hold the strings by ID.
	english, local map[string]string
	// order lists the IDs of the main English file, and position is its index.
	order    []string
	position map[string]int
	// all lists every ID, sorted.
	all []string
}

// has reports whether the language has a string of its own for id.
func (s *source) has(id string) bool {
	text, ok := s.local[id]
	return ok && id != "" && id != "STR_NULL" && strings.TrimSpace(text) != ""
}

func loadSource(dir, lang string, extra bool) (*source, error) {
	s := &source{table: map[string]tableEntry{}, english: map[string]string{}, local: map[string]string{}, position: map[string]int{}}
	tables, err := filepath.Glob(filepath.Join(dir, "src", "table", "settings", "*.ini"))
	if err != nil || len(tables) == 0 {
		return nil, fmt.Errorf("no settings tables in %s", dir)
	}
	for _, file := range tables {
		if err := s.readTable(file); err != nil {
			return nil, err
		}
	}
	read := func(into map[string]string, name string, ordered bool) error {
		return readLang(filepath.Join(dir, "src", "lang", name), func(id, text string) {
			if _, seen := into[id]; !seen && ordered {
				s.position[id] = len(s.order)
				s.order = append(s.order, id)
			}
			into[id] = text
		})
	}
	if err := read(s.english, "english.txt", true); err != nil {
		return nil, err
	}
	if err := read(s.local, lang+".txt", false); err != nil {
		return nil, err
	}
	if extra {
		// JGRPP keeps the translations of its own strings apart.
		if err := read(s.english, filepath.Join("extra", "english.txt"), false); err != nil {
			return nil, err
		}
		if err := read(s.local, filepath.Join("extra", lang+".txt"), false); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	for id := range s.english {
		s.all = append(s.all, id)
	}
	sort.Strings(s.all)
	return s, nil
}

// readTable reads the entries of a settings table: "[SDT_…]" sections of
// "key = value" lines.
func (s *source) readTable(file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	fields := map[string]string{}
	inEntry := false
	flush := func() {
		if !inEntry {
			return
		}
		id := strings.Trim(fields["name"], `"`)
		if id == "" {
			id = fields["var"]
		}
		if id != "" {
			e := tableEntry{str: fields["str"], strhelp: fields["strhelp"], strval: fields["strval"]}
			if n, err := strconv.Atoi(fields["min"]); err == nil {
				e.min = &n
			} else if _, given := fields["min"]; !given {
				zero := 0
				e.min = &zero
			}
			s.table[id] = e
		}
	}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "["):
			flush()
			inEntry = strings.HasPrefix(line, "[SDT")
			fields = map[string]string{}
		case inEntry && !strings.HasPrefix(line, ";"):
			if key, value, ok := strings.Cut(line, "="); ok {
				fields[strings.TrimSpace(key)] = strings.TrimSpace(value)
			}
		}
	}
	flush()
	return scanner.Err()
}

var langLine = regexp.MustCompile(`^(STR_[A-Z0-9_]+)\s*:(.*)$`)

// readLang reads the "STR_ID :text" lines of a language file. The forms of a
// string for a grammatical case ("STR_ID.gen") are left out.
func readLang(file string, add func(id, text string)) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	for scanner.Scan() {
		if m := langLine.FindStringSubmatch(scanner.Text()); m != nil {
			add(m[1], m[2])
		}
	}
	return scanner.Err()
}

var (
	colours   = regexp.MustCompile(`\{(?:BLACK|WHITE|RED|GOLD|LTBLUE|ORANGE|YELLOW|GREEN|SILVER|BLUE|GRAY|LTBROWN|DKGREEN|DKBLUE|PURPLE|CREAM|BROWN|PUSH_COLOUR|POP_COLOUR|TINY_FONT|BIG_FONT|NORMAL_FONT|G=\w+)\}`)
	valueTail = regexp.MustCompile(`\s*:\s*\{(?:STRING\d?|RAW_STRING|COMMA|NUM)\}\s*$`)
	spaces    = regexp.MustCompile(`[ \t]{2,}`)
	notWord   = regexp.MustCompile(`[^\p{L}\p{N}]+`)
)

// clean removes the control codes of an OpenTTD string that only matter to the
// game: colours, fonts and genders. Others are left, for the caller to notice.
func clean(text string) string {
	text = colours.ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, "{NBSP}", "\u00a0")
	text = strings.ReplaceAll(text, "{SPACE}", " ")
	text = strings.ReplaceAll(text, "{}", " ")
	text = strings.ReplaceAll(text, "{{}", "{")
	return strings.TrimSpace(spaces.ReplaceAllString(text, " "))
}

// label turns the name of a setting, "Maximum length of trains: {STRING}", into
// one that stands alone.
func label(text string) string {
	return clean(valueTail.ReplaceAllString(clean(text), ""))
}

func normalize(text string) string {
	return strings.ToLower(notWord.ReplaceAllString(text, ""))
}

func isNumber(text string) bool {
	return text != "" && strings.Trim(text, "0123456789,.× x") == ""
}

// readReleases returns the supported versions of every flavor, oldest first.
func readReleases() (map[settings.Flavor][]string, error) {
	data, err := os.ReadFile(releasesFile)
	if err != nil {
		return nil, fmt.Errorf("%w (run genlocale from the root of the repository)", err)
	}
	releases := map[settings.Flavor][]string{}
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) > 2 && fields[0] == "releases" {
			releases[settings.Flavor(fields[1])] = fields[2:]
		}
	}
	if len(releases) == 0 {
		return nil, fmt.Errorf("%s lists no releases", releasesFile)
	}
	return releases, nil
}

func readJSON(file string, into any) error {
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, into); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	return nil
}
