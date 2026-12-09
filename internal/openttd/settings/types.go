// Package settings describes the OpenTTD settings the manager lets users edit,
// applies typed changes to a server's configuration files and validates
// hand-edited raw configuration files.
//
// Two flavors of OpenTTD are described: FlavorVanilla (OpenTTD 15.3, the
// default) and FlavorJGRPP (JGR's Patch Pack 0.74.0, a superset with its own
// settings and limits). The functions without a "For" suffix work on
// FlavorVanilla.
//
// Names, limits, defaults, value spellings and apply modes were checked against
// the OpenTTD 15.3 binary and sources, and the JGRPP 0.74.0 sources; the
// integration tests of this package repeat those checks against a real server.
package settings

import "errors"

// Flavor is the OpenTTD build a server runs, which decides the settings that
// exist and their limits. The empty Flavor means FlavorVanilla.
type Flavor string

// The supported flavors.
const (
	// FlavorVanilla is OpenTTD 15.3.
	FlavorVanilla Flavor = "vanilla"
	// FlavorJGRPP is JGR's Patch Pack 0.74.0.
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
	AllowZero bool         `json:"allowZero,omitempty"`
	Unit      string       `json:"unit,omitempty"`
	MaxBytes  int          `json:"maxBytes,omitempty"`
	Options   []EnumOption `json:"options,omitempty"`
	Sensitive bool         `json:"sensitive,omitempty"`
	// JGRPPOnly marks settings that only exist in FlavorJGRPP.
	JGRPPOnly bool `json:"jgrppOnly,omitempty"`

	// iniSections, if set, lists the sections of the file that hold the setting
	// on disk, instead of Section alone: all of them are written, and the first
	// that has the key is read. See jgrppGameTime.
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
