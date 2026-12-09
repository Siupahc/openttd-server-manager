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
)

var categories = []CategoryInfo{
	{CategoryNetwork, "Network & Server", "Server identity, access, player limits, timeouts and automatic housekeeping."},
	{CategoryAutosave, "Autosave", "How often the server saves the game and how many autosaves it keeps."},
	{CategoryWorld, "World & Map Generation", "Climate, map size, dates, terrain and landscape of newly generated worlds."},
	{CategoryDifficulty, "Difficulty", "Loans, costs, breakdowns, disasters, subsidies and AI competitors."},
	{CategoryEconomy, "Economy & Towns", "Economic model, town growth, cargo production, noise limits and company actions."},
	{CategoryVehicles, "Vehicles & Orders", "Vehicle limits, physics, expiration and station loading behaviour."},
	{CategoryConstruction, "Construction & Stations", "Building rules, rate limits, signals and station catchment."},
	{CategoryLinkgraph, "Cargo Distribution", "CargoDist routing modes, recalculation timing and passenger/cargo demand."},
	{CategoryPathfinding, "Pathfinding", "Signal waiting rules and YAPF routing penalties for trains, road vehicles and ships."},
	{CategoryScripts, "AI & Game Scripts", "Multiplayer AI availability, vehicle restrictions and script resource limits."},
}

// catalog lists every editable non-client OpenTTD 15.3 setting in display
// order (FlavorVanilla). Settings owned by the manager (ports, admin password
// and admin port flags), client-only UI/audio/video/per-company settings and
// settings OpenTTD does not load from config files (NotInConfig) are excluded.
// It is never modified; see clone. catalogJGRPP is derived from it.
var catalog = slices.Concat(
	catalogCore,
	catalogPathfinding,
	catalogScripts,
)

var catalogCore = []SettingDef{
	// CategoryNetwork.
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
	integer(CategoryNetwork, "network.restart_game_year", ApplyLive, 0, 0, 5000000,
		"Restart map in year", "Generate a new map once this calendar year is reached. 0 disables.").unit("year"),
	integer(CategoryNetwork, "network.restart_hours", ApplyLive, 0, 0, 65535,
		"Restart map after", "Generate a new map after this many hours of unpaused play. 0 disables.").unit("hours"),
	boolean(CategoryNetwork, "network.reload_cfg", ApplyLive, false,
		"Reload config on new map", "Reload openttd.cfg whenever a new game is started on the server."),
	integer(CategoryNetwork, "network.max_init_time", ApplyLive, 100, 0, 32000,
		"Max init time", "Game frames a client has to complete the initial connection handshake. 0 disables.").unit("frames"),
	integer(CategoryNetwork, "network.max_join_time", ApplyLive, 500, 0, 32000,
		"Max join time", "Game frames a client has to finish joining the server. 0 disables.").unit("frames"),
	integer(CategoryNetwork, "network.max_download_time", ApplyLive, 1000, 0, 32000,
		"Max map download time", "Game frames a client has to download the map before being disconnected. 0 disables.").unit("frames"),
	integer(CategoryNetwork, "network.max_password_time", ApplyLive, 2000, 0, 32000,
		"Max password entry time", "Game frames a client has to enter the server password. 0 disables.").unit("frames"),
	integer(CategoryNetwork, "network.max_lag_time", ApplyLive, 500, 0, 32000,
		"Max client lag time", "Game frames a client may fall behind the server before being disconnected. 0 disables.").unit("frames"),
	integer(CategoryNetwork, "network.commands_per_frame", ApplyLive, 2, 1, 65535,
		"Client commands per frame", "Maximum commands a client may send per game frame before being throttled."),
	integer(CategoryNetwork, "network.commands_per_frame_server", ApplyLive, 16, 1, 65535,
		"Server commands per frame", "Maximum commands the server may process per game frame."),
	integer(CategoryNetwork, "network.max_commands_in_queue", ApplyLive, 16, 1, 65535,
		"Max queued commands", "Maximum number of commands allowed in a client's outgoing queue."),
	integer(CategoryNetwork, "network.bytes_per_frame", ApplyLive, 8, 1, 65535,
		"Bytes per frame", "Average number of bytes per frame allocated to send map downloads to joining clients.").unit("bytes"),
	integer(CategoryNetwork, "network.bytes_per_frame_burst", ApplyLive, 256, 1, 65535,
		"Burst bytes per frame", "Maximum burst of bytes per frame sent to joining clients.").unit("bytes"),

	// CategoryAutosave.
	integer(CategoryAutosave, "gui.autosave_interval", ApplyRestart, 10, 0, 1440,
		"Autosave interval", "Real-time minutes between autosaves. 0 disables autosaving.").unit("minutes"),
	integer(CategoryAutosave, "gui.max_num_autosaves", ApplyLive, 16, 0, 255,
		"Autosave slots", "Number of rotating autosave files to keep."),
	boolean(CategoryAutosave, "gui.keep_all_autosave", ApplyLive, false,
		"Keep all autosaves", "Name autosaves after company and date instead of rotating through a fixed number of files."),
	boolean(CategoryAutosave, "gui.autosave_on_exit", ApplyLive, false,
		"Autosave on exit", "Automatically save the game to exit.sav when the server shuts down."),

	// CategoryWorld.
	choice(CategoryWorld, "game_creation.landscape", ApplyNewGame, "temperate",
		options("temperate", "Temperate", "arctic", "Sub-arctic", "tropic", "Sub-tropical", "toyland", "Toyland"),
		"Climate", "Landscape type of new maps."),
	choice(CategoryWorld, "game_creation.map_x", ApplyNewGame, "8",
		mapSizes(),
		"Map width", "Width of new maps in tiles."),
	choice(CategoryWorld, "game_creation.map_y", ApplyNewGame, "8",
		mapSizes(),
		"Map height", "Height of new maps in tiles."),
	integer(CategoryWorld, "game_creation.starting_year", ApplyNewGame, 1950, 0, 5000000,
		"Starting year", "Calendar year in which new games begin.").unit("year"),
	integer(CategoryWorld, "game_creation.ending_year", ApplyLive, 2050, 0, 4999999,
		"Scoring end year", "Year after which the final score is recorded. Play continues afterwards.").unit("year"),
	choice(CategoryWorld, "game_creation.town_name", ApplyNewGame, "english",
		options("english", "English (Original)", "french", "French", "german", "German", "american", "English (Additional)", "latin", "Latin-American", "silly", "Silly", "swedish", "Swedish", "dutch", "Dutch", "finnish", "Finnish", "polish", "Polish", "slovak", "Slovak", "norwegian", "Norwegian", "hungarian", "Hungarian", "austrian", "Austrian", "romanian", "Romanian", "czech", "Czech", "swiss", "Swiss", "danish", "Danish", "turkish", "Turkish", "italian", "Italian", "catalan", "Catalan"),
		"Town names", "Style of the town names generated on new maps."),
	choice(CategoryWorld, "difficulty.number_towns", ApplyNewGame, "2",
		numbered("Very low", "Low", "Normal", "High", "Custom"),
		"Number of towns", "How many towns new maps get. Custom uses game_creation.custom_town_number."),
	integer(CategoryWorld, "game_creation.custom_town_number", ApplyNewGame, 1, 1, 5000,
		"Custom number of towns", "Exact number of towns generated when Number of towns is set to Custom."),
	choice(CategoryWorld, "difficulty.industry_density", ApplyLive, "4",
		numbered("Funding only", "Minimal", "Very low", "Low", "Normal", "High", "Custom"),
		"Industry density", "Number of industries generated and maintained. Custom uses game_creation.custom_industry_number."),
	integer(CategoryWorld, "game_creation.custom_industry_number", ApplyNewGame, 1, 1, 64000,
		"Custom number of industries", "Exact number of industries generated when Industry density is set to Custom."),
	choice(CategoryWorld, "difficulty.terrain_type", ApplyNewGame, "1",
		numbered("Very flat", "Flat", "Hilly", "Mountainous", "Alpinist", "Custom height"),
		"Terrain type", "How mountainous new maps are."),
	integer(CategoryWorld, "game_creation.custom_terrain_type", ApplyNewGame, 30, 1, 255,
		"Custom max terrain height", "Maximum terrain height level when Terrain type is set to Custom height."),
	choice(CategoryWorld, "game_creation.land_generator", ApplyNewGame, "1",
		numbered("Original", "TerraGenesis"),
		"Land generator", "The original generator depends on the base graphics set, and composes fixed landscape shapes. TerraGenesis is a Perlin noise based generator with finer control settings."),
	choice(CategoryWorld, "game_creation.variety", ApplyNewGame, "0",
		numbered("None", "Very Low", "Low", "Medium", "High", "Very High"),
		"Variety distribution", "Controls how much terrain height varies across the map."),
	choice(CategoryWorld, "game_creation.tgen_smoothness", ApplyNewGame, "1",
		numbered("Very Smooth", "Smooth", "Rough", "Very Rough"),
		"Smoothness", "Roughness of terrain slopes generated on new maps."),
	choice(CategoryWorld, "difficulty.quantity_sea_lakes", ApplyNewGame, "0",
		numbered("Very low", "Low", "Medium", "High", "Custom"),
		"Sea level", "Amount of sea and lakes on new maps."),
	integer(CategoryWorld, "game_creation.custom_sea_level", ApplyNewGame, 1, 1, 90,
		"Custom sea level", "Percentage of the map covered by sea when Sea level is set to Custom.").unit("%"),
	choice(CategoryWorld, "game_creation.amount_of_rivers", ApplyNewGame, "2",
		numbered("None", "Few", "Medium", "Many"),
		"Rivers", "Amount of rivers on new maps."),
	integer(CategoryWorld, "game_creation.min_river_length", ApplyNewGame, 16, 2, 255,
		"Minimum river length", "Minimum length of rivers generated on new maps.").unit("tiles"),
	integer(CategoryWorld, "game_creation.river_route_random", ApplyNewGame, 5, 1, 255,
		"River route randomness", "Controls how much rivers wander rather than flowing straight downhill."),
	integer(CategoryWorld, "game_creation.water_borders", ApplyNewGame, 16, 0, 16,
		"Map edges (water borders)", "Bitmask of water borders (NE=1, SE=2, SW=4, NW=8; 15=all water, 16=random)."),
	integer(CategoryWorld, "game_creation.snow_coverage", ApplyNewGame, 40, 0, 100,
		"Snow coverage", "Approximate percentage of sub-arctic maps covered in snow.").unit("%"),
	integer(CategoryWorld, "game_creation.desert_coverage", ApplyNewGame, 50, 0, 100,
		"Desert coverage", "Approximate percentage of sub-tropical maps covered in desert.").unit("%"),
	choice(CategoryWorld, "game_creation.tree_placer", ApplyNewGame, "2",
		numbered("None", "Original", "Improved"),
		"Tree placer algorithm", "Choose the distribution of trees on the map: 'Original' plants trees uniformly scattered, 'Improved' plants them in groups."),
	integer(CategoryWorld, "game_creation.oil_refinery_limit", ApplyNewGame, 32, 12, 128,
		"Oil refinery edge distance", "Maximum distance from the map edge where oil refineries and oil rigs may appear.").unit("tiles"),
	integer(CategoryWorld, "game_creation.heightmap_height", ApplyNewGame, 30, 1, 255,
		"Heightmap max height", "Maximum terrain height when generating a map from a heightmap."),
	choice(CategoryWorld, "game_creation.heightmap_rotation", ApplyNewGame, "0",
		numbered("Counter clockwise", "Clockwise"),
		"Heightmap rotation", "Direction in which heightmaps are rotated on import."),

	// CategoryDifficulty.
	integer(CategoryDifficulty, "difficulty.max_loan", ApplyNewGame, 300000, 0, 2000000000,
		"Maximum initial loan", "Largest loan a company can take, in steps of 10,000. 0 allows no loan.").step(10000).unit("£"),
	integer(CategoryDifficulty, "difficulty.initial_interest", ApplyNewGame, 2, 2, 4,
		"Interest rate", "Yearly interest on loans.").unit("%"),
	choice(CategoryDifficulty, "difficulty.vehicle_costs", ApplyNewGame, "0",
		numbered("Low", "Medium", "High"),
		"Running costs", "Set level of maintenance and running costs of vehicles and infrastructure."),
	choice(CategoryDifficulty, "difficulty.construction_cost", ApplyNewGame, "0",
		numbered("Low", "Medium", "High"),
		"Construction costs", "Set level of construction and purchase costs."),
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
	choice(CategoryDifficulty, "difficulty.subsidy_multiplier", ApplyLive, "2",
		numbered("x1.5", "x2", "x3", "x4"),
		"Subsidy multiplier", "Set how much is paid for subsidised connections."),
	integer(CategoryDifficulty, "difficulty.subsidy_duration", ApplyLive, 1, 0, 5000,
		"Subsidy duration", "Number of years a subsidy remains active once awarded. 0 disables new subsidies.").unit("years"),
	boolean(CategoryDifficulty, "difficulty.line_reverse_mode", ApplyLive, false,
		"Disallow train reversing in stations", "If enabled, trains will not reverse in non-terminus stations, even if there is a shorter path to their next destination when reversing."),
	integer(CategoryDifficulty, "difficulty.max_no_competitors", ApplyLive, 0, 0, 14,
		"Maximum AI competitors", "Maximum number of AI-controlled competitor companies allowed in the game."),
	integer(CategoryDifficulty, "difficulty.competitors_interval", ApplyLive, 10, 0, 500,
		"AI start interval", "Minutes between starting new AI competitors. 0 starts them as soon as possible.").unit("minutes"),
	choice(CategoryDifficulty, "difficulty.competitor_speed", ApplyLive, "2",
		numbered("Very Slow", "Slow", "Medium", "Fast", "Very Fast"),
		"Construction speed", "Limit the amount of construction actions for AIs."),

	// CategoryEconomy.
	boolean(CategoryEconomy, "economy.inflation", ApplyNewGame, false,
		"Inflation", "Costs and payments rise over time."),
	boolean(CategoryEconomy, "economy.infrastructure_maintenance", ApplyLive, false,
		"Infrastructure maintenance", "Companies pay upkeep for their infrastructure."),
	choice(CategoryEconomy, "economy.timekeeping_units", ApplyNewGame, "0",
		numbered("Calendar", "Wallclock"),
		"Timekeeping", "Calendar-based economy, or periods measured in real-time minutes."),
	integer(CategoryEconomy, "economy.minutes_per_calendar_year", ApplyNewGame, 12, 0, 10080,
		"Minutes per calendar year", "Real-time length of a calendar year; 0 freezes the calendar. Only with wallclock timekeeping: calendar timekeeping always uses 12.").unit("minutes"),
	choice(CategoryEconomy, "economy.type", ApplyLive, "1",
		numbered("Original", "Smooth", "Frozen"),
		"Economy type", "Smooth economy makes production changes more often, and in smaller steps. Frozen economy stops production changes and industry closures. This setting may have no effect if industry types are provided by a NewGRF.{}{}Industry production per month may still appear to vary if the economy is Frozen, because production is triggered at fixed intervals which do not exactly correspond to months."),
	choice(CategoryEconomy, "economy.town_growth_rate", ApplyLive, "2",
		numbered("None", "Slow", "Normal", "Fast", "Very fast"),
		"Town growth", "Speed at which towns grow."),
	choice(CategoryEconomy, "economy.town_layout", ApplyLive, "0",
		numbered("Original", "Better roads", "2x2 grid", "3x3 grid", "Random"),
		"Road layout for new towns", "Layout for the road network of towns."),
	integer(CategoryEconomy, "economy.town_cargo_scale", ApplyNewGame, 100, 15, 300,
		"Town cargo production", "Scales the cargo produced by towns.").unit("%"),
	integer(CategoryEconomy, "economy.industry_cargo_scale", ApplyNewGame, 100, 15, 300,
		"Industry cargo production", "Scales the cargo produced by industries.").unit("%"),
	choice(CategoryEconomy, "economy.town_cargogen_mode", ApplyLive, "1",
		numbered("Quadratic (original)", "Linear"),
		"Town cargo generation", "How much cargo is produced by houses in towns, relative to the overall population of the town.{}Quadratic growth: A town twice the size generates four times as many passengers.{}Linear growth: A town twice the size generates twice the amount of passengers."),
	integer(CategoryEconomy, "economy.larger_towns", ApplyLive, 4, 0, 255,
		"Proportion of towns that will become cities", "Amount of towns which will become a city, thus a town which starts out larger and grows faster."),
	integer(CategoryEconomy, "economy.initial_city_size", ApplyLive, 2, 1, 10,
		"Initial city size multiplier", "Average size of cities relative to normal towns at start of the game."),
	boolean(CategoryEconomy, "economy.give_money", ApplyLive, true,
		"Money transfers", "Allow companies to give money to each other."),
	boolean(CategoryEconomy, "economy.bribe", ApplyLive, true,
		"Bribes", "Allow companies to bribe town authorities."),
	boolean(CategoryEconomy, "economy.exclusive_rights", ApplyLive, true,
		"Exclusive transport rights", "Allow buying exclusive transport rights in a town."),
	boolean(CategoryEconomy, "economy.multiple_industry_per_town", ApplyLive, false,
		"Duplicate industries per town", "Allow several industries of the same type near one town."),
	boolean(CategoryEconomy, "economy.allow_town_roads", ApplyNewGame, true,
		"Towns are allowed to build roads", "Allow towns to build roads for growth. Disable to prevent town authorities from building roads themselves."),
	boolean(CategoryEconomy, "economy.allow_town_level_crossings", ApplyNewGame, true,
		"Towns are allowed to build level crossings", "Enabling this setting allows towns to build level crossings."),
	choice(CategoryEconomy, "economy.found_town", ApplyLive, "0",
		numbered("Forbidden", "Allowed", "Allowed, custom town layout"),
		"Founding towns in game", "Enabling this setting allows players to found new towns in the game."),
	choice(CategoryEconomy, "economy.place_houses", ApplyLive, "0",
		numbered("Forbidden", "Allowed", "Allowed, fully constructed"),
		"Placing individual town houses", "Enabling this setting allows players to place town houses manually."),
	boolean(CategoryEconomy, "economy.fund_buildings", ApplyLive, true,
		"Allow funding buildings", "Allow companies to give money to towns for funding new houses."),
	boolean(CategoryEconomy, "economy.fund_roads", ApplyLive, true,
		"Allow funding local road reconstruction", "Allow companies to give money to towns for road re-construction to sabotage road-based services in the town."),
	boolean(CategoryEconomy, "economy.station_noise_level", ApplyNewGame, false,
		"Limit airport placement based on noise level", "Allow towns to block airport construction based on their noise acceptance level, which is based on the town's population and airport size and distance. If this setting is disabled, towns allow only two airports unless the local authority attitude is set to \"Permissive\"."),
	integer(CategoryEconomy, "economy.feeder_payment_share", ApplyLive, 75, 0, 100,
		"Feeder leg profit share", "Percentage of total leg profit paid out on transfer orders.").unit("%"),
	boolean(CategoryEconomy, "economy.mod_road_rebuild", ApplyLive, true,
		"Remove absurd road elements", "Allow towns to remove redundant or awkward road tiles during road construction."),
	integer(CategoryEconomy, "economy.dist_local_authority", ApplyLive, 20, 5, 60,
		"Local authority radius", "Maximum distance in tiles from a town centre controlled by its local authority.").unit("tiles"),
	integer(CategoryEconomy, "economy.town_noise_population[0]", ApplyLive, 800, 200, 65535,
		"Noise population threshold (Lenient)", "Town population needed per extra unit of airport noise tolerance under lenient town councils."),
	integer(CategoryEconomy, "economy.town_noise_population[1]", ApplyLive, 2000, 400, 65535,
		"Noise population threshold (Tolerant)", "Town population needed per extra unit of airport noise tolerance under tolerant town councils."),
	integer(CategoryEconomy, "economy.town_noise_population[2]", ApplyLive, 4000, 800, 65535,
		"Noise population threshold (Hostile)", "Town population needed per extra unit of airport noise tolerance under hostile town councils."),
	integer(CategoryEconomy, "economy.town_noise_population[3]", ApplyLive, 400, 100, 65535,
		"Noise population threshold (Permissive)", "Town population needed per extra unit of airport noise tolerance under permissive town councils."),

	// CategoryVehicles.
	integer(CategoryVehicles, "vehicle.max_trains", ApplyLive, 500, 0, 5000,
		"Maximum trains", "Trains each company may own."),
	integer(CategoryVehicles, "vehicle.max_roadveh", ApplyLive, 500, 0, 5000,
		"Maximum road vehicles", "Road vehicles each company may own."),
	integer(CategoryVehicles, "vehicle.max_aircraft", ApplyLive, 200, 0, 5000,
		"Maximum aircraft", "Aircraft each company may own."),
	integer(CategoryVehicles, "vehicle.max_ships", ApplyLive, 300, 0, 5000,
		"Maximum ships", "Ships each company may own."),
	integer(CategoryVehicles, "vehicle.max_train_length", ApplyLive, 7, 1, 64,
		"Maximum train length", "Longest allowed train.").unit("tiles"),
	choice(CategoryVehicles, "vehicle.train_acceleration_model", ApplyLive, "1",
		numbered("Original", "Realistic"),
		"Train acceleration", "Physics used for train acceleration."),
	choice(CategoryVehicles, "vehicle.roadveh_acceleration_model", ApplyLive, "1",
		numbered("Original", "Realistic"),
		"Road vehicle acceleration model", "Select the physics model for road vehicle acceleration. The \"original\" model penalises slopes equally for all vehicles. The \"realistic\" model penalises slopes depending on various properties of the engine, for example 'tractive effort'."),
	integer(CategoryVehicles, "vehicle.train_slope_steepness", ApplyLive, 3, 0, 10,
		"Train slope steepness", "Steepness of slopes used by realistic train acceleration.").unit("%"),
	integer(CategoryVehicles, "vehicle.roadveh_slope_steepness", ApplyLive, 7, 0, 10,
		"Road vehicle slope steepness", "Steepness of slopes used by realistic road vehicle acceleration.").unit("%"),
	choice(CategoryVehicles, "vehicle.plane_crashes", ApplyLive, "2",
		numbered("None", "Reduced", "Normal"),
		"Plane crashes", "Chance of random aircraft crashes."),
	choice(CategoryVehicles, "vehicle.plane_speed", ApplyNewGame, "4",
		options("1", "1/1 (Full speed)", "2", "1/2", "3", "1/3", "4", "1/4 (Default)"),
		"Plane speed factor", "Set the relative speed of planes compared to other vehicle types, to reduce the amount of income of transport by aircraft."),
	integer(CategoryVehicles, "vehicle.freight_trains", ApplyNewGame, 1, 1, 255,
		"Freight weight multiplier", "Multiplies cargo weight on freight trains to simulate heavy trains."),
	boolean(CategoryVehicles, "vehicle.never_expire_vehicles", ApplyNewGame, false,
		"Vehicles never expire", "Old vehicle models stay available for purchase."),
	boolean(CategoryVehicles, "vehicle.wagon_speed_limits", ApplyNewGame, true,
		"Wagon speed limits", "Wagons limit the top speed of their train."),
	choice(CategoryVehicles, "vehicle.road_side", ApplyNewGame, "right",
		options("left", "Left", "right", "Right"),
		"Driving side", "Side of the road vehicles drive on."),
	boolean(CategoryVehicles, "vehicle.disable_elrails", ApplyNewGame, false,
		"Disable electric rails", "Enabling this setting disables the requirement to electrify tracks to make electric engines run on them."),
	boolean(CategoryVehicles, "vehicle.dynamic_engines", ApplyNewGame, true,
		"Multiple NewGRF engine sets", "Allow vehicles from multiple NewGRF engine sets to coexist in the same game."),
	integer(CategoryVehicles, "vehicle.extend_vehicle_life", ApplyLive, 0, 0, 100,
		"Extend vehicle life", "Extra years added to the base lifespan of all vehicles.").unit("years"),
	choice(CategoryVehicles, "vehicle.smoke_amount", ApplyLive, "2",
		numbered("None", "Original", "Realistic"),
		"Amount of vehicle smoke/sparks", "Set how much smoke or how many sparks are emitted by vehicles."),
	boolean(CategoryVehicles, "order.improved_load", ApplyNewGame, true,
		"Improved loading algorithm", "Load vehicles one at a time at stations instead of splitting cargo across waiting vehicles."),
	boolean(CategoryVehicles, "order.gradual_loading", ApplyNewGame, true,
		"Gradual loading", "Load and unload vehicles gradually over time instead of all at once."),
	boolean(CategoryVehicles, "order.selectgoods", ApplyLive, true,
		"Deliver cargo only on demand", "Stations only start accepting cargo from industries once a vehicle has visited to pick it up."),
	boolean(CategoryVehicles, "order.no_servicing_if_no_breakdowns", ApplyLive, true,
		"Disable servicing when breakdowns set to none", "When enabled, vehicles do not get serviced if they cannot break down."),
	boolean(CategoryVehicles, "order.serviceathelipad", ApplyLive, true,
		"Service helicopters at helipads automatically", "Service helicopters after every landing, even if there is no depot at the airport."),
	boolean(CategoryVehicles, "order.station_length_loading_penalty", ApplyLive, true,
		"Loading speed penalty for trains that are longer than the station", "When enabled, trains which are too long for the station load more slowly than a train which fits the station. This setting does not affect pathfinding."),

	// CategoryConstruction.
	boolean(CategoryConstruction, "construction.build_on_slopes", ApplyNewGame, true,
		"Build on slopes", "Allow building on slopes and coasts."),
	boolean(CategoryConstruction, "construction.freeform_edges", ApplyLive, true,
		"Freeform map edges", "Allow land right up to the edges of the map instead of surrounding it with water."),
	boolean(CategoryConstruction, "construction.extra_dynamite", ApplyLive, true,
		"Extra dynamite", "Allow removing more town roads, bridges and tunnels."),
	boolean(CategoryConstruction, "construction.autoslope", ApplyLive, true,
		"Allow landscaping under buildings, tracks, etc.", "Allow landscaping under buildings and tracks without removing them."),
	integer(CategoryConstruction, "construction.max_bridge_length", ApplyNewGame, 64, 1, 4096,
		"Maximum bridge length", "Longest bridge that can be built.").unit("tiles"),
	integer(CategoryConstruction, "construction.max_bridge_height", ApplyNewGame, 12, 1, 255,
		"Maximum bridge height", "Maximum height above terrain for bridges.").unit("levels"),
	integer(CategoryConstruction, "construction.max_tunnel_length", ApplyNewGame, 64, 1, 4096,
		"Maximum tunnel length", "Longest tunnel that can be built.").unit("tiles"),
	integer(CategoryConstruction, "construction.map_height_limit", ApplyNewGame, 0, 15, 255,
		"Map height limit", "Maximum terrain height level on the map. 0 picks an automatic limit (otherwise 15 to 255).").allowZero().unit("levels"),
	choice(CategoryConstruction, "construction.command_pause_level", ApplyNewGame, "1",
		numbered("No actions", "All non-construction actions", "All but landscape modifying actions", "All actions"),
		"Actions while paused", "What players may do while the game is paused."),
	choice(CategoryConstruction, "construction.train_signal_side", ApplyNewGame, "1",
		numbered("On the left", "On the driving side", "On the right"),
		"Show signals", "Select on which side of the track to place signals."),
	choice(CategoryConstruction, "construction.raw_industry_construction", ApplyLive, "0",
		numbered("None", "As other industries", "Prospecting"),
		"Manual primary industry construction method", "Method of funding a primary industry. 'none' means it is not possible to fund any, 'prospecting' means funding is possible, but construction occurs in a random spot on the map and may as well fail, 'as other industries' means raw industries can be constructed by companies like processing industries in any position they like."),
	integer(CategoryConstruction, "construction.industry_platform", ApplyLive, 1, 0, 4,
		"Flat area around industries", "Minimum flat tiles around newly generated industries.").unit("tiles"),
	choice(CategoryConstruction, "construction.extra_tree_placement", ApplyLive, "2",
		numbered("Grow but don't spread (breaks lumber mill)", "Grow but only spread in rainforests", "Grow and spread everywhere", "Don't grow, don't spread (breaks lumber mill)"),
		"In game placement of trees", "Control random appearance of trees during the game. This might affect industries which rely on tree growth, for example lumber mills."),
	boolean(CategoryConstruction, "construction.road_stop_on_town_road", ApplyLive, true,
		"Allow drive-through road stops on roads owned by towns", "Allow construction of drive-through road stops on roads owned by towns."),
	boolean(CategoryConstruction, "construction.road_stop_on_competitor_road", ApplyLive, true,
		"Allow drive-through road stops on roads owned by competitors", "Allow construction of drive-through road stops on roads owned by other companies."),
	boolean(CategoryConstruction, "construction.crossing_with_competitor", ApplyLive, true,
		"Allow level crossings with roads or rails owned by competitors", "Allow construction of level crossings on roads or rails owned by competitors."),
	integer(CategoryConstruction, "station.station_spread", ApplyLive, 12, 4, 64,
		"Station spread", "Maximum area a single station can cover.").unit("tiles"),
	boolean(CategoryConstruction, "station.distant_join_stations", ApplyLive, true,
		"Distant station joining", "Allow joining stations that do not touch each other."),
	boolean(CategoryConstruction, "station.modified_catchment", ApplyLive, true,
		"Allow more realistically sized catchment areas", "Have differently sized catchment areas for different types of stations and airports."),
	boolean(CategoryConstruction, "station.serve_neutral_industries", ApplyLive, true,
		"Company stations can serve industries with attached neutral stations", "When enabled, industries with attached stations (such as Oil Rigs) may also be served by company-owned stations built nearby. When disabled, these industries may only be served by their attached stations. Any nearby company stations won't be able to serve them, nor will the attached station serve anything else other than the industry."),
	boolean(CategoryConstruction, "station.never_expire_airports", ApplyNewGame, false,
		"Airports never expire", "Old airport types stay available."),
	integer(CategoryConstruction, "construction.terraform_per_64k_frames", ApplyLive, 4194304, 0, 1073741824,
		"Terraforming rate limit", "Terraform actions refilled per 65,536 game frames (65,536 = 1 tile per frame). 0 disables."),
	integer(CategoryConstruction, "construction.terraform_frame_burst", ApplyLive, 4096, 0, 32768,
		"Terraforming burst limit", "Maximum tiles a company can terraform in a single burst.").unit("tiles"),
	integer(CategoryConstruction, "construction.clear_per_64k_frames", ApplyLive, 4194304, 0, 1073741824,
		"Tile clearing rate limit", "Tile-clearing actions refilled per 65,536 game frames. 0 disables."),
	integer(CategoryConstruction, "construction.clear_frame_burst", ApplyLive, 4096, 0, 32768,
		"Tile clearing burst limit", "Maximum tiles a company can clear in a single burst.").unit("tiles"),
	integer(CategoryConstruction, "construction.tree_per_64k_frames", ApplyLive, 4194304, 0, 1073741824,
		"Tree planting rate limit", "Tree-planting actions refilled per 65,536 game frames. 0 disables."),
	integer(CategoryConstruction, "construction.tree_frame_burst", ApplyLive, 4096, 0, 32768,
		"Tree planting burst limit", "Maximum trees a company can plant in a single burst."),
	integer(CategoryConstruction, "construction.build_object_per_64k_frames", ApplyLive, 2097152, 0, 1073741824,
		"Object building rate limit", "Object-building actions refilled per 65,536 game frames. 0 disables."),
	integer(CategoryConstruction, "construction.build_object_frame_burst", ApplyLive, 2048, 0, 32768,
		"Object building burst limit", "Maximum object tiles a company can build in a single burst.").unit("tiles"),

	// CategoryLinkgraph.
	choice(CategoryLinkgraph, "linkgraph.distribution_pax", ApplyLive, "0",
		numbered("Manual", "Asymmetric", "Symmetric"),
		"Distribution mode for passengers", "\"Symmetric\" means that roughly the same number of passengers will go from a station A to a station B as from B to A. \"Asymmetric\" means that arbitrary numbers of passengers can go in either direction. \"Manual\" means that no automatic distribution will take place for passengers."),
	choice(CategoryLinkgraph, "linkgraph.distribution_mail", ApplyLive, "0",
		numbered("Manual", "Asymmetric", "Symmetric"),
		"Distribution mode for mail", "\"Symmetric\" means that roughly the same amount of mail will be sent from a station A to a station B as from B to A. \"Asymmetric\" means that arbitrary amounts of mail can be sent in either direction. \"Manual\" means that no automatic distribution will take place for mail."),
	choice(CategoryLinkgraph, "linkgraph.distribution_armoured", ApplyLive, "0",
		numbered("Manual", "Asymmetric", "Symmetric"),
		"Distribution mode for the ARMOURED cargo class", "The ARMOURED cargo class contains valuables in the temperate, diamonds in the subtropical, or gold in the subarctic climate. NewGRFs may change that. \"Symmetric\" means that roughly the same amount of that cargo will be sent from a station A to a station B as from B to A. \"Asymmetric\" means that arbitrary amounts of that cargo can be sent in either direction. \"Manual\" means that no automatic distribution will take place for that cargo. It is recommended to set this to asymmetric or manual when playing subarctic or subtropic, as banks only receive cargo in these climates. For temperate you can also choose symmetric as banks will send valuables back to the origin bank."),
	choice(CategoryLinkgraph, "linkgraph.distribution_default", ApplyLive, "0",
		numbered("Manual", "Asymmetric"),
		"Distribution mode for other cargo classes", "\"Asymmetric\" means that arbitrary amounts of cargo can be sent in either direction. \"Manual\" means that no automatic distribution will take place for those cargoes."),
	integer(CategoryLinkgraph, "linkgraph.recalc_interval", ApplyLive, 8, 4, 90,
		"Link graph update interval", "Seconds between recalculations of each cargo distribution graph component.").unit("seconds"),
	integer(CategoryLinkgraph, "linkgraph.recalc_time", ApplyLive, 32, 1, 9000,
		"Link graph recalculation time", "Seconds allocated to recalculate each link graph component.").unit("seconds"),
	integer(CategoryLinkgraph, "linkgraph.accuracy", ApplyLive, 16, 2, 64,
		"Distribution accuracy", "The higher you set this the more CPU time the calculation of the link graph will take. If it takes too long you may notice lag. If you set it to a low value, however, the distribution will be inaccurate, and you may notice cargo not being sent to the places you expect it to go."),
	integer(CategoryLinkgraph, "linkgraph.demand_distance", ApplyLive, 100, 0, 255,
		"Distance effect on demand", "How strongly distance between stations reduces passenger and cargo demand.").unit("%"),
	integer(CategoryLinkgraph, "linkgraph.demand_size", ApplyLive, 100, 0, 100,
		"Symmetric demand return rate", "Percentage of cargo sent back in the reverse direction under symmetric distribution.").unit("%"),
	integer(CategoryLinkgraph, "linkgraph.short_path_saturation", ApplyLive, 80, 0, 250,
		"Short path saturation", "Target saturation percentage for shorter routes before overflowing cargo onto longer routes.").unit("%"),
}

var catalogScripts = []SettingDef{
	boolean(CategoryScripts, "ai.ai_in_multiplayer", ApplyLive, true,
		"Allow AIs in multiplayer", "Allow AI computer players to participate in multiplayer games."),
	boolean(CategoryScripts, "ai.ai_disable_veh_train", ApplyLive, false,
		"Disable trains for computer", "Enabling this setting makes building trains impossible for a computer player."),
	boolean(CategoryScripts, "ai.ai_disable_veh_roadveh", ApplyLive, false,
		"Disable road vehicles for computer", "Enabling this setting makes building road vehicles impossible for a computer player."),
	boolean(CategoryScripts, "ai.ai_disable_veh_aircraft", ApplyLive, false,
		"Disable aircraft for computer", "Enabling this setting makes building aircraft impossible for a computer player."),
	boolean(CategoryScripts, "ai.ai_disable_veh_ship", ApplyLive, false,
		"Disable ships for computer", "Enabling this setting makes building ships impossible for a computer player."),
	integer(CategoryScripts, "script.script_max_opcode_till_suspend", ApplyNewGame, 10000, 500, 250000,
		"Script opcodes before suspend", "Maximum Squirrel opcodes a script may run per tick before being suspended.").unit("opcodes"),
	integer(CategoryScripts, "script.script_max_memory_megabytes", ApplyNewGame, 1024, 8, 8192,
		"Max script memory", "Maximum RAM a single AI or Game Script instance may allocate.").unit("MB"),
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

func (d SettingDef) file(f ConfigFile) SettingDef {
	d.File = f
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

func (d SettingDef) allowZero() SettingDef {
	d.AllowZero = true
	return d
}

// jgrppOnly marks d as a setting JGRPP added.
func (d SettingDef) jgrppOnly() SettingDef {
	d.JGRPPOnly = true
	return d
}

// inSections makes d live in all of the given sections of its file, the first
// one that has the key being the one read.
func (d SettingDef) inSections(sections ...string) SettingDef {
	d.iniSections = sections
	return d
}

// literalValues makes d an enum whose values are free text for OpenTTD.
func (d SettingDef) literalValues() SettingDef {
	d.literal = true
	return d
}

// sections returns the sections of d's file that hold the setting, by priority.
func (d SettingDef) sections() []string {
	if len(d.iniSections) > 0 {
		return d.iniSections
	}
	return []string{d.Section}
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
	d.iniSections = slices.Clone(d.iniSections)
	return d
}

// flavorOrVanilla maps the empty flavor to FlavorVanilla.
func flavorOrVanilla(flavor Flavor) Flavor {
	if flavor == "" {
		return FlavorVanilla
	}
	return flavor
}

// catalogOf returns the settings of flavor, which is not to be modified, and
// whether the flavor exists.
func catalogOf(flavor Flavor) ([]SettingDef, bool) {
	switch flavorOrVanilla(flavor) {
	case FlavorVanilla:
		return catalog, true
	case FlavorJGRPP:
		return catalogJGRPP, true
	}
	return nil, false
}

// CategoriesFor returns the setting categories of flavor in display order, or
// nil for an unknown flavor. The empty flavor is FlavorVanilla.
func CategoriesFor(flavor Flavor) []CategoryInfo {
	switch flavorOrVanilla(flavor) {
	case FlavorVanilla:
		return slices.Clone(categories)
	case FlavorJGRPP:
		return slices.Clone(categoriesJGRPP)
	}
	return nil
}

// CatalogFor returns every editable setting of flavor in display order, or nil
// for an unknown flavor. The result is a copy.
func CatalogFor(flavor Flavor) []SettingDef {
	source, ok := catalogOf(flavor)
	if !ok {
		return nil
	}
	defs := make([]SettingDef, len(source))
	for i, d := range source {
		defs[i] = d.clone()
	}
	return defs
}

// LookupFor returns the setting of flavor with the given "<section>.<key>" ID.
func LookupFor(flavor Flavor, id string) (SettingDef, bool) {
	source, _ := catalogOf(flavor)
	i := slices.IndexFunc(source, func(d SettingDef) bool { return d.ID == id })
	if i < 0 {
		return SettingDef{}, false
	}
	return source[i].clone(), true
}

// Categories returns the setting categories of FlavorVanilla in display order.
func Categories() []CategoryInfo { return CategoriesFor(FlavorVanilla) }

// Catalog returns every editable FlavorVanilla setting in display order. The
// result is a copy.
func Catalog() []SettingDef { return CatalogFor(FlavorVanilla) }

// Lookup returns the FlavorVanilla setting with the given "<section>.<key>" ID.
func Lookup(id string) (SettingDef, bool) { return LookupFor(FlavorVanilla, id) }
