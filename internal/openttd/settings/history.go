package settings

// This file tells the supported releases apart. The lists of settings
// (catalog*.go) describe the newest release of each flavor, and additionally
// hold the settings that only older releases have. The histories below say since
// and until when a setting exists, and what it was like before it changed.
//
// Every entry was measured on the released binaries: testdata/releases.tsv holds
// what each of them reports, TestCatalogMatchesReleases compares the catalogs
// with it, and TestReleases (integration) repeats the measurements. A setting
// without an entry is the same in all supported releases.
//
// When a release changes a setting, update it in the lists and keep what it was
// before here.

var vanillaHistory = map[string]history{
	"economy.place_houses":              {since: "15.0-beta2"},
	"pf.yapf.disable_node_optimization": {until: "15.0-RC1"},
	"game_creation.water_borders":       {earlier: []former{{"15.1", withDefault(15)}}},

	// 16.0 took over settings of JGRPP, one of which replaced line_reverse_mode.
	"difficulty.line_reverse_mode":          {until: "16.0-beta1"},
	"difficulty.train_flip_reverse_allowed": {since: "16.0-beta1"},
	"economy.cargo_aging_rate":              {since: "16.0-beta1"},
	"economy.town_min_distance":             {since: "16.0-beta1"},
	"game_creation.average_height":          {since: "16.0-beta1"},
	"vehicle.aircraft_range":                {since: "16.0-beta1"},
	"vehicle.max_trains":                    {earlier: []former{{"16.0-beta2", maxOf(5000)}}},
	"vehicle.max_roadveh":                   {earlier: []former{{"16.0-beta2", maxOf(5000)}}},
	"vehicle.max_aircraft":                  {earlier: []former{{"16.0-beta2", maxOf(5000)}}},
	"vehicle.max_ships":                     {earlier: []former{{"16.0-beta2", maxOf(5000)}}},
}

// jgrppHistory does not build on vanillaHistory: JGRPP merges the changes of
// vanilla at its own pace.
var jgrppHistory = map[string]history{
	"economy.tick_rate":                           {until: "jgrpp-0.66.1"},
	"construction.rail_custom_bridge_heads":       {until: "jgrpp-0.67.0"},
	"construction.road_custom_bridge_heads":       {until: "jgrpp-0.67.0"},
	"construction.allow_road_stops_under_bridges": {until: "jgrpp-0.69.0"},
	"construction.allow_docks_under_bridges":      {until: "jgrpp-0.69.0"},
	"pf.yapf.disable_node_optimization":           {until: "jgrpp-0.69.0"},
	"game_creation.rivers_top_of_hill":            {until: "jgrpp-0.71.2"},
	"difficulty.line_reverse_mode":                {until: "jgrpp-0.72.0"},

	"difficulty.max_reliability_floor":           {since: "jgrpp-0.66.1"},
	"difficulty.reliability_decay_speed":         {since: "jgrpp-0.67.0"},
	"station.truncate_cargo":                     {since: "jgrpp-0.67.0"},
	"game_creation.better_town_placement":        {since: "jgrpp-0.69.0"},
	"game_creation.better_town_placement_radius": {since: "jgrpp-0.69.0"},
	"game_creation.wetlands_percentage":          {since: "jgrpp-0.69.0"},
	"vehicle.train_self_collision":               {since: "jgrpp-0.70.1"},
	"economy.linear_maintenance":                 {since: "jgrpp-0.70.2"},
	"vehicle.vehicle_intro_randomisation":        {since: "jgrpp-0.71.1"},
	"game_creation.average_height":               {since: "jgrpp-0.71.2"},
	"vehicle.aircraft_range":                     {since: "jgrpp-0.71.2"},
	"difficulty.train_flip_reverse_allowed":      {since: "jgrpp-0.72.0"},
	"economy.cargo_aging_rate":                   {since: "jgrpp-0.72.2"},

	"economy.min_town_land_area":  {earlier: []former{{"jgrpp-0.70.0", withDefault(0)}}},
	"economy.town_min_distance":   {earlier: []former{{"jgrpp-0.70.2", withRange(15, 500)}}},
	"game_creation.water_borders": {earlier: []former{{"jgrpp-0.71.2", withDefault(15)}}},

	// 0.69.0 and 0.69.1 only accept another value in a game whose configuration had
	// economy.timekeeping_units = 1 when the server started, and silently keep the
	// old one otherwise.
	"economy.minutes_per_calendar_year": {earlier: []former{{"jgrpp-0.69.2", toNewGame}, {"jgrpp-0.69.0", toLive}}},

	// Vehicle expiration was fixed for a game, as it still is in vanilla.
	"vehicle.never_expire_vehicles":       {earlier: []former{{"jgrpp-0.71.1", toNewGame}}},
	"vehicle.no_expire_vehicles_after":    {earlier: []former{{"jgrpp-0.71.1", toNewGame}}},
	"vehicle.no_introduce_vehicles_after": {earlier: []former{{"jgrpp-0.71.1", toNewGame}}},
}

func toNewGame(d SettingDef) SettingDef {
	d.ApplyMode = ApplyNewGame
	return d
}

func withDefault(def any) func(SettingDef) SettingDef {
	return func(d SettingDef) SettingDef {
		d.Default = def
		return d
	}
}
