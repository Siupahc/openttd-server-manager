package settings

import (
	"slices"
	"strconv"
	"strings"
)

// OpenTTD silently truncates longer strings.
const (
	maxServerNameBytes = 79
	maxPasswordBytes   = 32
)

const (
	idServerName     = "network.server_name"
	idServerPassword = "network.server_password"
	idRconPassword   = "network.rcon_password"

	defaultServerName = "Unnamed Server"

	// loanInterval is the granularity OpenTTD rounds difficulty.max_loan to.
	loanInterval = 10_000
	maxLoan      = 2_000_000_000
	maxYear      = 5_000_000
	maxVehicles  = 5000
)

var categories = []CategoryInfo{
	{CategoryNetwork, "Network & Server", "Server identity, access, player limits and automatic housekeeping."},
	{CategoryAutosave, "Autosave", "How often the server saves the game and how many autosaves it keeps."},
	{CategoryWorld, "World & Map Generation", "Climate, map size, dates and landscape of the game world."},
	{CategoryDifficulty, "Difficulty", "Money, breakdowns, disasters and how forgiving the towns are."},
	{CategoryEconomy, "Economy & Towns", "Economic model, town growth, cargo production and company actions."},
	{CategoryVehicles, "Vehicles & Limits", "Vehicle limits per company and vehicle behaviour."},
	{CategoryConstruction, "Construction, Stations & Pathfinding", "Building rules, station limits and train routing."},
}

// catalog lists the editable settings in display order. Settings the manager
// owns (ports, admin password and the other admin port settings) are
// deliberately missing. It is never modified; see clone.
var catalog = []SettingDef{
	// Network & server.
	text(CategoryNetwork, idServerName, FilePrivate, defaultServerName, maxServerNameBytes,
		"Server name", "Name shown to players in the server list."),
	password(CategoryNetwork, idServerPassword,
		"Server password", "Password required to join the server. Empty allows anyone to join."),
	password(CategoryNetwork, idRconPassword,
		"RCON password", "Password for remote console commands from in-game clients. Empty disables remote console access."),
	choice(CategoryNetwork, "network.server_game_type", ApplyLive, "local",
		options("local", "Local (not advertised)", "public", "Public (listed online)", "invite-only", "Invite only"),
		"Server visibility", "Whether the server registers with the OpenTTD game coordinator."),
	integer(CategoryNetwork, "network.max_clients", ApplyLive, 25, 2, 255,
		"Maximum players", "Maximum number of clients connected at the same time."),
	integer(CategoryNetwork, "network.max_companies", ApplyLive, 15, 1, 15,
		"Maximum companies", "Maximum number of companies in the game."),
	integer(CategoryNetwork, "network.min_active_clients", ApplyLive, 0, 0, 255,
		"Minimum active players", "The game pauses while fewer players than this are active in companies. 0 never pauses."),
	boolean(CategoryNetwork, "network.pause_on_join", ApplyLive, true,
		"Pause while joining", "Pause the game while a client is joining."),
	boolean(CategoryNetwork, "network.autoclean_companies", ApplyLive, false,
		"Remove abandoned companies", "Automatically remove companies without players, according to the limits below."),
	integer(CategoryNetwork, "network.autoclean_protected", ApplyLive, 36, 0, 240,
		"Remove empty companies after", "Months without players before a company is removed. 0 disables this limit.").unit("months"),
	integer(CategoryNetwork, "network.autoclean_novehicles", ApplyLive, 0, 0, 240,
		"Remove vehicle-less companies after", "Months without players before a company that owns no vehicles is removed. 0 disables this limit.").unit("months"),
	integer(CategoryNetwork, "network.restart_game_year", ApplyLive, 0, 0, maxYear,
		"Restart map in year", "Generate a new map once this calendar year is reached. 0 disables.").unit("year"),
	integer(CategoryNetwork, "network.restart_hours", ApplyLive, 0, 0, 65535,
		"Restart map after", "Generate a new map after this many hours of unpaused play. 0 disables.").unit("hours"),

	// Autosave.
	// OpenTTD accepts a live change of the interval but does not reschedule its
	// autosave timer until the next game or restart.
	integer(CategoryAutosave, "gui.autosave_interval", ApplyRestart, 10, 0, 1440,
		"Autosave interval", "Real-time minutes between autosaves. 0 disables autosaving.").unit("minutes"),
	integer(CategoryAutosave, "gui.max_num_autosaves", ApplyLive, 16, 0, 255,
		"Autosave slots", "Number of rotating autosave files to keep."),
	boolean(CategoryAutosave, "gui.keep_all_autosave", ApplyLive, false,
		"Keep all autosaves", "Name autosaves after company and date instead of rotating through a fixed number of files."),

	// World & map generation.
	choice(CategoryWorld, "game_creation.landscape", ApplyNewGame, "temperate",
		options("temperate", "Temperate", "arctic", "Sub-arctic", "tropic", "Sub-tropical", "toyland", "Toyland"),
		"Climate", "Landscape type of new maps."),
	choice(CategoryWorld, "game_creation.map_x", ApplyNewGame, "8", mapSizes(),
		"Map width", "Width of new maps in tiles."),
	choice(CategoryWorld, "game_creation.map_y", ApplyNewGame, "8", mapSizes(),
		"Map height", "Height of new maps in tiles."),
	integer(CategoryWorld, "game_creation.starting_year", ApplyNewGame, 1950, 0, maxYear,
		"Starting year", "Calendar year in which new games begin.").unit("year"),
	integer(CategoryWorld, "game_creation.ending_year", ApplyLive, 2050, 0, maxYear-1,
		"Scoring end year", "Year after which the final score is recorded. Play continues afterwards.").unit("year"),
	choice(CategoryWorld, "game_creation.town_name", ApplyNewGame, "english",
		options("english", "English (Original)", "french", "French", "german", "German", "american", "English (Additional)",
			"latin", "Latin-American", "silly", "Silly", "swedish", "Swedish", "dutch", "Dutch", "finnish", "Finnish",
			"polish", "Polish", "slovak", "Slovak", "norwegian", "Norwegian", "hungarian", "Hungarian",
			"austrian", "Austrian", "romanian", "Romanian", "czech", "Czech", "swiss", "Swiss", "danish", "Danish",
			"turkish", "Turkish", "italian", "Italian", "catalan", "Catalan"),
		"Town names", "Style of the town names generated on new maps."),
	choice(CategoryWorld, "difficulty.number_towns", ApplyNewGame, "2",
		numbered("Very low", "Low", "Normal", "High", "Custom"),
		"Number of towns", "How many towns new maps get. Custom uses game_creation.custom_town_number."),
	integer(CategoryWorld, "game_creation.custom_town_number", ApplyNewGame, 1, 1, 5000,
		"Custom number of towns", "Exact number of towns generated when Number of towns is set to Custom."),
	choice(CategoryWorld, "difficulty.industry_density", ApplyLive, "4",
		numbered("Funding only", "Minimal", "Very low", "Low", "Normal", "High", "Custom"),
		"Industry density", "Number of industries generated and maintained. Custom uses game_creation.custom_industry_number."),
	integer(CategoryWorld, "game_creation.custom_industry_number", ApplyNewGame, 1, 1, 5000,
		"Custom number of industries", "Exact number of industries generated when Industry density is set to Custom."),
	choice(CategoryWorld, "difficulty.terrain_type", ApplyNewGame, "1",
		numbered("Very flat", "Flat", "Hilly", "Mountainous", "Alpinist", "Custom height"),
		"Terrain type", "How mountainous new maps are."),
	integer(CategoryWorld, "game_creation.custom_terrain_type", ApplyNewGame, 30, 1, 255,
		"Custom max terrain height", "Maximum terrain height level when Terrain type is set to Custom height."),
	choice(CategoryWorld, "game_creation.variety", ApplyNewGame, "0",
		numbered("None", "Very low", "Low", "Medium", "High", "Very high"),
		"Variety distribution", "Controls how much terrain height varies across the map."),
	choice(CategoryWorld, "game_creation.tgen_smoothness", ApplyNewGame, "1",
		numbered("Very smooth", "Smooth", "Rough", "Very rough"),
		"Smoothness", "Roughness of terrain slopes generated on new maps."),
	choice(CategoryWorld, "difficulty.quantity_sea_lakes", ApplyNewGame, "0",
		numbered("Very low", "Low", "Medium", "High", "Custom"),
		"Sea level", "Amount of sea and lakes on new maps."),
	integer(CategoryWorld, "game_creation.custom_sea_level", ApplyNewGame, 1, 1, 90,
		"Custom sea level", "Percentage of the map covered by sea when Sea level is set to Custom.").unit("%"),
	choice(CategoryWorld, "game_creation.amount_of_rivers", ApplyNewGame, "2",
		numbered("None", "Few", "Medium", "Many"),
		"Rivers", "Amount of rivers on new maps."),
	boolean(CategoryWorld, "game_creation.freeform_edges", ApplyNewGame, true,
		"Freeform map edges", "Allow land right up to the edges of the map instead of surrounding it with water."),
	integer(CategoryWorld, "game_creation.water_borders", ApplyNewGame, 15, 0, 16,
		"Map edges (water borders)", "Bitmask of water borders (NE=1, SE=2, SW=4, NW=8; 15=all water, 16=random)."),

	// Difficulty.
	integer(CategoryDifficulty, "difficulty.max_loan", ApplyNewGame, 300_000, 0, maxLoan,
		"Maximum initial loan", "Largest loan a company can take, in steps of 10,000. 0 allows no loan.").step(loanInterval).unit("£"),
	integer(CategoryDifficulty, "difficulty.initial_interest", ApplyNewGame, 2, 2, 4,
		"Interest rate", "Yearly interest on loans.").unit("%"),
	choice(CategoryDifficulty, "difficulty.vehicle_breakdowns", ApplyLive, "1",
		numbered("None", "Reduced", "Normal"),
		"Vehicle breakdowns", "How often vehicles break down."),
	boolean(CategoryDifficulty, "difficulty.disasters", ApplyLive, false,
		"Disasters", "Allow random disasters."),
	boolean(CategoryDifficulty, "difficulty.infinite_money", ApplyLive, false,
		"Infinite money", "Allow unlimited spending and disable bankruptcy."),
	boolean(CategoryDifficulty, "difficulty.economy", ApplyLive, false,
		"Recessions", "Allow periodic recessions that reduce production."),
	choice(CategoryDifficulty, "difficulty.town_council_tolerance", ApplyLive, "0",
		numbered("Lenient", "Tolerant", "Hostile", "Permissive"),
		"Town council attitude", "How town authorities react to companies. Permissive never refuses an action."),

	// Economy & towns.
	boolean(CategoryEconomy, "economy.inflation", ApplyNewGame, false,
		"Inflation", "Costs and payments rise over time."),
	boolean(CategoryEconomy, "economy.infrastructure_maintenance", ApplyLive, false,
		"Infrastructure maintenance", "Companies pay upkeep for their infrastructure."),
	choice(CategoryEconomy, "economy.timekeeping_units", ApplyNewGame, "0",
		numbered("Calendar", "Wallclock"),
		"Timekeeping", "Calendar-based economy, or periods measured in real-time minutes."),
	integer(CategoryEconomy, "economy.minutes_per_calendar_year", ApplyNewGame, 12, 0, 10080,
		"Minutes per calendar year", "Real-time length of a calendar year; 0 freezes the calendar. Only with wallclock timekeeping: calendar timekeeping always uses 12.").unit("minutes"),
	choice(CategoryEconomy, "economy.town_growth_rate", ApplyLive, "2",
		numbered("None", "Slow", "Normal", "Fast", "Very fast"),
		"Town growth", "Speed at which towns grow."),
	integer(CategoryEconomy, "economy.town_cargo_scale", ApplyNewGame, 100, 15, 300,
		"Town cargo production", "Scales the cargo produced by towns.").unit("%"),
	integer(CategoryEconomy, "economy.industry_cargo_scale", ApplyNewGame, 100, 15, 300,
		"Industry cargo production", "Scales the cargo produced by industries.").unit("%"),
	boolean(CategoryEconomy, "economy.give_money", ApplyLive, true,
		"Money transfers", "Allow companies to give money to each other."),
	boolean(CategoryEconomy, "economy.bribe", ApplyLive, true,
		"Bribes", "Allow companies to bribe town authorities."),
	boolean(CategoryEconomy, "economy.exclusive_rights", ApplyLive, true,
		"Exclusive transport rights", "Allow buying exclusive transport rights in a town."),
	boolean(CategoryEconomy, "economy.multiple_industry_per_town", ApplyLive, false,
		"Duplicate industries per town", "Allow several industries of the same type near one town."),

	// Vehicles & limits.
	integer(CategoryVehicles, "vehicle.max_trains", ApplyLive, 500, 0, maxVehicles,
		"Maximum trains", "Trains each company may own."),
	integer(CategoryVehicles, "vehicle.max_roadveh", ApplyLive, 500, 0, maxVehicles,
		"Maximum road vehicles", "Road vehicles each company may own."),
	integer(CategoryVehicles, "vehicle.max_aircraft", ApplyLive, 200, 0, maxVehicles,
		"Maximum aircraft", "Aircraft each company may own."),
	integer(CategoryVehicles, "vehicle.max_ships", ApplyLive, 300, 0, maxVehicles,
		"Maximum ships", "Ships each company may own."),
	integer(CategoryVehicles, "vehicle.max_train_length", ApplyLive, 7, 1, 64,
		"Maximum train length", "Longest allowed train.").unit("tiles"),
	choice(CategoryVehicles, "vehicle.train_acceleration_model", ApplyLive, "1",
		numbered("Original", "Realistic"),
		"Train acceleration", "Physics used for train acceleration."),
	choice(CategoryVehicles, "vehicle.plane_crashes", ApplyLive, "2",
		numbered("None", "Reduced", "Normal"),
		"Plane crashes", "Chance of random aircraft crashes."),
	boolean(CategoryVehicles, "vehicle.never_expire_vehicles", ApplyNewGame, false,
		"Vehicles never expire", "Old vehicle models stay available for purchase."),
	boolean(CategoryVehicles, "vehicle.wagon_speed_limits", ApplyNewGame, true,
		"Wagon speed limits", "Wagons limit the top speed of their train."),
	choice(CategoryVehicles, "vehicle.road_side", ApplyNewGame, "right",
		options("left", "Left", "right", "Right"),
		"Driving side", "Side of the road vehicles drive on."),

	// Construction, stations & pathfinding.
	boolean(CategoryConstruction, "construction.build_on_slopes", ApplyNewGame, true,
		"Build on slopes", "Allow building on slopes and coasts."),
	boolean(CategoryConstruction, "construction.extra_dynamite", ApplyLive, true,
		"Extra dynamite", "Allow removing more town roads, bridges and tunnels."),
	integer(CategoryConstruction, "construction.max_bridge_length", ApplyNewGame, 64, 1, 4096,
		"Maximum bridge length", "Longest bridge that can be built.").unit("tiles"),
	integer(CategoryConstruction, "construction.max_tunnel_length", ApplyNewGame, 64, 1, 4096,
		"Maximum tunnel length", "Longest tunnel that can be built.").unit("tiles"),
	choice(CategoryConstruction, "construction.command_pause_level", ApplyNewGame, "1",
		numbered("No actions", "All non-construction actions", "All but landscape modifying actions", "All actions"),
		"Actions while paused", "What players may do while the game is paused."),
	integer(CategoryConstruction, "station.station_spread", ApplyLive, 12, 4, 64,
		"Station spread", "Maximum area a single station can cover.").unit("tiles"),
	boolean(CategoryConstruction, "station.distant_join_stations", ApplyLive, true,
		"Distant station joining", "Allow joining stations that do not touch each other."),
	boolean(CategoryConstruction, "station.never_expire_airports", ApplyNewGame, false,
		"Airports never expire", "Old airport types stay available."),
	boolean(CategoryConstruction, "pf.forbid_90_deg", ApplyLive, true,
		"Forbid 90° turns", "Trains and ships may not make 90 degree turns."),
}

func newDef(category, id string, valueType ValueType, mode ApplyMode, def any, label, description string) SettingDef {
	section, key, _ := strings.Cut(id, ".")
	return SettingDef{
		ID: id, Section: section, Key: key, File: FileMain, Category: category,
		Label: label, Description: description, Type: valueType, ApplyMode: mode, Default: def,
	}
}

func boolean(category, id string, mode ApplyMode, def bool, label, description string) SettingDef {
	return newDef(category, id, TypeBool, mode, def, label, description)
}

func integer(category, id string, mode ApplyMode, def, lo, hi int, label, description string) SettingDef {
	d := newDef(category, id, TypeInt, mode, def, label, description)
	d.Min, d.Max = &lo, &hi
	return d
}

func choice(category, id string, mode ApplyMode, def string, opts []EnumOption, label, description string) SettingDef {
	d := newDef(category, id, TypeEnum, mode, def, label, description)
	d.Options = opts
	return d
}

func text(category, id string, file ConfigFile, def string, maxBytes int, label, description string) SettingDef {
	d := newDef(category, id, TypeString, ApplyLive, def, label, description)
	d.File, d.MaxBytes = file, maxBytes
	return d
}

func password(category, id, label, description string) SettingDef {
	d := newDef(category, id, TypePassword, ApplyLive, "", label, description)
	d.File, d.MaxBytes, d.Sensitive = FileSecrets, maxPasswordBytes, true
	return d
}

func (d SettingDef) unit(u string) SettingDef {
	d.Unit = u
	return d
}

func (d SettingDef) step(n int) SettingDef {
	d.Step = &n
	return d
}

// options builds enum options from value, label pairs.
func options(pairs ...string) []EnumOption {
	opts := make([]EnumOption, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		opts = append(opts, EnumOption{Value: pairs[i], Label: pairs[i+1]})
	}
	return opts
}

// numbered builds the options of a setting whose values are 0, 1, 2, ...
func numbered(labels ...string) []EnumOption {
	opts := make([]EnumOption, len(labels))
	for i, label := range labels {
		opts[i] = EnumOption{Value: strconv.Itoa(i), Label: label}
	}
	return opts
}

// mapSizes are the map dimensions, stored as their base 2 logarithm.
func mapSizes() []EnumOption {
	var opts []EnumOption
	for bits := 6; bits <= 12; bits++ {
		opts = append(opts, EnumOption{Value: strconv.Itoa(bits), Label: strconv.Itoa(1 << bits)})
	}
	return opts
}

// clone returns a copy of d that shares no mutable data with it.
func (d SettingDef) clone() SettingDef {
	copyInt := func(p *int) *int {
		if p == nil {
			return nil
		}
		v := *p
		return &v
	}
	d.Min, d.Max, d.Step = copyInt(d.Min), copyInt(d.Max), copyInt(d.Step)
	d.Options = slices.Clone(d.Options)
	return d
}

// Categories returns the setting categories in display order.
func Categories() []CategoryInfo {
	return slices.Clone(categories)
}

// Catalog returns every editable setting in display order. The result is a copy.
func Catalog() []SettingDef {
	defs := make([]SettingDef, len(catalog))
	for i, d := range catalog {
		defs[i] = d.clone()
	}
	return defs
}

// Lookup returns the setting with the given "<section>.<key>" ID.
func Lookup(id string) (SettingDef, bool) {
	i := slices.IndexFunc(catalog, func(d SettingDef) bool { return d.ID == id })
	if i < 0 {
		return SettingDef{}, false
	}
	return catalog[i].clone(), true
}
