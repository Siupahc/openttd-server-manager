package settings

// jgrppWorld holds the map generation settings JGRPP added. They only matter for
// newly generated maps.
var jgrppWorld = jgrppAll(
	// Climate.
	choice(CategoryWorld, "game_creation.climate_threshold_mode", ApplyNewGame, "0",
		numbered("Coverage", "Manual"),
		"Climate threshold mode", "Whether the snow line and the rainforest or desert line are worked out from the coverage percentages or set by hand."),
	integer(CategoryWorld, "game_creation.snow_line_height", ApplyNewGame, 10, 2, 253,
		"Snow line height", "Height at which snow starts in the sub-arctic climate. It also affects industry generation and town growth. Usually worked out from the snow coverage.").unit("levels"),
	integer(CategoryWorld, "game_creation.rainforest_line_height", ApplyNewGame, 8, 1, 255,
		"Rainforest line height", "Height at which rainforest starts in the sub-tropical climate. It also affects industry generation and town growth.").unit("levels"),

	// Water.
	integer(CategoryWorld, "game_creation.river_tropics_width", ApplyNewGame, 5, 2, 51,
		"Tropics width around rivers", "Total width, on both sides of a river, of the tropic zone around it in the sub-tropical climate.").unit("tiles"),
	integer(CategoryWorld, "game_creation.lake_tropics_width", ApplyNewGame, 5, 2, 51,
		"Tropics width around lakes", "Total width, on both sides of a lake, of the tropic zone around it in the sub-tropical climate.").unit("tiles"),
	choice(CategoryWorld, "game_creation.coast_tropics_width", ApplyNewGame, "0",
		numbered("Default", "Medium", "Large", "Extra Large"),
		"Tropics width around coasts", "Width of the tropic zone around coasts in the sub-tropical climate."),
	integer(CategoryWorld, "game_creation.lake_size", ApplyNewGame, 8, 0, 100,
		"Size of lakes", "Size of the lakes generated along rivers. 0 means no lakes."),
	boolean(CategoryWorld, "game_creation.lakes_allowed_in_deserts", ApplyNewGame, false,
		"Lakes and rivers in sub-tropical deserts", "Allow lakes and rivers to be generated in sub-tropical deserts."),
	integer(CategoryWorld, "game_creation.wetlands_percentage", ApplyNewGame, 60, 0, 100,
		"Wetlands percentage", "Percentage of lakes that are generated as wetlands instead.").unit("%"),

	boolean(CategoryWorld, "game_creation.rivers_top_of_hill", ApplyNewGame, true,
		"Rivers spring at the top of hills", "Require the springs of rivers to be near the top of hills."),

	// Rocks.
	integer(CategoryWorld, "game_creation.amount_of_rocks", ApplyNewGame, 5, 1, 255,
		"Size of rocky patches", "Size of rocky patches. High values can cover a large part of the map."),
	integer(CategoryWorld, "game_creation.height_affects_rocks", ApplyNewGame, 0, 0, 25,
		"Rocky patches grow with height", "How much rocky patches grow with height, on top of their size. Works best with a low size."),

	// Towns.
	choice(CategoryWorld, "game_creation.build_public_roads", ApplyNewGame, "0",
		numbered("None (Default)", "Build with curves", "Build and avoid curves"),
		"Build public roads connecting towns", "Generate public roads between towns, which takes a while on big maps. Build and avoid curves makes very grid-like connections."),
	boolean(CategoryWorld, "game_creation.better_town_placement", ApplyNewGame, false,
		"Better town placement", "When placing a town, prefer places near the sea, lakes or rivers, or in a valley."),
	integer(CategoryWorld, "game_creation.better_town_placement_radius", ApplyNewGame, 5, 5, 25,
		"Better town placement search radius", "How far to search for a better place for a town.").unit("tiles"),
)

// jgrppConstruction holds the construction and landscape settings JGRPP added.
var jgrppConstruction = jgrppAll(
	// Landscape.
	choice(CategoryConstruction, "construction.map_edge_mode", ApplyLive, "0",
		numbered("Default", "Water edges", "Infinite water"),
		"Map edge behaviour", "Whether map edges may be raised above sea level, and how the void outside the map looks. Water edges keeps edges at sea level. Infinite water also shows the area outside the map as water."),
	boolean(CategoryConstruction, "construction.flood_from_edges", ApplyLive, true,
		"Water floods from map edges", "Water floods into edge tiles at sea level from the map edge."),
	boolean(CategoryConstruction, "construction.enable_build_river", ApplyLive, false,
		"Enable building rivers", "Allow building rivers outside of the scenario editor."),
	boolean(CategoryConstruction, "construction.enable_remove_water", ApplyLive, true,
		"Enable removing sea and rivers", "Allow removing sea and rivers outside of the scenario editor."),
	boolean(CategoryConstruction, "construction.chunnel", ApplyLive, false,
		"Allow construction of tunnels under water", "Allow tunnels under bodies of water at sea level. At each end, the gap between the tunnel and the coast tiles must stay within a limit."),
	boolean(CategoryConstruction, "construction.trees_around_snow_line_enabled", ApplyLive, true,
		"Adjusted arctic tree placement", "Adjust tree placement around the sub-arctic snow line: trees thin out above it, are a mix of arctic and temperate just below it, and temperate further below."),
	integer(CategoryConstruction, "construction.trees_around_snow_line_range", ApplyLive, 8, 1, 64,
		"Arctic tree range", "Approximate range of arctic trees around the snow line.").unit("levels"),
	integer(CategoryConstruction, "construction.trees_around_snow_line_dynamic_range", ApplyLive, 75, 0, 100,
		"Seasonal snow line width for arctic trees", "With a snow line that changes with the seasons, how much of its variation is used for tree placement: 0% uses the lower (winter) snow line, 100% the whole range.").unit("%"),
	choice(CategoryConstruction, "construction.tree_growth_rate", ApplyLive, "0",
		numbered("Normal", "Slow", "Very slow", "Extremely slow", "None"),
		"Tree growth speed", "How fast trees grow during the game. This can affect industries that depend on tree growth, such as lumber mills."),

	// Land and objects.
	choice(CategoryConstruction, "construction.purchase_land_permitted", ApplyLive, "2",
		numbered("No", "Yes, 1 tile at a time", "Yes, large areas at a time"),
		"Permit purchasing land", "Whether companies may buy land, and how much at a time."),
	integer(CategoryConstruction, "construction.purchase_land_per_64k_frames", ApplyLive, 1048576, 0, 1073741824,
		"Land purchase rate limit", "Land-purchasing actions refilled per 65,536 game frames. 0 disables."),
	integer(CategoryConstruction, "construction.purchase_land_frame_burst", ApplyLive, 1024, 0, 32768,
		"Land purchase burst limit", "Maximum tiles a company can buy in a single burst.").unit("tiles"),
	boolean(CategoryConstruction, "construction.purchased_land_clear_ground", ApplyLive, true,
		"Use clear ground tile for purchased land", "Show purchased land with the ground of clear tiles (bare ground, grass, coast, snow, desert...)."),
	boolean(CategoryConstruction, "construction.build_object_area_permitted", ApplyLive, true,
		"Permit bulk construction of objects", "Let companies build objects by area instead of one at a time."),
	integer(CategoryConstruction, "construction.no_expire_objects_after", ApplyLive, 0, 0, 5000000,
		"No objects expire after", "Objects that would expire after this year stay available forever. 0 disables.").unit("year"),
	boolean(CategoryConstruction, "construction.ignore_object_intro_dates", ApplyLive, false,
		"Ignore object introduction dates", "Let players build objects before their introduction date. Does not apply to objects built during map generation."),
	boolean(CategoryConstruction, "construction.allow_grf_objects_under_bridges", ApplyLive, false,
		"Allow all NewGRF objects under bridges", "Allow all NewGRF objects under bridges, even where the NewGRF does not. This may cause graphical issues."),
	boolean(CategoryConstruction, "construction.allow_stations_under_bridges", ApplyLive, false,
		"Allow NewGRF rail stations and waypoints under bridges", "Allow NewGRF rail stations and waypoints that do not say whether they may be built under bridges to be built under any bridge. This may cause graphical issues."),
	boolean(CategoryConstruction, "construction.allow_road_stops_under_bridges", ApplyLive, true,
		"Allow road and tram stops under bridges", "Allow road and tram stops under bridges. Drive-through stops need 1 height level of clearance, drive-in bays 2. NewGRF stops may have their own rules."),
	boolean(CategoryConstruction, "construction.allow_docks_under_bridges", ApplyLive, false,
		"Allow docks under bridges", "Allow docks under bridges with at least 2 height levels of clearance. This may cause graphical issues."),
	boolean(CategoryConstruction, "construction.rail_custom_bridge_heads", ApplyLive, true,
		"Enable rail custom bridge heads", "Allow rail bridges to have custom, non-straight flat entry and exit tiles."),
	boolean(CategoryConstruction, "construction.road_custom_bridge_heads", ApplyLive, true,
		"Enable road custom bridge heads", "Allow road bridges to have custom, non-straight flat entry and exit tiles."),
	boolean(CategoryConstruction, "construction.convert_town_road_no_houses", ApplyLive, false,
		"Allow converting town roads to non-house types", "Let players convert town-owned roads to a road type that does not allow houses. Off by default, because it can stop towns from building houses at all and make them shrink."),
	integer(CategoryConstruction, "construction.maximum_signal_evaluations", ApplyLive, 256, 64, 4096,
		"Maximum programmable pre-signal changes at once", "Largest number of programmable pre-signal changes allowed at once."),
)

// jgrppStation holds the station settings JGRPP added.
var jgrppStation = jgrppAll(
	integer(CategoryConstruction, "station.catchment_increase", ApplyLive, 0, 0, 5,
		"Increase station catchment radius", "Increase the catchment radius of stations by this many tiles.").unit("tiles"),
	boolean(CategoryConstruction, "station.cargo_class_rating_wait_time", ApplyLive, false,
		"Station rating tolerance to waiting time depends on cargo class", "Make the effect of the time since the last pickup on a station rating depend on the cargo class: passengers, mail, armoured, refrigerated and express cargo tolerate waiting less, bulk and liquid cargo more."),
	boolean(CategoryConstruction, "station.station_size_rating_cargo_amount", ApplyLive, false,
		"Station cargo capacity and rating tolerance depend on station size", "Let larger stations store more waiting cargo before it is discarded, and tolerate more of it in their rating."),
	boolean(CategoryConstruction, "station.truncate_cargo", ApplyLive, true,
		"Stations can discard cargo", "Stations discard cargo when too much is waiting or ratings are low. Disable to keep all waiting cargo."),
	choice(CategoryConstruction, "station.station_delivery_mode", ApplyLive, "0",
		numbered("Original", "Balanced"),
		"Cargo delivery distribution mode", "How cargo delivered to a station is shared among industries in its catchment area. Original gives it all to the closest industry (measured from the station sign). Balanced shares it equally among all accepting industries."),
)
