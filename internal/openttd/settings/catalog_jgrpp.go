package settings

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
)

// This file builds the catalog of JGR's Patch Pack 0.74.0 (FlavorJGRPP) from
// the vanilla one:
//
//   - 3 vanilla settings do not exist there or are ignored (jgrppRemoved),
//   - 33 vanilla settings have other limits, options, defaults or apply modes
//     (jgrppModified),
//   - 129 settings are new: 128 in the tables of JGRPP (catalog_jgrpp_*.go and
//     the lists below) plus misc.savegame_format.
//
// 209 + 129 = 338 settings. Everything was checked against the JGRPP 0.74.0
// sources (src/table/settings/*.ini and src/settings.cpp).

var categoriesJGRPP = jgrppCategories()

// jgrppCategories inserts CategoryTime right after CategoryWorld.
func jgrppCategories() []CategoryInfo {
	var out []CategoryInfo
	for _, c := range categories {
		out = append(out, c)
		if c.ID == CategoryWorld {
			out = append(out, CategoryInfo{CategoryTime, "Time & Clocks", "Day length, wallclock timekeeping and timetable clock settings."})
		}
	}
	return out
}

// catalogJGRPP lists every editable non-client JGRPP 0.74.0 setting in display
// order. It is never modified; see clone.
var catalogJGRPP = buildJGRPPCatalog()

// jgrppRemoved are the vanilla settings JGRPP does not have, or does not honour.
var jgrppRemoved = []string{
	// Replaced by difficulty.train_flip_reverse_allowed.
	"difficulty.line_reverse_mode",
	// town_noise_population has three thresholds in JGRPP.
	"economy.town_noise_population[3]",
	// MakeNewgameSettingsLive() forces it on for every new game and the GUI hides
	// it; construction.map_edge_mode and construction.flood_from_edges replace it.
	"construction.freeform_edges",
}

func toLive(d SettingDef) SettingDef {
	d.ApplyMode = ApplyLive
	return d
}

func maxOf(hi int) func(SettingDef) SettingDef {
	return func(d SettingDef) SettingDef {
		d.Max = &hi
		return d
	}
}

func inCategory(category string) func(SettingDef) SettingDef {
	return func(d SettingDef) SettingDef {
		d.Category = category
		return d
	}
}

// compose applies the modifiers in order.
func compose(mods ...func(SettingDef) SettingDef) func(SettingDef) SettingDef {
	return func(d SettingDef) SettingDef {
		for _, m := range mods {
			d = m(d)
		}
		return d
	}
}

// withRange gives d the limits lo and hi.
func withRange(lo, hi int) func(SettingDef) SettingDef {
	return func(d SettingDef) SettingDef {
		d.Min, d.Max = &lo, &hi
		return d
	}
}

// withEnum gives an enum setting other options and default.
func withEnum(def string, opts []EnumOption) func(SettingDef) SettingDef {
	return func(d SettingDef) SettingDef {
		d.Options, d.Default = opts, def
		return d
	}
}

func describe(label, description string) func(SettingDef) SettingDef {
	return func(d SettingDef) SettingDef {
		if label != "" {
			d.Label = label
		}
		if description != "" {
			d.Description = description
		}
		return d
	}
}

// jgrppModified lists the changes JGRPP made to vanilla settings, by ID.
var jgrppModified = map[string]func(SettingDef) SettingDef{
	// Updating the timer takes effect immediately (AutosaveModeChanged).
	"gui.autosave_interval": toLive,

	// Maps may be up to 2^20 tiles per side as long as map_x + map_y <= 28; see
	// validateCrossSettings.
	"game_creation.map_x": compose(withEnum("8", mapSizesJGRPP()), describe("",
		"Width of new maps in tiles, up to 1,048,576. Width and height together may not exceed 268,435,456 tiles (2^28).")),
	"game_creation.map_y": compose(withEnum("8", mapSizesJGRPP()), describe("",
		"Height of new maps in tiles, up to 1,048,576. Width and height together may not exceed 268,435,456 tiles (2^28).")),
	"game_creation.amount_of_rivers": withEnum("2",
		numbered("None", "Few", "Medium", "Many", "Very many", "Extremely many")),
	// It only matters for map generation, although the console accepts it any time.
	"game_creation.tree_placer": withEnum("3",
		numbered("None", "Original", "Improved", "Perfect")),

	// Values are not contiguous: 64 is between None (0) and Reduced (1).
	"difficulty.vehicle_breakdowns": withEnum("1",
		options("0", "None", "64", "Very reduced", "1", "Reduced", "2", "Normal")),
	// Negative values are slower than None.
	"economy.town_growth_rate": withEnum("2",
		options("-2", "Extremely slow", "-1", "Very slow", "0", "None", "1", "Slow", "2", "Normal", "3", "Fast", "4", "Very fast")),
	"linkgraph.distribution_pax":      withAsymmetricModes,
	"linkgraph.distribution_mail":     withAsymmetricModes,
	"linkgraph.distribution_armoured": withAsymmetricModes,
	"linkgraph.distribution_default":  withAsymmetricModes,

	// Time, which can be changed during the game in JGRPP. The console accepts 1 to
	// 10080 minutes, but ChangeMinutesPerYear() turns 1 into 12 and 2 to 11 into
	// 0, which is why those values are not offered.
	"economy.timekeeping_units": compose(toLive, inCategory(CategoryTime)),
	"economy.minutes_per_calendar_year": compose(toLive, inCategory(CategoryTime), withRange(12, 10080), func(d SettingDef) SettingDef {
		d.AllowZero = true
		d.Description = "Real-time length of a calendar year in wallclock timekeeping; 0 freezes the calendar. Values from 1 to 11 are not accepted because OpenTTD would change them. Calendar timekeeping always uses 12."
		return d
	}),

	"economy.town_cargo_scale":     compose(toLive, withRange(1, 5000)),
	"economy.industry_cargo_scale": compose(toLive, withRange(5, 3000)),

	"vehicle.max_trains":   maxOf(10000),
	"vehicle.max_roadveh":  maxOf(10000),
	"vehicle.max_aircraft": maxOf(10000),
	"vehicle.max_ships":    maxOf(10000),

	// Settings that were fixed for a game in vanilla and can change at any time.
	"economy.inflation":                     toLive,
	"economy.allow_town_roads":              toLive,
	"economy.allow_town_level_crossings":    toLive,
	"vehicle.freight_trains":                toLive,
	"vehicle.never_expire_vehicles":         toLive,
	"vehicle.wagon_speed_limits":            toLive,
	"station.never_expire_airports":         toLive,
	"construction.max_bridge_length":        toLive,
	"construction.max_bridge_height":        toLive,
	"construction.max_tunnel_length":        toLive,
	"construction.command_pause_level":      toLive,
	"construction.train_signal_side":        toLive,
	"script.script_max_opcode_till_suspend": toLive,
	"script.script_max_memory_megabytes":    toLive,
}

// withAsymmetricModes adds JGRPP's two other kinds of asymmetric distribution to
// the modes of a cargo class: equal distribution and nearest first.
func withAsymmetricModes(d SettingDef) SettingDef {
	d.Options = append(slices.Clone(d.Options),
		EnumOption{Value: "20", Label: "Asymmetric (equal distribution)"},
		EnumOption{Value: "21", Label: "Asymmetric (nearest)"})
	return d
}

// mapSizesJGRPP are the map dimensions JGRPP allows, stored as their base 2
// logarithm.
func mapSizesJGRPP() []EnumOption {
	var opts []EnumOption
	for bits := 6; bits <= 20; bits++ {
		opts = append(opts, EnumOption{Value: strconv.Itoa(bits), Label: thousands(1 << bits)})
	}
	return opts
}

// thousands formats n with a comma between groups of three digits.
func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// buildJGRPPCatalog derives the JGRPP catalog from the vanilla one, and orders it
// by category (see categoriesJGRPP), keeping the vanilla order inside a category
// and putting the new settings after the vanilla ones.
func buildJGRPPCatalog() []SettingDef {
	for id := range jgrppModified {
		if !slices.ContainsFunc(catalog, func(d SettingDef) bool { return d.ID == id }) {
			panic(fmt.Sprintf("settings: JGRPP modifies %s, which is not a vanilla setting", id))
		}
	}
	for _, id := range jgrppRemoved {
		if !slices.ContainsFunc(catalog, func(d SettingDef) bool { return d.ID == id }) {
			panic(fmt.Sprintf("settings: JGRPP removes %s, which is not a vanilla setting", id))
		}
	}

	var defs []SettingDef
	for _, d := range catalog {
		if slices.Contains(jgrppRemoved, d.ID) {
			continue
		}
		d = d.clone()
		if modify, ok := jgrppModified[d.ID]; ok {
			d = modify(d)
		}
		defs = append(defs, d)
	}
	defs = slices.Concat(defs,
		jgrppEconomy,
		jgrppVehicles,
		jgrppDifficulty,
		jgrppWorld,
		jgrppConstruction,
		jgrppStation,
		jgrppTime,
		jgrppAutosave,
		jgrppNetwork,
		jgrppPathfinding,
		jgrppLinkgraph,
	)

	order := make(map[string]int, len(categoriesJGRPP))
	for i, c := range categoriesJGRPP {
		order[c.ID] = i
	}
	for _, d := range defs {
		if _, ok := order[d.Category]; !ok {
			panic(fmt.Sprintf("settings: %s is in the unknown JGRPP category %q", d.ID, d.Category))
		}
	}
	slices.SortStableFunc(defs, func(a, b SettingDef) int {
		return cmp.Compare(order[a.Category], order[b.Category])
	})
	return defs
}

// jgrppAll marks all settings as added by JGRPP.
func jgrppAll(defs ...SettingDef) []SettingDef {
	for i := range defs {
		defs[i].JGRPPOnly = true
	}
	return defs
}

// jgrppTime holds the time settings of JGRPP. The three game_time settings are
// kept twice in openttd.cfg: [game_time] is part of the game and is saved with
// it, but a new game takes its values from [gui], the client's own copy of the
// same settings (MakeNewgameSettingsLive() in src/openttd.cpp copies
// _settings_client.gui over _settings_game.game_time). A dedicated server
// therefore only honours the values written to [gui], and a running one needs
// the console command for [game_time]. Both copies have the same names, types,
// defaults and limits, and both are written. The ID is the one the console takes.
var jgrppTime = jgrppAll(
	integer(CategoryTime, "economy.day_length_factor", ApplyLive, 1, 1, 125,
		"Economy speed reduction factor", "Stretches every economic period (town and industry cargo production, town growth, tree growth, maintenance, station ratings) by this factor and slows what depends on them. In calendar timekeeping it also stretches days, months and years, so vehicle introductions and seasons slow down too."),
	boolean(CategoryTime, "game_time.time_in_minutes", ApplyLive, false,
		"Timetable times in minutes", "Show timetable times as hours and minutes instead of days (or seconds with wallclock timekeeping).").inSections("gui", "game_time"),
	integer(CategoryTime, "game_time.ticks_per_minute", ApplyLive, 74, 1, 8192,
		"Ticks per timetable minute", "Number of game ticks that make one minute of timetable time.").unit("ticks").inSections("gui", "game_time"),
	integer(CategoryTime, "game_time.clock_offset", ApplyLive, 0, 0, 1439,
		"Timetable clock offset", "Minutes the clock used for timetables is shifted by.").unit("minutes").inSections("gui", "game_time"),
)

var jgrppAutosave = jgrppAll(
	boolean(CategoryAutosave, "gui.autosave_realtime", ApplyLive, true,
		"Autosave in real time", "Measure the autosave interval in elapsed real time; while the game is paused, autosaving waits for the next change. When disabled, the interval counts game time."),
	integer(CategoryAutosave, "gui.max_num_lt_autosaves", ApplyLive, 8, 0, 255,
		"Long-term autosave slots", "Number of long-term autosave files (ltautosave) kept before the oldest is overwritten. They are made together with the regular ones, which need at least one slot."),
	// misc.savegame_format belongs to the [misc] table, which the console command
	// "setting" does not search (only the generic, private and secrets tables), so
	// it can only be set in openttd.cfg. OpenTTD reads the value as text and also
	// accepts a compression level ("zlib:6"); a value with a level is shown as the
	// default here and replaced when this setting is changed.
	choice(CategoryAutosave, "misc.savegame_format", ApplyRestart, "",
		options("", "Automatic (best available)", "zstd", "Zstandard (fast, for multiplayer)", "lzma", "LZMA (smallest files, slow)",
			"zlib", "Zlib (balanced)", "lzo", "LZO (very fast, larger files)", "none", "None (uncompressed)"),
		"Savegame compression", "How savegames written by the server are compressed. Automatic picks the best format the server supports. Applied when the server starts.").literalValues(),
)

var jgrppNetwork = jgrppAll(
	password(CategoryNetwork, "network.settings_password",
		"Settings password", "Password that lets a connected client change game settings, like the remote console does for commands. Empty denies it to everyone."),
	integer(CategoryNetwork, "network.autoclean_unprotected", ApplyLive, 12, 0, 240,
		"Remove unprotected companies after", "Months without players before a company without a password is removed, if abandoned companies are removed. 0 disables this limit.").unit("months"),
	integer(CategoryNetwork, "network.max_auth_failures", ApplyLive, 10, 0, 255,
		"Max failed logins", "Wrong passwords a client may send (server, remote console or settings password) before it is kicked. 0 never kicks.").unit("attempts"),
)

var jgrppPathfinding = jgrppAll(
	boolean(CategoryPathfinding, "pf.back_of_one_way_pbs_waiting_point", ApplyLive, true,
		"Path up to the back of one-way path signals", "Let the train pathfinder route up to the back of a one-way path signal."),
	choice(CategoryPathfinding, "pf.reroute_rv_on_layout_change", ApplyLive, "1",
		numbered("No", "Road removal only", "Yes"),
		"Re-route road vehicles on road changes", "Re-route all road vehicles when the road layout changes, which keeps them in step with it but costs performance. With Yes, town growth can trigger re-routing and slow large maps down."),
)

var jgrppLinkgraph = jgrppAll(
	integer(CategoryLinkgraph, "linkgraph.aircraft_link_scale", ApplyLive, 100, 100, 1000,
		"Aircraft route distance scale", "Makes paths that use aircraft look longer than they are, so direct air routes are not overloaded. 100 leaves distances unchanged.").unit("%"),
)
