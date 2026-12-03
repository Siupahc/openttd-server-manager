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
	"openttd-server-manager/internal/process"
)

// instance is the in-memory side of one managed server.
//
// Lock order: op before mu before logMu. The bus never blocks, so events are
// published while mu or logMu is held, which keeps them in the order of the
// changes they describe.
type instance struct {
	// op serialises the lifecycle operations (start, stop, restart, delete).
	op sync.Mutex

	id        string
	dir       string
	adminPort int

	logMu sync.Mutex // keeps log events in the order of their IDs
	logs  *process.RingBuffer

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
	gameDate       string
	version        string
	mapWidth       uint16
	mapHeight      uint16
	landscape      string
	players        map[uint32]Player
	metrics        process.Metrics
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

// runtimeLocked returns a copy of the live state that shares no memory with it.
func (i *instance) runtimeLocked() RuntimeState {
	players := i.playersLocked()
	r := RuntimeState{
		State:          i.state,
		AdminConnected: i.live.adminConnected,
		PID:            i.live.pid,
		LastError:      i.lastError,
		GameDate:       i.live.gameDate,
		OpenTTDVersion: i.live.version,
		MapWidth:       i.live.mapWidth,
		MapHeight:      i.live.mapHeight,
		Landscape:      i.live.landscape,
		PlayerCount:    len(players),
		Players:        players,
		Metrics:        i.live.metrics,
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
	return ServerView{
		ID:          i.rec.ID,
		Name:        i.rec.Name,
		Description: i.rec.Description,
		GamePort:    i.rec.GamePort,
		AutoRestart: i.rec.AutoRestart,
		AutoStart:   i.rec.AutoStart,
		CreatedAt:   i.rec.CreatedAt,
		UpdatedAt:   i.rec.UpdatedAt,
		Config:      i.config,
		Runtime:     i.runtimeLocked(),
	}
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
	i.logMu.Lock()
	defer i.logMu.Unlock()
	m.publish(i, typ, i.logs.Append(source, origin, line))
}

// systemLog records a note of the manager itself.
func (m *Manager) systemLog(i *instance, line string) {
	m.appendLog(i, events.TypeServerLog, SourceSystem, SourceSystem, line)
}
