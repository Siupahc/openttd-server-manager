// Package settings describes the OpenTTD settings the manager lets users edit,
// applies typed changes to a server's configuration files and validates
// hand-edited raw configuration files.
//
// Which settings exist, and their limits, options, defaults and apply modes,
// depend on the release a server runs, which a Build names: one of vanilla
// OpenTTD (FlavorVanilla, 15.0-beta1 to 16.0) or of JGR's Patch Pack
// (FlavorJGRPP, 0.65.4 to 0.74.0), which has settings and limits of its own.
//
// Names, limits, defaults, value spellings and apply modes were measured on the
// binaries of all those releases. testdata/releases.tsv keeps the result, which
// the unit tests compare the catalogs with, and the integration tests repeat the
// measurements against real servers.
package settings

import "errors"

// Flavor is the variant of OpenTTD a server runs. The empty Flavor means
// FlavorVanilla.
type Flavor string

// The supported flavors.
const (
	// FlavorVanilla is the official OpenTTD.
	FlavorVanilla Flavor = "vanilla"
	// FlavorJGRPP is JGR's Patch Pack.
	FlavorJGRPP Flavor = "jgrpp"
)

// ConfigFile names one of the configuration files of a server.
type ConfigFile string

// The configuration files of a server.
const (
	FileMain    ConfigFile = "openttd.cfg"
	FilePrivate ConfigFile = "private.cfg"
	FileSecrets ConfigFile = "secrets.cfg"
)

// ValueType is the kind of value a setting takes.
type ValueType string

// Value types. Enum values and passwords are strings.
const (
	TypeBool     ValueType = "bool"
	TypeInt      ValueType = "int"
	TypeString   ValueType = "string"
	TypeEnum     ValueType = "enum"
	TypePassword ValueType = "password"
)

// ApplyMode says when a changed setting takes effect.
type ApplyMode string

const (
	// ApplyLive settings take effect immediately when sent to a running
	// dedicated server as the console command "setting <section.key> <value>".
	// Those that are part of the game state are also stored in its savegames,
	// and a loaded savegame brings its own value.
	ApplyLive ApplyMode = "live"
	// ApplyRestart settings are written to disk and need a server restart.
	ApplyRestart ApplyMode = "restart_required"
	// ApplyNewGame settings are written to disk and only affect newly generated
	// maps: a running or loaded game keeps the value it was created with.
	ApplyNewGame ApplyMode = "new_game_only"
)

// Category IDs, in display order. CategoryTime only exists for FlavorJGRPP.
const (
	CategoryNetwork      = "network"
	CategoryAutosave     = "autosave"
	CategoryWorld        = "world"
	CategoryTime         = "time"
	CategoryDifficulty   = "difficulty"
	CategoryEconomy      = "economy"
	CategoryVehicles     = "vehicles"
	CategoryConstruction = "construction"
	CategoryLinkgraph    = "linkgraph"
	CategoryPathfinding  = "pathfinding"
	CategoryScripts      = "scripts"
)

// CategoryInfo describes a group of settings.
type CategoryInfo struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

// EnumOption is one allowed value of an enum setting.
type EnumOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// SettingDef describes one editable setting.
type SettingDef struct {
	ID          string     `json:"id"` // "<section>.<key>"
	Section     string     `json:"section"`
	Key         string     `json:"key"`
	File        ConfigFile `json:"file"`
	Category    string     `json:"category"`
	Label       string     `json:"label"`
	Description string     `json:"description"`
	Type        ValueType  `json:"type"`
	ApplyMode   ApplyMode  `json:"applyMode"`
	Default     any        `json:"default"` // bool, int, or string ("" for passwords)
	Min         *int       `json:"min,omitempty"`
	Max         *int       `json:"max,omitempty"`
	// Step, if set, requires values to be a multiple of it.
	Step *int `json:"step,omitempty"`
	// AllowZero accepts 0 in addition to [Min, Max] when OpenTTD treats 0 as a
	// special value (such as "Auto" for construction.map_height_limit).
	AllowZero bool `json:"allowZero,omitempty"`
	// Unit names what the value counts, in English: clients compare it.
	Unit string `json:"unit,omitempty"`
	// UnitLabel is Unit in the language of a localized catalog, see
	// LocalizeCatalog. Empty in English.
	UnitLabel string       `json:"unitLabel,omitempty"`
	MaxBytes  int          `json:"maxBytes,omitempty"`
	Options   []EnumOption `json:"options,omitempty"`
	Sensitive bool         `json:"sensitive,omitempty"`
	// JGRPPOnly marks settings that no vanilla release has.
	JGRPPOnly bool `json:"jgrppOnly,omitempty"`

	// iniSections, if set, lists the sections of the file that hold the setting
	// on disk, instead of Section alone: all of them are written, and the first
	// that has the key is read. See jgrppTime.
	iniSections []string
	// literal marks an enum that is free text for OpenTTD, which never takes the
	// position of an option for its value.
	literal bool
}

var (
	// ErrInvalidSetting reports a setting, value or configuration file that
	// OpenTTD would reject or alter.
	ErrInvalidSetting = errors.New("invalid setting")
	// ErrForbiddenConfig reports a raw configuration edit that is not allowed
	// for security reasons: a protected file, a secret in a non-secret file or a
	// change to a setting owned by the manager.
	ErrForbiddenConfig = errors.New("forbidden config change")
)
