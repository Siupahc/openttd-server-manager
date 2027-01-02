package server

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/backup"
	"openttd-server-manager/internal/config"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/newgrf"
	"openttd-server-manager/internal/openttd/admin"
	"openttd-server-manager/internal/openttd/ini"
	"openttd-server-manager/internal/openttd/settings"
	"openttd-server-manager/internal/openttd/versions"
	"openttd-server-manager/internal/process"
	"openttd-server-manager/internal/saves"
	"openttd-server-manager/internal/stats"
)

// Values of process.LogEntry.Source and Origin written by the manager. Process
// output uses process.StreamStdout and process.StreamStderr as source.
const (
	SourceConsole = "console" // admin port console; Origin is OpenTTD's
	SourceCommand = "command" // echo of a command sent with RunCommand
	SourceRcon    = "rcon"    // output of such a command
	SourceSystem  = "system"  // notes of the manager

	originProcess = "process"
	originUser    = "user"
	originRcon    = "rcon"
)

const (
	maxDescriptionBytes = 1000
	// adminEventBuffer absorbs console bursts, e.g. during map generation.
	adminEventBuffer = 4096
)

// AdminClient is the part of *admin.Client the manager uses.
type AdminClient interface {
	Welcome() admin.WelcomeInfo
	Events() <-chan admin.Event
	Subscribe(ctx context.Context, typ admin.UpdateType, freq admin.UpdateFrequency) error
	Poll(ctx context.Context, typ admin.UpdateType, extra uint32) error
	Ping(ctx context.Context, payload uint32) error
	Rcon(ctx context.Context, command string) ([]admin.RconLine, error)
	SendChat(ctx context.Context, action admin.NetworkAction, destType admin.DestType, dest uint32, message string) error
	Close() error
}

// AdminDialer opens an admin port session.
type AdminDialer func(ctx context.Context, cfg admin.Config) (AdminClient, error)

func dialAdmin(ctx context.Context, cfg admin.Config) (AdminClient, error) {
	client, err := admin.Connect(ctx, cfg)
	if err != nil {
		return nil, err // not a typed nil inside the interface
	}
	return client, nil
}

// Timing tunes the supervision. Zero fields select the defaults.
type Timing struct {
	// The admin port is dialled every AdminRetryInterval (200ms) during the
	// first AdminConnectWindow (15s) after a start, and every AdminSlowRetry
	// (2s) afterwards, for as long as the process lives: generating a large
	// map takes a while.
	AdminRetryInterval time.Duration
	AdminConnectWindow time.Duration
	AdminSlowRetry     time.Duration
	// ReconnectBackoff paces reconnects after a lost session (500ms to 10s);
	// the last value repeats.
	ReconnectBackoff []time.Duration

	// RestartBackoff delays automatic restarts (2s, 5s, 15s, 30s); the last
	// value repeats. After MaxRestarts (5) restarts of crashes within
	// CrashWindow (10m) the server stays crashed.
	RestartBackoff []time.Duration
	MaxRestarts    int
	CrashWindow    time.Duration

	// QuitTimeout (5s) is how long each polite way of quitting (rcon, then
	// stdin) gets, StopGrace (10s) how long SIGTERM gets before the kill, and
	// DrainTimeout (2s) how long admin events still in flight get after exit.
	QuitTimeout  time.Duration
	StopGrace    time.Duration
	DrainTimeout time.Duration

	// CommandTimeout (10s) bounds RunCommand, ShutdownTimeout (30s) bounds
	// Shutdown when its context has no deadline.
	CommandTimeout  time.Duration
	ShutdownTimeout time.Duration

	MetricsInterval time.Duration // 5s
	// StatsInterval (5s) is how long statistics are collected before they are
	// written and announced.
	StatsInterval time.Duration

	// SaveTimeout (60s) bounds the wait for OpenTTD to finish writing a
	// savegame in the background; the large maps of JGRPP take their time. A
	// savegame whose format has no recognisable end counts as written once it
	// stopped changing for SaveSettle (500ms). SaveOnStopTimeout (30s) bounds the
	// automatic save taken before quitting.
	SaveTimeout       time.Duration
	SaveSettle        time.Duration
	SaveOnStopTimeout time.Duration
}

func (t Timing) withDefaults() Timing {
	def := func(v *time.Duration, d time.Duration) {
		if *v <= 0 {
			*v = d
		}
	}
	def(&t.AdminRetryInterval, 200*time.Millisecond)
	def(&t.AdminConnectWindow, 15*time.Second)
	def(&t.AdminSlowRetry, 2*time.Second)
	def(&t.CrashWindow, 10*time.Minute)
	def(&t.QuitTimeout, 5*time.Second)
	def(&t.StopGrace, 10*time.Second)
	def(&t.DrainTimeout, 2*time.Second)
	def(&t.CommandTimeout, 10*time.Second)
	def(&t.ShutdownTimeout, 30*time.Second)
	def(&t.MetricsInterval, process.DefaultMetricsInterval)
	def(&t.StatsInterval, stats.DefaultFlushInterval)
	def(&t.SaveTimeout, 60*time.Second)
	def(&t.SaveSettle, 500*time.Millisecond)
	def(&t.SaveOnStopTimeout, 30*time.Second)
	if len(t.ReconnectBackoff) == 0 {
		t.ReconnectBackoff = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second}
	}
	if len(t.RestartBackoff) == 0 {
		t.RestartBackoff = []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second}
	}
	if t.MaxRestarts <= 0 {
		t.MaxRestarts = 5
	}
	return t
}

// Options configures a Manager. Config, DB (migrated) and Bus are required.
type Options struct {
	Config config.Config
	DB     *sql.DB
	Bus    *events.Bus
	Logger *slog.Logger // default slog.Default()

	// LogCapacity is the number of log entries kept per server
	// (default process.DefaultRingCapacity).
	LogCapacity int
	Timing      Timing
	AdminDialer AdminDialer // default admin.Connect
	// Activity receives the activity log; nil records nothing.
	Activity *activity.Store
	// NewGRFs is the NewGRF library and Backups the backup store. Without them
	// the operations that need them fail.
	NewGRFs *newgrf.Store
	Backups *backup.Store
	// Versions manages the downloaded OpenTTD releases servers can be pinned
	// to. Without it no version can be pinned.
	Versions *versions.Manager
	// DefaultVersion is the version the default binary (Config.OpenTTDBin)
	// reports, as probed by the caller; empty if unknown. It decides the flavor
	// and the settings of the servers that are not pinned to a version, which are
	// those of the newest vanilla release if empty.
	DefaultVersion string
	// MaxSaveUploadBytes is the largest savegame that can be uploaded to a
	// server; zero or less selects saves.DefaultMaxUploadBytes.
	MaxSaveUploadBytes int64
}

// Manager owns the managed servers. All methods are safe for concurrent use.
type Manager struct {
	bus         *events.Bus
	logger      *slog.Logger
	store       store
	serversDir  string // absolute
	binary      string
	games       portRange
	admins      portRange
	timing      Timing
	logCapacity int
	dial        AdminDialer
	activity    *activity.Store   // may be nil
	newgrfs     *newgrf.Store     // may be nil
	backups     *backup.Store     // may be nil
	versions    *versions.Manager // may be nil
	stats       *stats.Recorder
	// defaultVersion is the version of the default binary; empty if unknown.
	defaultVersion string
	maxSaveUpload  int64

	// versionMu keeps servers from being pinned to a version (read lock) while
	// it is checked and removed. It is taken before the locks of instances.
	versionMu sync.RWMutex

	// grfMu keeps servers from taking up NewGRFs (read lock) while a library
	// file is checked and removed. It is taken before the locks of instances.
	grfMu sync.RWMutex

	ctx    context.Context // parent of all background work
	cancel context.CancelFunc
	wg     sync.WaitGroup

	createMu sync.Mutex // serialises port allocation and insertion

	mu      sync.RWMutex // guards servers and closing
	servers map[string]*instance
	closing bool
}

// NewManager creates a manager. Call LoadExisting to load the persisted
// servers, StartAutoStartServers to launch them and Shutdown before closing the
// bus and the database.
func NewManager(opts Options) (*Manager, error) {
	if opts.DB == nil {
		return nil, errors.New("new server manager: nil database")
	}
	if opts.Bus == nil {
		return nil, errors.New("new server manager: nil event bus")
	}
	if err := opts.Config.Validate(); err != nil {
		return nil, fmt.Errorf("new server manager: %w", err)
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.AdminDialer == nil {
		opts.AdminDialer = dialAdmin
	}
	// The processes run inside their server directory, so relative paths from
	// the configuration have to be resolved first.
	serversDir, err := filepath.Abs(opts.Config.ServersDir())
	if err != nil {
		return nil, fmt.Errorf("new server manager: resolve servers directory: %w", err)
	}
	binary := opts.Config.OpenTTDBin
	if strings.ContainsRune(filepath.ToSlash(binary), '/') {
		if binary, err = filepath.Abs(binary); err != nil {
			return nil, fmt.Errorf("new server manager: resolve OpenTTD binary: %w", err)
		}
	}

	logger := opts.Logger.With("component", "server-manager")
	timing := opts.Timing.withDefaults()
	recorder, err := stats.NewRecorder(opts.DB, stats.Options{
		FlushInterval: timing.StatsInterval,
		Logger:        logger,
		OnEconomy: func(id string, update stats.EconomyUpdate) {
			opts.Bus.Publish(events.Event{Type: events.TypeServerEconomyRecorded, ServerID: id, Data: update})
		},
		OnCommands: func(id string) {
			opts.Bus.Publish(events.Event{Type: events.TypeServerBuildActivity, ServerID: id, Data: struct{}{}})
		},
	})
	if err != nil {
		return nil, fmt.Errorf("new server manager: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{
		bus:            opts.Bus,
		logger:         logger,
		store:          store{db: opts.DB},
		serversDir:     serversDir,
		binary:         binary,
		games:          portRange{opts.Config.PortRangeStart, opts.Config.PortRangeEnd},
		admins:         adminPorts(opts.Config),
		timing:         timing,
		stats:          recorder,
		logCapacity:    opts.LogCapacity,
		dial:           opts.AdminDialer,
		activity:       opts.Activity,
		newgrfs:        opts.NewGRFs,
		backups:        opts.Backups,
		versions:       opts.Versions,
		defaultVersion: opts.DefaultVersion,
		maxSaveUpload:  opts.MaxSaveUploadBytes,
		ctx:            ctx,
		cancel:         cancel,
		servers:        make(map[string]*instance),
	}, nil
}

func adminPorts(cfg config.Config) portRange {
	start, end := cfg.AdminPortRange()
	return portRange{start, end}
}

func (m *Manager) isClosing() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.closing
}

// goBackground runs f in a goroutine Shutdown waits for, unless it has begun.
func (m *Manager) goBackground(f func()) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.closing {
		m.wg.Go(f)
	}
}

func (m *Manager) lookup(id string) (*instance, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	i, ok := m.servers[id]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	return i, nil
}

// acquire looks a server up and takes its lifecycle lock; call the returned
// function to release it.
func (m *Manager) acquire(id string) (*instance, func(), error) {
	i, err := m.lookup(id)
	if err != nil {
		return nil, nil, err
	}
	i.op.Lock()
	i.mu.Lock()
	deleted := i.deleted
	i.mu.Unlock()
	if deleted {
		i.op.Unlock()
		return nil, nil, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	return i, i.op.Unlock, nil
}

func (m *Manager) instances() []*instance {
	m.mu.RLock()
	defer m.mu.RUnlock()
	all := make([]*instance, 0, len(m.servers))
	for _, i := range m.servers {
		all = append(all, i)
	}
	return all
}

func (m *Manager) newInstance(rec record, dir string, summary ConfigSummary) (*instance, error) {
	store, err := saves.NewStore(dir, m.maxSaveUpload)
	if err != nil {
		return nil, fmt.Errorf("server %s: %w", rec.ID, err)
	}
	return &instance{
		saves:          store,
		id:             rec.ID,
		dir:            dir,
		adminPort:      rec.AdminPort,
		defaultVersion: m.defaultVersion,
		logs:           process.NewRingBuffer(m.logCapacity),
		rec:            rec,
		config:         summary,
		state:          StateStopped,
	}, nil
}

// List returns all servers, oldest first. It is never nil.
func (m *Manager) List() []ServerView {
	all := m.instances()
	views := make([]ServerView, 0, len(all))
	for _, i := range all {
		views = append(views, i.view())
	}
	slices.SortFunc(views, func(a, b ServerView) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return views
}

// Get returns one server.
func (m *Manager) Get(id string) (ServerView, error) {
	i, err := m.lookup(id)
	if err != nil {
		return ServerView{}, err
	}
	return i.view(), nil
}

// ServerName returns the name of a server, empty if there is no such server.
func (m *Manager) ServerName(id string) string {
	i, err := m.lookup(id)
	if err != nil {
		return ""
	}
	return i.record().Name
}

// Logs returns the buffered terminal history of a server, oldest first.
func (m *Manager) Logs(id string) ([]process.LogEntry, error) {
	i, err := m.lookup(id)
	if err != nil {
		return nil, err
	}
	return i.logs.Entries(), nil
}

// GetSnapshot returns {"servers": []ServerView}; it implements
// ws.SnapshotProvider.
func (m *Manager) GetSnapshot(ctx context.Context) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("server snapshot: %w", err)
	}
	return map[string]any{"servers": m.List()}, nil
}

// createDedicatedSettings are the catalog IDs that already have dedicated
// top-level fields on CreateRequest and must not also be passed in Settings.
var createDedicatedSettings = map[string]string{
	"network.server_name":                  "name",
	"network.server_password":              "serverPassword",
	"network.rcon_password":                "rconPassword",
	"network.server_game_type":             "serverGameType",
	"network.max_clients":                  "maxClients",
	"network.max_companies":                "maxCompanies",
	"network.min_active_clients":           "minActiveClients",
	"gui.autosave_interval":                "autosave",
	"game_creation.landscape":              "landscape",
	"game_creation.map_x":                  "mapX",
	"game_creation.map_y":                  "mapY",
	"game_creation.starting_year":          "startingYear",
	"game_creation.town_name":              "townName",
	"difficulty.terrain_type":              "terrainType",
	"game_creation.custom_terrain_type":    "customTerrainType",
	"game_creation.variety":                "variety",
	"game_creation.tgen_smoothness":        "smoothness",
	"game_creation.amount_of_rivers":       "amountOfRivers",
	"difficulty.number_towns":              "numberTowns",
	"game_creation.custom_town_number":     "customTownNumber",
	"difficulty.industry_density":          "industryDensity",
	"game_creation.custom_industry_number": "customIndustryNumber",
	"difficulty.quantity_sea_lakes":        "seaLevel",
	"game_creation.custom_sea_level":       "customSeaLevel",
	"game_creation.water_borders":          "waterBorders",
}

func validateCreate(req *CreateRequest) error {
	req.Name = strings.TrimSpace(req.Name)
	req.Description = strings.TrimSpace(req.Description)
	if req.Name == "" {
		return fmt.Errorf("%w: server name is required", ErrInvalidInput)
	}
	if len(req.Description) > maxDescriptionBytes || !utf8.ValidString(req.Description) {
		return fmt.Errorf("%w: description must be valid UTF-8 of at most %d bytes", ErrInvalidInput, maxDescriptionBytes)
	}
	for id := range req.Settings {
		if field, dedicated := createDedicatedSettings[id]; dedicated {
			return fmt.Errorf("%w: setting %q must be set via the dedicated %q field", ErrInvalidInput, id, field)
		}
	}
	return nil
}

// Create allocates ports, writes the configuration of a new server and persists
// it. The server is not started.
func (m *Manager) Create(ctx context.Context, req CreateRequest) (ServerView, error) {
	if m.isClosing() {
		return ServerView{}, errShuttingDown
	}
	if err := validateCreate(&req); err != nil {
		return ServerView{}, err
	}

	m.versionMu.RLock() // until the server using its version is registered
	defer m.versionMu.RUnlock()
	// A new server is pinned to the default release when it is installed, so
	// that a later default (a newer image) does not change what it runs.
	if req.OpenTTDVersion == "" {
		req.OpenTTDVersion = m.installedDefaultVersion()
	}
	if err := m.checkVersion(req.OpenTTDVersion); err != nil {
		return ServerView{}, err
	}

	m.createMu.Lock()
	defer m.createMu.Unlock()

	used, err := m.store.usedPorts(ctx)
	if err != nil {
		return ServerView{}, fmt.Errorf("create server: %w", err)
	}
	gamePort, err := allocateGamePort(req.GamePort, m.games, used)
	if err != nil {
		return ServerView{}, err
	}
	adminPort, err := allocateAdminPort(m.admins, m.games, used, gamePort)
	if err != nil {
		return ServerView{}, err
	}
	password, err := ini.GenerateSecretPassword(24)
	if err != nil {
		return ServerView{}, fmt.Errorf("create server: %w", err)
	}
	build := settings.BuildOf(m.effectiveVersion(req.OpenTTDVersion))
	configs, err := ini.GenerateServerConfigs(ini.ServerConfigParams{
		Flavor:               string(build.Flavor()),
		ServerName:           req.Name,
		GamePort:             gamePort,
		AdminPort:            adminPort,
		AdminPassword:        password,
		ServerPassword:       req.ServerPassword,
		RconPassword:         req.RconPassword,
		ServerGameType:       req.ServerGameType,
		MaxClients:           req.MaxClients,
		MaxCompanies:         req.MaxCompanies,
		MinActiveClients:     req.MinActiveClients,
		MapX:                 req.MapX,
		MapY:                 req.MapY,
		Landscape:            req.Landscape,
		StartingYear:         req.StartingYear,
		TownName:             req.TownName,
		TerrainType:          req.TerrainType,
		CustomTerrainType:    req.CustomTerrainType,
		Variety:              req.Variety,
		Smoothness:           req.Smoothness,
		AmountOfRivers:       req.AmountOfRivers,
		NumberTowns:          req.NumberTowns,
		CustomTownNumber:     req.CustomTownNumber,
		IndustryDensity:      req.IndustryDensity,
		CustomIndustryNumber: req.CustomIndustryNumber,
		SeaLevel:             req.SeaLevel,
		CustomSeaLevel:       req.CustomSeaLevel,
		WaterBorders:         req.WaterBorders,
		Autosave:             req.Autosave,
	})
	if errors.Is(err, ini.ErrInvalidParams) || errors.Is(err, ini.ErrInvalidEntry) {
		return ServerView{}, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	} else if err != nil {
		return ServerView{}, fmt.Errorf("create server: %w", err)
	}
	if len(req.Settings) > 0 {
		if _, err := settings.ApplyPatchFor(build, configs, req.Settings); err != nil {
			return ServerView{}, settingsError(err)
		}
	}

	id, err := newID()
	if err != nil {
		return ServerView{}, fmt.Errorf("create server: %w", err)
	}
	dir, err := serverDir(m.serversDir, id)
	if err != nil {
		return ServerView{}, fmt.Errorf("create server: %w", err)
	}
	if err := writeServerDir(dir, configs); err != nil {
		return ServerView{}, fmt.Errorf("create server %s: %w", id, err)
	}
	loadLatestAutosave := true
	if req.LoadLatestAutosave != nil {
		loadLatestAutosave = *req.LoadLatestAutosave
	}
	now := time.Now().UTC()
	rec := record{
		ID: id, Name: req.Name, Description: req.Description,
		GamePort: gamePort, AdminPort: adminPort,
		AutoRestart: req.AutoRestart, AutoStart: req.AutoStart,
		LoadLatestAutosave: loadLatestAutosave,
		OpenTTDVersion:     req.OpenTTDVersion,
		CreatedAt:          now, UpdatedAt: now,
	}
	i, err := m.newInstance(rec, dir, summarize(configs))
	if err == nil {
		err = m.store.insert(ctx, rec)
	}
	if err != nil {
		return ServerView{}, errors.Join(fmt.Errorf("create server: %w", err), os.RemoveAll(dir))
	}
	view := m.register(i)
	m.logger.Info("server created", "serverId", id, "gamePort", gamePort)
	m.record(ctx, id, noteFrom(ctx, activity.ActionServerCreated, "Created server "+view.Name))
	return view, nil
}

// register adds a new server. Holding its mu keeps other operations on it, and
// their events, behind server.created.
func (m *Manager) register(i *instance) ServerView {
	i.mu.Lock()
	defer i.mu.Unlock()
	m.mu.Lock()
	m.servers[i.id] = i
	m.mu.Unlock()
	view := i.viewLocked()
	m.publish(i, events.TypeServerCreated, view)
	return view
}

// LoadExisting loads the persisted servers, all of them stopped. A server whose
// configuration cannot be read is listed with the reason in LastError. A server
// that follows the default binary is pinned to the default release, if that is
// installed: the one it ran until now.
func (m *Manager) LoadExisting(ctx context.Context) error {
	records, err := m.store.list(ctx)
	if err != nil {
		return fmt.Errorf("load servers: %w", err)
	}
	m.versionMu.RLock() // the default release stays installed while servers are pinned to it
	defer m.versionMu.RUnlock()
	pinTo := m.installedDefaultVersion()
	for _, rec := range records {
		dir, err := serverDir(m.serversDir, rec.ID)
		if err != nil {
			m.logger.Error("ignoring server with a malformed id", "error", err)
			continue
		}
		if rec.OpenTTDVersion == "" && pinTo != "" {
			rec = m.pinToDefault(ctx, rec, pinTo)
		}
		var summary ConfigSummary
		var problem string
		if configs, err := loadConfigs(dir); err != nil {
			m.logger.Error("read server configuration", "serverId", rec.ID, "error", err)
			problem = "read configuration: " + err.Error()
		} else {
			summary = summarize(configs)
			if err := upgradeBindAddresses(dir, configs); err != nil {
				m.logger.Error("update server bind addresses", "serverId", rec.ID, "error", err)
				problem = err.Error()
			}
		}
		i, err := m.newInstance(rec, dir, summary)
		if err != nil {
			m.logger.Error("ignoring server", "serverId", rec.ID, "error", err)
			continue
		}
		i.lastError = problem
		m.mu.Lock()
		if _, loaded := m.servers[rec.ID]; !loaded {
			m.servers[rec.ID] = i
		}
		m.mu.Unlock()
	}
	return nil
}

// pinToDefault pins a loaded server that follows the default binary to version,
// the installed default release. If that cannot be saved, it keeps following
// the default binary.
func (m *Manager) pinToDefault(ctx context.Context, rec record, version string) record {
	pinned := rec
	pinned.OpenTTDVersion, pinned.UpdatedAt = version, time.Now().UTC()
	if err := m.store.update(ctx, pinned); err != nil {
		m.logger.Error("pin existing server to the bundled openttd version", "serverId", rec.ID,
			"version", version, "error", err)
		return rec
	}
	m.logger.Info("pinned existing server to bundled openttd version", "serverId", rec.ID, "version", version)
	m.record(ctx, rec.ID, systemNote(activity.ActionConfigUpdated, "Pinned to OpenTTD "+version+
		", the release it ran: an update of the default release no longer changes it"))
	return pinned
}

// StartAutoStartServers starts every inactive server that has AutoStart set,
// oldest first, and reports all failures.
func (m *Manager) StartAutoStartServers(ctx context.Context) error {
	var errs []error
	for _, v := range m.List() {
		if !v.AutoStart || v.Runtime.State.active() {
			continue
		}
		if err := m.Start(ctx, v.ID); err != nil {
			errs = append(errs, fmt.Errorf("auto start server %s: %w", v.ID, err))
		}
	}
	return errors.Join(errs...)
}

// Delete removes a server and its directory, saves included. An active server
// is only deleted with force, after being stopped.
func (m *Manager) Delete(ctx context.Context, id string, force bool) error {
	i, release, err := m.acquire(id)
	if err != nil {
		return err
	}
	defer release()

	i.mu.Lock()
	active := i.run != nil
	i.mu.Unlock()
	if active {
		if !force {
			return fmt.Errorf("%w: server %s is running", ErrConflict, id)
		}
		switch err := m.stopLocked(ctx, i, false); {
		case err == nil:
			m.record(ctx, id, noteFrom(ctx, activity.ActionServerStopped, "Server stopped for its deletion"))
		case !errors.Is(err, ErrNotRunning):
			return fmt.Errorf("delete server %s: %w", id, err)
		}
	}
	// Nothing may write into the directory while it is being removed.
	i.cfgMu.Lock()
	defer i.cfgMu.Unlock()
	// A cancelled request must not leave the deletion half done.
	if err := m.store.delete(context.WithoutCancel(ctx), id); err != nil {
		return err
	}

	i.mu.Lock()
	i.cancelRestartLocked()
	i.deleted = true
	m.mu.Lock()
	delete(m.servers, id)
	m.mu.Unlock()
	name := i.rec.Name
	m.publish(i, events.TypeServerDeleted, DeletedData{ID: id})
	i.mu.Unlock()
	m.stats.Forget(id)
	m.logger.Info("server deleted", "serverId", id)
	m.record(ctx, id, noteFrom(ctx, activity.ActionServerDeleted, "Deleted server "+name))

	err = os.RemoveAll(i.dir)
	if m.backups != nil {
		if backupErr := m.backups.DeleteServer(id); backupErr != nil {
			m.logger.Warn("remove backups of deleted server", "serverId", id, "error", backupErr)
		}
	}
	if err != nil {
		return fmt.Errorf("server %s deleted, but its directory could not be removed: %w", id, err)
	}
	return nil
}

func validateCommand(command string) error {
	switch {
	case strings.TrimSpace(command) == "":
		return fmt.Errorf("%w: command is empty", ErrInvalidInput)
	case len(command) > admin.MaxRconCommandLength:
		return fmt.Errorf("%w: command exceeds %d bytes", ErrInvalidInput, admin.MaxRconCommandLength)
	case !utf8.ValidString(command) || strings.ContainsFunc(command, unicode.IsControl):
		return fmt.Errorf("%w: command contains control characters or invalid UTF-8", ErrInvalidInput)
	}
	return nil
}

// adminSession returns the admin client of a running server, and the process it
// is connected to.
func (i *instance) adminSession() (AdminClient, *execution, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.state != StateRunning || i.run == nil {
		return nil, nil, fmt.Errorf("%w: server %s is %s", ErrNotRunning, i.id, i.state)
	}
	if i.run.client == nil {
		return nil, nil, fmt.Errorf("%w: server %s", ErrAdminUnavailable, i.id)
	}
	return i.run.client, i.run, nil
}

// rconError maps the errors of AdminClient.Rcon to those of the manager.
func rconError(id string, err error) error {
	switch {
	case errors.Is(err, admin.ErrInvalidArgument):
		return fmt.Errorf("%w: %w", ErrInvalidInput, err)
	case errors.Is(err, admin.ErrClosed):
		return fmt.Errorf("%w: %w", ErrAdminUnavailable, err)
	}
	return fmt.Errorf("run command on server %s: %w", id, err)
}

// RunCommand runs a console command over the admin port and returns its output
// (never nil). The command and its output are added to the history.
func (m *Manager) RunCommand(ctx context.Context, id, command string) ([]admin.RconLine, error) {
	i, err := m.lookup(id)
	if err != nil {
		return nil, err
	}
	lines, err := m.runCommand(ctx, i, command)
	if err != nil {
		return nil, err
	}
	// The output of a "save" typed by the user does not reach the console.
	for _, line := range lines {
		m.reportSaved(i, line.Output)
	}
	return lines, nil
}

func (m *Manager) runCommand(ctx context.Context, i *instance, command string) ([]admin.RconLine, error) {
	if err := validateCommand(command); err != nil {
		return nil, err
	}
	client, _, err := i.adminSession()
	if err != nil {
		return nil, err
	}

	m.appendLog(i, events.TypeServerConsole, SourceCommand, originUser, command)
	ctx, cancel := context.WithTimeout(ctx, m.timing.CommandTimeout)
	defer cancel()
	lines, err := client.Rcon(ctx, command)
	if err != nil {
		return nil, rconError(i.id, err)
	}
	for _, line := range lines {
		m.appendLog(i, events.TypeServerConsole, SourceRcon, originRcon, line.Output)
	}
	if lines == nil {
		lines = []admin.RconLine{}
	}
	return lines, nil
}
