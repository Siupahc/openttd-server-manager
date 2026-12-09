package settings

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"

	"openttd-server-manager/internal/openttd/ini"
)

// Snapshot is the current value of every catalog setting of a server.
type Snapshot struct {
	Values     map[string]any  `json:"values"`     // non-sensitive typed values (bool, int, string)
	SecretsSet map[string]bool `json:"secretsSet"` // sensitive keys -> true if non-empty
}

// Change is one setting altered by ApplyPatch.
//
// For sensitive settings INIValue and RconCommand contain the password. Printing
// or logging a Change with fmt or slog redacts them; do not log the fields
// themselves.
type Change struct {
	Def         SettingDef
	INIValue    string // raw value written to the file
	RconCommand string // non-empty iff Def.ApplyMode == ApplyLive
	Cleared     bool   // true when a password was cleared to ""
}

const redacted = "[redacted]"

// String describes the change with passwords redacted.
func (c Change) String() string {
	value := c.INIValue
	if c.Def.Sensitive {
		value = redacted
		if c.Cleared {
			value = "(cleared)"
		}
	}
	return fmt.Sprintf("%s = %s (%s)", c.Def.ID, value, c.Def.ApplyMode)
}

// LogValue implements slog.LogValuer with passwords redacted.
func (c Change) LogValue() slog.Value {
	return slog.StringValue(c.String())
}

func fileOf(configs *ini.ServerConfigs, file ConfigFile) *ini.File {
	if configs == nil {
		return nil
	}
	switch file {
	case FileMain:
		return configs.Main
	case FilePrivate:
		return configs.Private
	case FileSecrets:
		return configs.Secrets
	}
	return nil
}

// stored returns the unquoted value of d in configs. A setting kept in several
// sections is read from the first that has it.
func stored(configs *ini.ServerConfigs, d SettingDef) (string, bool) {
	f := fileOf(configs, d.File)
	if f == nil {
		return "", false
	}
	for _, section := range d.sections() {
		if raw, ok := f.Get(section, d.Key); ok {
			return ini.Unquote(raw), true
		}
	}
	return "", false
}

// ReadSnapshot reads every FlavorVanilla catalog setting from configs.
func ReadSnapshot(configs *ini.ServerConfigs) Snapshot {
	return ReadSnapshotFor(FlavorVanilla, configs)
}

// ReadSnapshotFor reads every catalog setting of flavor from configs. Settings
// that are absent or cannot be parsed are reported with their default.
// Passwords are only reported as set or not. An unknown flavor has no settings.
func ReadSnapshotFor(flavor Flavor, configs *ini.ServerConfigs) Snapshot {
	snapshot := Snapshot{Values: map[string]any{}, SecretsSet: map[string]bool{}}
	defs, _ := catalogOf(flavor)
	for _, d := range defs {
		s, present := stored(configs, d)
		if d.Sensitive {
			snapshot.SecretsSet[d.ID] = s != ""
			continue
		}
		value := d.Default
		if present {
			if v, ok := parseStored(d, s); ok {
				value = v
			}
		}
		snapshot.Values[d.ID] = value
	}
	return snapshot
}

// differs reports whether writing the normalized value v would change the
// effective setting. A value that cannot be parsed always differs.
func differs(configs *ini.ServerConfigs, d SettingDef, v any) bool {
	s, present := stored(configs, d)
	if d.Sensitive {
		return s != v
	}
	if !present {
		return v != d.Default
	}
	current, ok := parseStored(d, s)
	return !ok || current != v
}

// iniValue formats the normalized value v as it is written to a file.
func iniValue(d SettingDef, v any) string {
	s := plain(v)
	switch {
	case d.Type == TypeString || d.Type == TypePassword:
		return ini.Quote(s)
	case d.Type == TypeEnum && s == "":
		// An empty value without quotes means "no value" to OpenTTD, which is
		// the default; an enum with an empty option wants it said explicitly.
		return `""`
	}
	return s
}

// ApplyPatch changes FlavorVanilla settings; see ApplyPatchFor.
func ApplyPatch(configs *ini.ServerConfigs, patch map[string]any) ([]Change, error) {
	return ApplyPatchFor(FlavorVanilla, configs, patch)
}

// ApplyPatchFor changes settings of flavor, given as setting ID to new value, in
// configs and returns the changes made, in catalog order. Values equal to the
// current ones are skipped.
//
// The whole patch is validated first: if anything is invalid, configs is not
// modified and the error, which matches ErrInvalidSetting, lists every problem
// without ever containing a password. Whole float64 values, as decoded from
// JSON, are accepted for integer settings.
//
// A setting that lives in several sections (see jgrppGameTime) is written to
// all of them.
//
// configs is only modified in memory.
func ApplyPatchFor(flavor Flavor, configs *ini.ServerConfigs, patch map[string]any) ([]Change, error) {
	if configs == nil || configs.Main == nil || configs.Private == nil || configs.Secrets == nil {
		return nil, errors.New("apply settings patch: incomplete set of configs")
	}
	defs, ok := catalogOf(flavor)
	if !ok {
		return nil, fmt.Errorf("%w: unknown flavor %q", ErrInvalidSetting, flavor)
	}

	var errs []error
	values := make(map[string]any, len(patch))
	for _, id := range slices.Sorted(maps.Keys(patch)) {
		d, ok := LookupFor(flavor, id)
		if !ok {
			errs = append(errs, fmt.Errorf("%q is not an editable setting", id))
			continue
		}
		v, err := normalize(d, patch[id])
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
			continue
		}
		values[id] = v
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSetting, errors.Join(errs...))
	}

	// Cross-setting rules enforced by OpenTTD.
	if err := validateCrossSettings(flavor, configs, values); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSetting, err)
	}

	var changes []Change
	for _, d := range defs {
		v, ok := values[d.ID]
		if !ok || !differs(configs, d, v) {
			continue
		}
		change := Change{Def: d.clone(), INIValue: iniValue(d, v), Cleared: d.Sensitive && v == ""}
		if d.ApplyMode == ApplyLive {
			change.RconCommand = consoleCommand(d, v)
		}
		changes = append(changes, change)
	}

	// The values were validated above, so Set cannot reject any of them.
	for _, c := range changes {
		for _, section := range c.Def.sections() {
			if err := fileOf(configs, c.Def.File).Set(section, c.Def.Key, c.INIValue); err != nil {
				return nil, fmt.Errorf("apply settings patch: %w", err)
			}
		}
	}
	return changes, nil
}

const (
	idTimekeepingUnits       = "economy.timekeeping_units"
	idMinutesPerCalendarYear = "economy.minutes_per_calendar_year"
	idMapX                   = "game_creation.map_x"
	idMapY                   = "game_creation.map_y"
	timekeepingWallclock     = "1"
	defaultMinutesPerYear    = 12

	// maxMapTilesBits is MAX_MAP_TILES_BITS of JGRPP: the width and height of a
	// map, given as their base 2 logarithms, may add up to this much (256M tiles).
	maxMapTilesBits = 28
)

// effectiveValue returns the patched value of id, or its current stored value
// (falling back to the catalog default).
func effectiveValue(flavor Flavor, configs *ini.ServerConfigs, patched map[string]any, id string) any {
	if v, ok := patched[id]; ok {
		return v
	}
	d, ok := LookupFor(flavor, id)
	if !ok {
		return nil
	}
	if s, present := stored(configs, d); present {
		if v, ok := parseStored(d, s); ok {
			return v
		}
	}
	return d.Default
}

// validateCrossSettings enforces dependencies between catalog settings that
// OpenTTD itself enforces in-game, or silently repairs by changing a value.
func validateCrossSettings(flavor Flavor, configs *ini.ServerConfigs, patched map[string]any) error {
	if mins, ok := patched[idMinutesPerCalendarYear]; ok {
		if n, _ := mins.(int); n != defaultMinutesPerYear {
			if tk := effectiveValue(flavor, configs, patched, idTimekeepingUnits); tk != timekeepingWallclock {
				return fmt.Errorf("%s: can only differ from %d when %s is Wallclock (%s)",
					idMinutesPerCalendarYear, defaultMinutesPerYear, idTimekeepingUnits, timekeepingWallclock)
			}
		}
	}

	// JGRPP shrinks the larger side of a map that has more than 2^28 tiles when it
	// generates it (FixConfigMapSize), which would not be what the user chose.
	if flavorOrVanilla(flavor) == FlavorJGRPP {
		_, hasX := patched[idMapX]
		_, hasY := patched[idMapY]
		if hasX || hasY {
			x, _ := strconv.Atoi(fmt.Sprint(effectiveValue(flavor, configs, patched, idMapX)))
			y, _ := strconv.Atoi(fmt.Sprint(effectiveValue(flavor, configs, patched, idMapY)))
			if x+y > maxMapTilesBits {
				return fmt.Errorf("%s + %s: the sizes of a map are given as powers of 2 that may add up to %d at most (256M tiles), got %d + %d",
					idMapX, idMapY, maxMapTilesBits, x, y)
			}
		}
	}
	return nil
}
