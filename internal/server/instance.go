package server

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/versions"
	"openttd-server-manager/internal/process"
	"openttd-server-manager/internal/saves"
	"openttd-server-manager/internal/stats"
)

// instance is the in-memory side of one managed server.
//
// Lock order: op before cfgMu before mu before logMu and chatMu, which are never
// held together. The bus never blocks, so events are published while mu, logMu
// or chatMu is held, which keeps them in the order of the changes they describe.
// mu is never held during disk I/O, database calls or rcon commands.
//
// backupMu is taken before mu and never while holding cfgMu.
//
// saveMu and listMu are taken before mu. saveMu is never combined with op or
// cfgMu; listMu may be taken while cfgMu is held.
type instance struct {
	// op serialises the lifecycle operations (start, stop, restart, delete).
	op sync.Mutex
	// cfgMu serialises the access to the configuration files, the changes of
	// rec and config, the savegame operations that must agree with
	// rec.StartupSave, console loads (which move OpenTTD's working directory)
	// and the reading of all of this when a process is launched. Delete holds
	// it while removing the server.
	cfgMu sync.Mutex
	// saveMu allows one console save at a time: OpenTTD silently skips a save
	// while it is still writing the previous one.
	saveMu sync.Mutex
	listMu sync.Mutex // keeps saves_changed events in the order of the listings
	// backupMu does the same for backups_changed.
	backupMu sync.Mutex

	id        string
	dir       string
	adminPort int
	saves     *saves.Store
	// defaultVersion is the version of the default binary, which a server that is
	// not pinned to a version runs; empty if unknown. Immutable.
	defaultVersion string

	logMu sync.Mutex // keeps log events in the order of their IDs
	logs  *process.RingBuffer

	chatMu  sync.Mutex // guards the chat and keeps its events in order
	chat    []ChatMessage
	chatSeq uint64 // ID of the newest message

	mu      sync.Mutex // guards everything below
	rec     record
	config  ConfigSummary
	deleted bool

	state     State
	run       *execution // nil while no process is running
	exitCode  *int
	lastError string
	live      liveState

	restartTimer *time.Timer
	restartGen   uint64      // invalidates restarts that were cancelled
	crashes      []time.Time // recent unexpected exits, for the backoff
}

// liveState is only meaningful while a process runs; it is reset on every
// start and exit.
type liveState struct {
	startedAt      *time.Time
	pid            int
	adminConnected bool
	paused         bool // the game clock is stopped, whatever the reason
	gameDate       string
	day            uint32 // the same as gameDate, valid once dated is set
	dated          bool   // the game has told its date since its welcome
	version        string
	mapWidth       uint32
	mapHeight      uint32
	landscape      string
	players        map[uint32]Player
	game           stats.Game        // zero while no game is known
	companies      map[uint8]Company // without the derived fields
	founded        map[uint8]bool    // new companies whose info is still to come
	metrics        process.Metrics
	pending        map[string]bool // see RuntimeState.PendingRestart
}

// execution is one run of the OpenTTD process of a server.
type execution struct {
	ctx    context.Context // ends the admin bridge
	cancel context.CancelFunc

	runner *process.Runner // set before ready is closed

	ready      chan struct{} // runner and bridge are set up
	exited     chan struct{} // the process has exited
	bridgeDone chan struct{} // the admin bridge has returned
	handled    chan struct{} // the exit has been fully processed

	// mirrored is set while the console arrives on the admin port, which makes
	// the matching process output redundant.
	mirrored atomic.Bool

	// lastStderr is written by the output callback and read by the exit
	// callback; the runner orders the two.
	lastStderr string

	// release is the pinned version the process was launched with, empty for
	// the default binary. Guarded by instance.mu.
	release       string
	client        AdminClient // guarded by instance.mu
	stopRequested bool        // guarded by instance.mu
}

func newExecution(parent context.Context) *execution {
	ctx, cancel := context.WithCancel(parent)
	return &execution{
		ctx:        ctx,
		cancel:     cancel,
		ready:      make(chan struct{}),
		exited:     make(chan struct{}),
		bridgeDone: make(chan struct{}),
		handled:    make(chan struct{}),
	}
}

// over reports whether the admin bridge has nothing left to do.
func (i *instance) over(x *execution) bool {
	select {
	case <-x.exited:
		return true
	case <-x.ctx.Done():
		return true
	default:
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return x.stopRequested || i.run != x
}

// playersLocked returns the players sorted by client ID, never nil.
func (i *instance) playersLocked() []Player {
	players := slices.AppendSeq(make([]Player, 0, len(i.live.players)), maps.Values(i.live.players))
	slices.SortFunc(players, func(a, b Player) int { return cmp.Compare(a.ClientID, b.ClientID) })
	return players
}

// pendingLocked returns what waits for a restart, sorted and never nil.
func (i *instance) pendingLocked() []string {
	pending := slices.AppendSeq(make([]string, 0, len(i.live.pending)), maps.Keys(i.live.pending))
	slices.Sort(pending)
	return pending
}

func (i *instance) pendingRestart() []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.pendingLocked()
}

// activeRun returns the process of a starting or running server, nil for any
// other, and the admin client if the server is running and connected.
func (i *instance) activeRun() (*execution, AdminClient) {
	i.mu.Lock()
	defer i.mu.Unlock()
	switch {
	case i.run == nil:
		return nil, nil
	case i.state == StateRunning:
		return i.run, i.run.client
	case i.state == StateStarting:
		return i.run, nil
	}
	return nil, nil
}

// markPending updates what waits for a restart of the process x. It does nothing
// if x is gone: whatever runs now was launched with the files as they are.
func (i *instance) markPending(x *execution, add, remove []string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if x == nil || i.run != x {
		return
	}
	for _, id := range remove {
		delete(i.live.pending, id)
	}
	for _, id := range add {
		if i.live.pending == nil {
			i.live.pending = map[string]bool{}
		}
		i.live.pending[id] = true
	}
}

func (i *instance) record() record {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.rec
}

func (i *instance) isDeleted() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.deleted
}

// runtimeLocked returns a copy of the live state that shares no memory with it.
func (i *instance) runtimeLocked() RuntimeState {
	players := i.playersLocked()
	r := RuntimeState{
		State:          i.state,
		AdminConnected: i.live.adminConnected,
		Paused:         i.live.paused,
		PID:            i.live.pid,
		LastError:      i.lastError,
		GameDate:       i.live.gameDate,
		OpenTTDVersion: i.live.version,
		MapWidth:       i.live.mapWidth,
		MapHeight:      i.live.mapHeight,
		Landscape:      i.live.landscape,
		PlayerCount:    len(players),
		Players:        players,
		Companies:      i.companiesLocked(),
		Metrics:        i.live.metrics,
		PendingRestart: i.pendingLocked(),
	}
	if i.live.startedAt != nil {
		t := *i.live.startedAt
		r.StartedAt = &t
	}
	if i.exitCode != nil {
		code := *i.exitCode
		r.ExitCode = &code
	}
	return r
}

func (i *instance) viewLocked() ServerView {
	version := i.effectiveVersionLocked()
	adminPort := 0
	if i.rec.AdminAccess {
		adminPort = i.rec.AdminPort
	}
	return ServerView{
		ID:                 i.rec.ID,
		Name:               i.rec.Name,
		Description:        i.rec.Description,
		GamePort:           i.rec.GamePort,
		AutoRestart:        i.rec.AutoRestart,
		AutoStart:          i.rec.AutoStart,
		StartupSave:        i.rec.StartupSave,
		LoadLatestAutosave: i.rec.LoadLatestAutosave,
		OpenTTDVersion:     i.rec.OpenTTDVersion,
		EffectiveVersion:   version,
		Flavor:             string(versions.FlavorOf(version)),
		PublicStatus:       i.rec.PublicStatus,
		PublicHost:         i.rec.PublicHost,
		AdminAccess:        i.rec.AdminAccess,
		AdminPort:          adminPort,
		CreatedAt:          i.rec.CreatedAt,
		UpdatedAt:          i.rec.UpdatedAt,
		Config:             i.config,
		Runtime:            i.runtimeLocked(),
	}
}

// effectiveVersionLocked returns the version the server is pinned to, or that of
// the default binary if it is not pinned; see Manager.effectiveVersion.
func (i *instance) effectiveVersionLocked() string {
	return cmp.Or(i.rec.OpenTTDVersion, i.defaultVersion)
}

// runningVersion is the version of the process that runs: what it reports in its
// welcome, else the one a new process would have.
func (i *instance) runningVersion() string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return cmp.Or(i.live.version, i.effectiveVersionLocked())
}

// effectiveVersion is effectiveVersionLocked for callers that do not hold i.mu.
func (i *instance) effectiveVersion() string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.effectiveVersionLocked()
}

func (i *instance) view() ServerView {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.viewLocked()
}

func (m *Manager) publish(i *instance, typ events.EventType, data any) {
	m.bus.Publish(events.Event{Type: typ, ServerID: i.id, Data: data})
}

func (m *Manager) publishStateLocked(i *instance) {
	m.publish(i, events.TypeServerStateChanged, i.runtimeLocked())
}

func (m *Manager) publishPlayersLocked(i *instance) {
	players := i.playersLocked()
	m.publish(i, events.TypeServerPlayersUpdated, PlayersData{PlayerCount: len(players), Players: players})
}

// appendLog records a line in the history of a server and publishes it.
func (m *Manager) appendLog(i *instance, typ events.EventType, source, origin, line string) {
	line = redactSecrets(line)
	i.logMu.Lock()
	defer i.logMu.Unlock()
	m.publish(i, typ, i.logs.Append(source, origin, line))
}

// systemLog records a note of the manager itself.
func (m *Manager) systemLog(i *instance, line string) {
	m.appendLog(i, events.TypeServerLog, SourceSystem, SourceSystem, line)
}
