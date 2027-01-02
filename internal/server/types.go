// Package server is the domain orchestrator of the manager: it persists the
// managed OpenTTD servers, owns their directories and supervises their
// processes and admin port sessions.
//
// All live state changes are published on the event bus. The payload (Data) of
// each event type is:
//
//	server.created          ServerView
//	server.deleted          DeletedData
//	server.state_changed    RuntimeState
//	server.log              process.LogEntry (process output and system notes)
//	server.console          process.LogEntry (admin console, commands, rcon)
//	server.date_changed     DateData
//	server.players_updated  PlayersData
//	server.metrics          process.Metrics
//	server.config_changed   ServerView
//	server.saves_changed    SavesChangedData
//	server.companies_updated CompaniesData
//	server.economy_recorded stats.EconomyUpdate
//	server.build_activity   struct{} (Manager.GetBuildActivity has news)
//	server.chat             ChatMessage
//	server.activity         activity.Entry
//	server.bans_changed     BansChangedData
//	server.backups_changed  BackupsChangedData
//	newgrfs.changed         NewGRFsChangedData (no server ID)
//	versions.changed        VersionsChangedData (no server ID)
//
// Log entry and chat message IDs increase per server (not across manager
// restarts), so a client can merge the histories returned by Manager.Logs and
// Manager.ChatHistory with live events.
package server

import (
	"errors"
	"fmt"
	"log/slog"
	"time"

	"openttd-server-manager/internal/process"
)

// State is the lifecycle state of a server.
type State string

// Lifecycle states.
const (
	StateStopped  State = "stopped"
	StateStarting State = "starting"
	StateRunning  State = "running"
	StateStopping State = "stopping"
	StateCrashed  State = "crashed"
)

// active reports whether the state belongs to a server with a live process.
func (s State) active() bool {
	return s == StateStarting || s == StateRunning || s == StateStopping
}

// Errors returned by Manager. Test for them with errors.Is.
var (
	ErrNotFound         = errors.New("server not found")
	ErrInvalidInput     = errors.New("invalid input")
	ErrConflict         = errors.New("conflict")
	ErrNoPortsAvailable = errors.New("no ports available")
	ErrNotRunning       = errors.New("server is not running")
	ErrAdminUnavailable = errors.New("admin connection unavailable")
	ErrForbidden        = errors.New("forbidden")
	ErrTooLarge         = errors.New("too large")
	// ErrUpstream reports an external service that refused or failed, such as
	// the GitHub API when its rate limit is used up.
	ErrUpstream = errors.New("upstream service error")
)

// errShuttingDown is returned for new work once Shutdown has begun.
var errShuttingDown = fmt.Errorf("%w: manager is shutting down", ErrConflict)

// Player is a client connected to a running server.
type Player struct {
	ClientID  uint32 `json:"clientId"`
	Name      string `json:"name"`
	CompanyID uint8  `json:"companyId"` // zero based; 254 joining, 255 spectator
	JoinDate  string `json:"joinDate"`  // game date, YYYY-MM-DD; may be empty
	Hostname  string `json:"hostname"`  // network address; may be empty
}

// ConfigSummary is the non-secret part of a server's configuration.
type ConfigSummary struct {
	ServerGameType   string `json:"serverGameType"`
	MaxClients       int    `json:"maxClients"`
	MaxCompanies     int    `json:"maxCompanies"`
	MinActiveClients int    `json:"minActiveClients"`
	MapX             int    `json:"mapX"` // log2 of the width, 9 = 512
	MapY             int    `json:"mapY"` // log2 of the height
	Landscape        string `json:"landscape"`
	StartingYear     int    `json:"startingYear"`
	TownName         string `json:"townName"`
	// Autosave is "off", "monthly", "quarterly", "half year", "yearly" or a
	// number of minutes.
	Autosave          string `json:"autosave"`
	HasServerPassword bool   `json:"hasServerPassword"`
	HasRconPassword   bool   `json:"hasRconPassword"`
	// Wallclock is set when the game counts time in minutes instead of calendar
	// days (economy.timekeeping_units = 1): economy dates then use years of 360
	// days, and the calendar may stand still.
	Wallclock bool `json:"wallclock,omitempty"`
	// CalendarYearMinutes is how long a calendar year takes in a Wallclock game,
	// 0 if the calendar stands still. A year of the economy takes 12 minutes.
	CalendarYearMinutes int `json:"calendarYearMinutes,omitempty"`
}

// RuntimeState is the live state of a server. Fields other than State,
// ExitCode, LastError, Players, Companies and PendingRestart are zero or empty
// while no process is running.
type RuntimeState struct {
	State          State `json:"state"`
	AdminConnected bool  `json:"adminConnected"`
	// Paused is set while the game clock is stopped: by an administrator, or by
	// OpenTTD itself (min_active_clients, pause_on_join).
	Paused         bool            `json:"paused"`
	PID            int             `json:"pid"`
	StartedAt      *time.Time      `json:"startedAt"`
	ExitCode       *int            `json:"exitCode"` // of the last exit; -1: killed by a signal
	LastError      string          `json:"lastError"`
	GameDate       string          `json:"gameDate"` // YYYY-MM-DD
	OpenTTDVersion string          `json:"openttdVersion"`
	MapWidth       uint32          `json:"mapWidth"` // in tiles
	MapHeight      uint32          `json:"mapHeight"`
	Landscape      string          `json:"landscape"`
	PlayerCount    int             `json:"playerCount"`
	Players        []Player        `json:"players"`   // never nil, sorted by client ID
	Companies      []Company       `json:"companies"` // never nil, sorted by ID
	Metrics        process.Metrics `json:"metrics"`
	// PendingRestart lists what was changed while the process was active and
	// needs a restart or a new game to take effect: setting IDs, and
	// "raw:openttd.cfg" or "raw:private.cfg". Never nil, sorted.
	PendingRestart []string `json:"pendingRestart"`
}

// ServerView is the public representation of a server.
type ServerView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	GamePort    int    `json:"gamePort"`
	AutoRestart bool   `json:"autoRestart"`
	AutoStart   bool   `json:"autoStart"`
	// StartupSave is the savegame loaded on start, as a saves.SaveFile path;
	// empty generates a new map.
	StartupSave string `json:"startupSave"`
	// LoadLatestAutosave loads the newest autosave on start, falling back to
	// StartupSave while there is none.
	LoadLatestAutosave bool `json:"loadLatestAutosave"`
	// OpenTTDVersion is the downloaded release the server runs; empty selects
	// the default binary of the manager. RuntimeState.OpenTTDVersion is what the
	// running process reports.
	OpenTTDVersion string `json:"openttdVersion"`
	// EffectiveVersion is the release of the next start, which decides the
	// settings of the server: OpenTTDVersion, or the version of the default
	// binary if that is empty. It is empty if the default binary did not tell.
	EffectiveVersion string `json:"effectiveVersion"`
	// Flavor is the variant of OpenTTD of EffectiveVersion: "vanilla" or "jgrpp".
	Flavor string `json:"flavor"`
	// PublicStatus tells whether GET /api/v1/public/servers/{id} answers without
	// a login; PublicHost is the hostname or IP shown in invites (may be empty).
	PublicStatus bool   `json:"publicStatus"`
	PublicHost   string `json:"publicHost"`
	// AdminAccess tells whether the admin port of the server is meant for other
	// tools too, such as a metrics exporter: Manager.GetAdminAccess then tells
	// its password. AdminPort is only set if so; the admin port of every other
	// server stays internal.
	AdminAccess bool          `json:"adminAccess"`
	AdminPort   int           `json:"adminPort,omitempty"`
	CreatedAt   time.Time     `json:"createdAt"`
	UpdatedAt   time.Time     `json:"updatedAt"`
	Config      ConfigSummary `json:"config"`
	Runtime     RuntimeState  `json:"runtime"`
}

// CreateRequest describes a new server. Zero values of optional fields select
// the defaults of ini.ServerConfigParams.
type CreateRequest struct {
	Name                 string `json:"name"`
	Description          string `json:"description"`
	GamePort             int    `json:"gamePort"` // 0 assigns a free port of the range
	AutoRestart          bool   `json:"autoRestart"`
	AutoStart            bool   `json:"autoStart"`
	LoadLatestAutosave   *bool  `json:"loadLatestAutosave"` // nil defaults to true
	ServerPassword       string `json:"serverPassword"`
	RconPassword         string `json:"rconPassword"`
	ServerGameType       string `json:"serverGameType"`
	MaxClients           int    `json:"maxClients"`
	MaxCompanies         int    `json:"maxCompanies"`
	MinActiveClients     int    `json:"minActiveClients"`
	MapX                 int    `json:"mapX"`
	MapY                 int    `json:"mapY"`
	Landscape            string `json:"landscape"`
	StartingYear         int    `json:"startingYear"`
	TownName             string `json:"townName"`
	TerrainType          *int   `json:"terrainType"`
	CustomTerrainType    *int   `json:"customTerrainType"`
	Variety              *int   `json:"variety"`
	Smoothness           *int   `json:"smoothness"`
	AmountOfRivers       *int   `json:"amountOfRivers"`
	NumberTowns          *int   `json:"numberTowns"`
	CustomTownNumber     *int   `json:"customTownNumber"`
	IndustryDensity      *int   `json:"industryDensity"`
	CustomIndustryNumber *int   `json:"customIndustryNumber"`
	SeaLevel             *int   `json:"seaLevel"`
	CustomSeaLevel       *int   `json:"customSeaLevel"`
	WaterBorders         *int   `json:"waterBorders"`
	Autosave             string `json:"autosave"`
	OpenTTDVersion       string `json:"openttdVersion"` // empty: the default binary
	// Settings holds optional initial values for any editable catalog setting,
	// applied on top of the generated configs before the server is written.
	Settings map[string]any `json:"settings,omitempty"`
}

// LogValue implements slog.LogValuer and keeps the passwords out of logs.
func (r CreateRequest) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("name", r.Name),
		slog.Int("gamePort", r.GamePort),
		slog.Bool("autoRestart", r.AutoRestart),
		slog.Bool("autoStart", r.AutoStart),
		slog.Bool("hasServerPassword", r.ServerPassword != ""),
		slog.Bool("hasRconPassword", r.RconPassword != ""),
	)
}

// DeletedData is the payload of "server.deleted".
type DeletedData struct {
	ID string `json:"id"`
}

// DateData is the payload of "server.date_changed".
type DateData struct {
	GameDate string `json:"gameDate"`
}

// PlayersData is the payload of "server.players_updated".
type PlayersData struct {
	PlayerCount int      `json:"playerCount"`
	Players     []Player `json:"players"`
}
