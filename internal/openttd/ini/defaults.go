package ini

// Section names, key names, value spellings and limits in this file were checked
// against OpenTTD 15.3 and 16.0 (their own default files and sources).

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// File names OpenTTD uses. private.cfg and secrets.cfg are always looked up next
// to the file given with -c.
const (
	MainConfigName    = "openttd.cfg"
	PrivateConfigName = "private.cfg"
	SecretsConfigName = "secrets.cfg"
)

// Values of ServerConfigParams.ServerGameType (network.server_game_type).
const (
	GameTypeLocal      = "local"
	GameTypePublic     = "public"
	GameTypeInviteOnly = "invite-only"
)

// Values of ServerConfigParams.Landscape (game_creation.landscape).
const (
	LandscapeTemperate = "temperate"
	LandscapeArctic    = "arctic"
	LandscapeTropic    = "tropic"
	LandscapeToyland   = "toyland"
)

// DefaultTownName is the default style of generated town names.
const DefaultTownName = "english"

// Values of ServerConfigParams.Flavor: the OpenTTD build a server runs.
const (
	// FlavorVanilla is the official OpenTTD, the default.
	FlavorVanilla = "vanilla"
	// FlavorJGRPP is JGR's Patch Pack 0.74.0, which accepts bigger maps and more
	// rivers and has its own configuration format version.
	FlavorJGRPP = "jgrpp"
)

// validTownNames are the built-in town name styles accepted by OpenTTD 15.3
// for game_creation.town_name.
var validTownNames = []string{
	"english", "french", "german", "american", "latin", "silly", "swedish",
	"dutch", "finnish", "polish", "slovak", "norwegian", "hungarian",
	"austrian", "romanian", "czech", "swiss", "danish", "turkish", "italian",
	"catalan",
}

const (
	// iniVersion is the configuration format version of OpenTTD 15.0 to 15.3.
	// openttd.cfg must carry it: without it OpenTTD assumes a file from before
	// private.cfg and secrets.cfg existed and ignores both of them. 16.0 writes
	// version 8, but reads 7 the same way, except for the default rail type of
	// the construction toolbar, which a server does not have.
	iniVersion = "7"
	// iniVersionJGRPP is INIFILE_VERSION of JGRPP 0.74.0, which added the "default
	// rail type" migration of OpenTTD's pull request 15585.
	iniVersionJGRPP = "8"

	// OpenTTD silently truncates longer strings (its limits include the NUL).
	maxServerNameBytes = 79
	maxPasswordBytes   = 32

	minClients, maxClients     = 2, 255
	minCompanies, maxCompanies = 1, 15
	minMapBits, maxMapBits     = 6, 12
	// JGRPP allows maps of up to 2^20 tiles per side, as long as the whole map
	// stays within MAX_MAP_TILES_BITS (2^28 tiles, i.e. 256M).
	maxMapBitsJGRPP    = 20
	maxMapTilesBits    = 28
	minYear, maxYear   = 1, 5_000_000
	maxAutosaveMinutes = 1440

	maxTerrainType          = 5
	minCustomTerrainHeight  = 1
	maxCustomTerrainHeight  = 255
	maxVariety              = 5
	maxSmoothness           = 3
	maxAmountOfRivers       = 3
	maxAmountOfRiversJGRPP  = 5
	maxNumberTowns          = 4
	minCustomTownNumber     = 1
	maxCustomTownNumber     = 5000
	maxIndustryDensity      = 6
	minCustomIndustryNumber = 1
	maxCustomIndustryNumber = 64000
	maxSeaLevel             = 4
	minCustomSeaLevel       = 1
	maxCustomSeaLevel       = 90
	maxWaterBorders         = 16

	defaultClients              = 25
	defaultCompanies            = 15
	defaultMapBits              = 9 // 512 tiles
	defaultYear                 = 1950
	defaultAutosave             = "monthly"
	defaultTerrainType          = 1 // Flat
	defaultCustomTerrainHeight  = 30
	defaultVariety              = 0 // None
	defaultSmoothness           = 1 // Smooth
	defaultAmountOfRivers       = 2 // Medium
	defaultNumberTowns          = 2 // Normal
	defaultCustomTownNumber     = 1
	defaultIndustryDensity      = 4 // Normal
	defaultCustomIndustryNumber = 1
	defaultSeaLevel             = 0 // Very low
	defaultCustomSeaLevel       = 1
	defaultWaterBorders         = 15 // All water borders

	// serverClientName is the name the dedicated server itself chats under.
	serverClientName = "Server"
	// bindSection lists the addresses OpenTTD listens on.
	bindSection = "server_bind_addresses"

	mainPerm    os.FileMode = 0o640
	privatePerm os.FileMode = 0o640
	secretsPerm os.FileMode = 0o600
)

// autosavePresets are the names used before OpenTTD 14, with the interval in
// real-time minutes that OpenTTD itself converts each of them to.
var autosavePresets = map[string]int{
	"off":       0,
	"monthly":   10,
	"quarterly": 30,
	"half year": 60,
	"yearly":    120,
}

// secretKeys are the [network] keys that belong in secrets.cfg only. The last
// four exist in JGRPP only.
var secretKeys = []string{
	"server_password",
	"rcon_password",
	"admin_password",
	"client_secret_key",
	"server_invite_code_secret",
	"settings_password",
	"default_company_pass",
	"company_password_storage_token",
	"company_password_storage_secret",
}

// ErrInvalidParams reports server settings OpenTTD would reject or alter.
var ErrInvalidParams = errors.New("invalid server config")

// ServerConfigParams are the settings of a new server. Zero values of optional
// fields select the documented default.
type ServerConfigParams struct {
	ServerName string // required, 1..79 bytes of UTF-8
	GamePort   int    // required, 1..65535
	AdminPort  int    // required, 1..65535, different from GamePort

	AdminPassword  string // required, at most 32 bytes
	ServerPassword string // optional, at most 32 bytes
	RconPassword   string // optional, at most 32 bytes

	// Flavor is the OpenTTD build the server runs: FlavorVanilla (official OpenTTD;
	// "" also selects it and is left as it is) or FlavorJGRPP (JGRPP 0.74.0).
	Flavor string

	ServerGameType string // GameType*, default GameTypeLocal

	MaxClients       int // 2..255, default 25
	MaxCompanies     int // 1..15, default 15
	MinActiveClients int // 0..255, default 0 (never pause)

	// MapX and MapY are the log2 of the map width and height, default 9 (512).
	// Vanilla allows 6..12 each; JGRPP 6..20 each with MapX+MapY at most 28.
	MapX         int
	MapY         int
	Landscape    string // Landscape*, default LandscapeTemperate
	StartingYear int    // 1..5000000, default 1950
	TownName     string // game_creation.town_name, default DefaultTownName ("english")

	// Optional world generation settings. Nil selects OpenTTD's default;
	// pointer fields are used because 0 is a meaningful choice for most of them.
	TerrainType          *int // difficulty.terrain_type, 0..5, default 1 (Flat)
	CustomTerrainType    *int // game_creation.custom_terrain_type, 1..255, default 30
	Variety              *int // game_creation.variety, 0..5, default 0 (None)
	Smoothness           *int // game_creation.tgen_smoothness, 0..3, default 1 (Smooth)
	AmountOfRivers       *int // game_creation.amount_of_rivers, 0..3 (JGRPP: 0..5), default 2 (Medium)
	NumberTowns          *int // difficulty.number_towns, 0..4, default 2 (Normal)
	CustomTownNumber     *int // game_creation.custom_town_number, 1..5000, default 1
	IndustryDensity      *int // difficulty.industry_density, 0..6, default 4 (Normal)
	CustomIndustryNumber *int // game_creation.custom_industry_number, 1..64000, default 1
	SeaLevel             *int // difficulty.quantity_sea_lakes, 0..4, default 0 (Very low)
	CustomSeaLevel       *int // game_creation.custom_sea_level, 1..90, default 1
	WaterBorders         *int // game_creation.water_borders, 0..15 bitmask (NE=1,SE=2,SW=4,NW=8) or 16 (Random), default 15

	// Autosave is the real-time autosave interval: "off", "monthly" (10 min),
	// "quarterly" (30), "half year" (60), "yearly" (120) or a number of minutes
	// from 0 to 1440. Default "monthly".
	Autosave string
}

// ApplyDefaultsAndValidate fills in unset optional fields, trims the server name
// as OpenTTD does, and checks every field. Errors match ErrInvalidParams, name
// all offending fields and never contain a password.
func (p *ServerConfigParams) ApplyDefaultsAndValidate() error {
	p.ServerName = strings.Trim(p.ServerName, whitespace)
	setDefault(&p.ServerGameType, GameTypeLocal)
	setDefault(&p.MaxClients, defaultClients)
	setDefault(&p.MaxCompanies, defaultCompanies)
	setDefault(&p.MapX, defaultMapBits)
	setDefault(&p.MapY, defaultMapBits)
	setDefault(&p.Landscape, LandscapeTemperate)
	setDefault(&p.StartingYear, defaultYear)
	setDefault(&p.TownName, DefaultTownName)
	setDefault(&p.Autosave, defaultAutosave)

	var errs []error
	fail := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(format, args...))
	}
	checkRange := func(name string, v, lo, hi int) {
		if v < lo || v > hi {
			fail("%s must be between %d and %d, got %d", name, lo, hi, v)
		}
	}
	checkString := func(name, v string, maxBytes int) {
		if err := validateText(v); err != nil {
			fail("%s %w", name, err)
		} else if strings.ContainsRune(v, '\t') {
			fail("%s contains a tab", name)
		}
		if len(v) > maxBytes {
			fail("%s must be at most %d bytes", name, maxBytes)
		}
	}
	checkPassword := func(name, v string) {
		checkString(name, v, maxPasswordBytes)
		// OpenTTD treats a lone asterisk as "no password".
		if v == "*" {
			fail(`%s must not be "*"`, name)
		}
	}

	if p.ServerName == "" || !utf8.ValidString(p.ServerName) {
		fail("server name is required and must be valid UTF-8")
	}
	checkString("server name", p.ServerName, maxServerNameBytes)

	checkRange("game port", p.GamePort, 1, 65535)
	checkRange("admin port", p.AdminPort, 1, 65535)
	if p.GamePort == p.AdminPort {
		fail("game port and admin port must differ")
	}

	if p.AdminPassword == "" {
		fail("admin password is required")
	}
	checkPassword("admin password", p.AdminPassword)
	checkPassword("server password", p.ServerPassword)
	checkPassword("rcon password", p.RconPassword)

	jgrpp := p.Flavor == FlavorJGRPP
	if !jgrpp && p.Flavor != "" && p.Flavor != FlavorVanilla {
		fail("flavor must be %s or %s (or empty for %s), got %q", FlavorVanilla, FlavorJGRPP, FlavorVanilla, p.Flavor)
	}
	if !slices.Contains([]string{GameTypeLocal, GameTypePublic, GameTypeInviteOnly}, p.ServerGameType) {
		fail("server game type must be local, public or invite-only, got %q", p.ServerGameType)
	}
	if !slices.Contains([]string{LandscapeTemperate, LandscapeArctic, LandscapeTropic, LandscapeToyland}, p.Landscape) {
		fail("landscape must be temperate, arctic, tropic or toyland, got %q", p.Landscape)
	}
	if !slices.Contains(validTownNames, p.TownName) {
		fail("town name style %q is not a valid built-in OpenTTD town name set", p.TownName)
	}

	checkRange("max clients", p.MaxClients, minClients, maxClients)
	checkRange("max companies", p.MaxCompanies, minCompanies, maxCompanies)
	checkRange("min active clients", p.MinActiveClients, 0, maxClients)
	mapBitsMax, riversMax := maxMapBits, maxAmountOfRivers
	if jgrpp {
		mapBitsMax, riversMax = maxMapBitsJGRPP, maxAmountOfRiversJGRPP
	}
	checkRange("map x", p.MapX, minMapBits, mapBitsMax)
	checkRange("map y", p.MapY, minMapBits, mapBitsMax)
	if jgrpp && p.MapX+p.MapY > maxMapTilesBits {
		fail("map x + map y must be at most %d (a map of 2^%d tiles), got %d + %d", maxMapTilesBits, maxMapTilesBits, p.MapX, p.MapY)
	}
	checkRange("starting year", p.StartingYear, minYear, maxYear)
	checkOptRange := func(name string, v *int, lo, hi int) {
		if v != nil {
			checkRange(name, *v, lo, hi)
		}
	}
	checkOptRange("terrain type", p.TerrainType, 0, maxTerrainType)
	checkOptRange("custom terrain height", p.CustomTerrainType, minCustomTerrainHeight, maxCustomTerrainHeight)
	checkOptRange("variety distribution", p.Variety, 0, maxVariety)
	checkOptRange("smoothness", p.Smoothness, 0, maxSmoothness)
	checkOptRange("amount of rivers", p.AmountOfRivers, 0, riversMax)
	checkOptRange("number of towns", p.NumberTowns, 0, maxNumberTowns)
	checkOptRange("custom town number", p.CustomTownNumber, minCustomTownNumber, maxCustomTownNumber)
	checkOptRange("industry density", p.IndustryDensity, 0, maxIndustryDensity)
	checkOptRange("custom industry number", p.CustomIndustryNumber, minCustomIndustryNumber, maxCustomIndustryNumber)
	checkOptRange("sea level", p.SeaLevel, 0, maxSeaLevel)
	checkOptRange("custom sea level", p.CustomSeaLevel, minCustomSeaLevel, maxCustomSeaLevel)
	checkOptRange("water borders", p.WaterBorders, 0, maxWaterBorders)

	if _, err := autosaveMinutes(p.Autosave); err != nil {
		errs = append(errs, err)
	}

	if len(errs) > 0 {
		return fmt.Errorf("%w: %w", ErrInvalidParams, errors.Join(errs...))
	}
	return nil
}

func setDefault[T comparable](field *T, value T) {
	var zero T
	if *field == zero {
		*field = value
	}
}

func autosaveMinutes(autosave string) (int, error) {
	if minutes, ok := autosavePresets[autosave]; ok {
		return minutes, nil
	}
	minutes, err := strconv.Atoi(autosave)
	if err != nil || minutes < 0 || minutes > maxAutosaveMinutes {
		return 0, fmt.Errorf("autosave must be off, monthly, quarterly, half year, yearly or 0..%d minutes, got %q", maxAutosaveMinutes, autosave)
	}
	return minutes, nil
}

// ServerConfigs is the set of files that configures one OpenTTD server.
type ServerConfigs struct {
	Main    *File // openttd.cfg: game and network settings, no secrets
	Private *File // private.cfg: server name and bind addresses
	Secrets *File // secrets.cfg: passwords
}

type entry struct{ section, key, value string }

func build(entries []entry) (*File, error) {
	f := New()
	for _, e := range entries {
		if err := f.Set(e.section, e.key, e.value); err != nil {
			return nil, err
		}
	}
	return f, nil
}

// GenerateServerConfigs validates params and builds the configuration of a new
// server. Settings that are not listed keep OpenTTD's defaults. Passwords only
// ever go into Secrets.
//
// The game, query and admin listeners all share the bind addresses; OpenTTD
// cannot bind the admin port to loopback on its own. Keep the admin port
// unpublished (outside the container's exposed ports).
func GenerateServerConfigs(params ServerConfigParams) (*ServerConfigs, error) {
	if err := params.ApplyDefaultsAndValidate(); err != nil {
		return nil, err
	}
	autosave, err := autosaveMinutes(params.Autosave)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidParams, err)
	}
	itoa := strconv.Itoa
	version := iniVersion
	if params.Flavor == FlavorJGRPP {
		version = iniVersionJGRPP
	}

	optInt := func(v *int, def int) int {
		if v != nil {
			return *v
		}
		return def
	}

	mainEntries := []entry{
		{"gui", "autosave_interval", itoa(autosave)},
		{"network", "server_port", itoa(params.GamePort)},
		{"network", "server_admin_port", itoa(params.AdminPort)},
		{"network", "server_admin_chat", "true"},
		{"network", "allow_insecure_admin_login", "false"},
		{"network", "server_game_type", params.ServerGameType},
		{"network", "max_clients", itoa(params.MaxClients)},
		{"network", "max_companies", itoa(params.MaxCompanies)},
		{"network", "min_active_clients", itoa(params.MinActiveClients)},
		{"difficulty", "terrain_type", itoa(optInt(params.TerrainType, defaultTerrainType))},
		{"difficulty", "number_towns", itoa(optInt(params.NumberTowns, defaultNumberTowns))},
		{"difficulty", "industry_density", itoa(optInt(params.IndustryDensity, defaultIndustryDensity))},
		{"difficulty", "quantity_sea_lakes", itoa(optInt(params.SeaLevel, defaultSeaLevel))},
		{"game_creation", "landscape", params.Landscape},
		{"game_creation", "starting_year", itoa(params.StartingYear)},
		{"game_creation", "town_name", params.TownName},
		{"game_creation", "map_x", itoa(params.MapX)},
		{"game_creation", "map_y", itoa(params.MapY)},
		{"game_creation", "variety", itoa(optInt(params.Variety, defaultVariety))},
		{"game_creation", "tgen_smoothness", itoa(optInt(params.Smoothness, defaultSmoothness))},
		{"game_creation", "amount_of_rivers", itoa(optInt(params.AmountOfRivers, defaultAmountOfRivers))},
		{"construction", "freeform_edges", "true"},
		{"game_creation", "water_borders", itoa(optInt(params.WaterBorders, defaultWaterBorders))},
	}
	if params.CustomTerrainType != nil {
		mainEntries = append(mainEntries, entry{"game_creation", "custom_terrain_type", itoa(*params.CustomTerrainType)})
	}
	if params.CustomTownNumber != nil {
		mainEntries = append(mainEntries, entry{"game_creation", "custom_town_number", itoa(*params.CustomTownNumber)})
	}
	if params.CustomIndustryNumber != nil {
		mainEntries = append(mainEntries, entry{"game_creation", "custom_industry_number", itoa(*params.CustomIndustryNumber)})
	}
	if params.CustomSeaLevel != nil {
		mainEntries = append(mainEntries, entry{"game_creation", "custom_sea_level", itoa(*params.CustomSeaLevel)})
	}
	mainEntries = append(mainEntries, entry{"version", "ini_version", version})

	mainCfg, err := build(mainEntries)
	if err != nil {
		return nil, fmt.Errorf("build %s: %w", MainConfigName, err)
	}

	private, err := build([]entry{
		{"network", "client_name", serverClientName},
		{"network", "server_name", Quote(params.ServerName)},
		{"version", "ini_version", version},
	})
	if err != nil {
		return nil, fmt.Errorf("build %s: %w", PrivateConfigName, err)
	}
	if _, err := ApplyBindAddresses(private); err != nil {
		return nil, fmt.Errorf("build %s: %w", PrivateConfigName, err)
	}

	secrets, err := build([]entry{
		{"network", "server_password", Quote(params.ServerPassword)},
		{"network", "rcon_password", Quote(params.RconPassword)},
		{"network", "admin_password", Quote(params.AdminPassword)},
		{"version", "ini_version", version},
	})
	if err != nil {
		return nil, fmt.Errorf("build %s: %w", SecretsConfigName, err)
	}

	return &ServerConfigs{Main: mainCfg, Private: private, Secrets: secrets}, nil
}

// BindAddresses returns the [server_bind_addresses] of every managed server:
// all IPv4 and all IPv6 interfaces. OpenTTD opens its game (TCP and UDP) and
// admin sockets on each of them, makes the IPv6 ones IPv6-only so both can
// coexist, and keeps running on the others if one cannot be opened (a host
// without IPv6).
func BindAddresses() []string {
	return []string{"0.0.0.0", "::"}
}

// ApplyBindAddresses sets [server_bind_addresses] of a private.cfg to
// BindAddresses and reports whether that changed anything.
func ApplyBindAddresses(private *File) (bool, error) {
	if private == nil {
		return false, errors.New("apply bind addresses: no private.cfg")
	}
	want := BindAddresses()
	if private.HasSection(bindSection) && slices.Equal(private.RawLines(bindSection), want) {
		return false, nil
	}
	if err := private.SetRawLines(bindSection, want); err != nil {
		return false, fmt.Errorf("apply bind addresses: %w", err)
	}
	return true, nil
}

// WriteServerConfigs writes openttd.cfg, private.cfg (both 0640) and
// secrets.cfg (0600) into serverDir, each atomically. openttd.cfg is written
// last. All three files are replaced: to change an existing server, load its
// files, edit them and write them back, so that other settings survive.
//
// It refuses to write secrets into openttd.cfg or private.cfg, and an
// openttd.cfg without [version] ini_version, which would make OpenTTD ignore the
// other two files.
func WriteServerConfigs(serverDir string, configs *ServerConfigs) error {
	if serverDir == "" {
		return errors.New("write server configs: server directory is empty")
	}
	if configs == nil || configs.Main == nil || configs.Private == nil || configs.Secrets == nil {
		return errors.New("write server configs: incomplete set of configs")
	}

	version, _ := configs.Main.Get("version", "ini_version")
	if n, err := strconv.Atoi(Unquote(version)); err != nil || n < 1 {
		return fmt.Errorf("write server configs: %s lacks a valid [version] ini_version", MainConfigName)
	}

	files := []struct {
		name string
		file *File
		perm os.FileMode
	}{
		{SecretsConfigName, configs.Secrets, secretsPerm},
		{PrivateConfigName, configs.Private, privatePerm},
		{MainConfigName, configs.Main, mainPerm},
	}

	// Check everything before touching the disk.
	for _, c := range files[1:] {
		for _, key := range secretKeys {
			if v, ok := c.file.Get("network", key); ok && Unquote(v) != "" {
				return fmt.Errorf("write server configs: %s must not contain network.%s", c.name, key)
			}
		}
	}

	for _, c := range files {
		if err := c.file.WriteFile(filepath.Join(serverDir, c.name), c.perm); err != nil {
			return fmt.Errorf("write server configs: %w", err)
		}
	}
	return nil
}

// GenerateSecretPassword returns a random password made of byteLen bytes from
// crypto/rand, in unpadded URL-safe base64. byteLen must be between 12 and 24;
// 24 bytes give the 32 characters that are the most OpenTTD accepts.
func GenerateSecretPassword(byteLen int) (string, error) {
	const minBytes, maxBytes = 12, maxPasswordBytes / 4 * 3
	if byteLen < minBytes || byteLen > maxBytes {
		return "", fmt.Errorf("generate password: length must be between %d and %d bytes, got %d", minBytes, maxBytes, byteLen)
	}
	buf := make([]byte, byteLen)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
