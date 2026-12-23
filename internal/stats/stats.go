// Package stats records what happens in the games of the managed servers and
// keeps it across restarts: the economy of the companies over game time, and the
// commands players gave over real time.
//
// The Recorder takes what it is told without blocking and writes it in batches,
// one transaction per server. Reading a server writes what is pending first, so
// that a reader never misses anything.
package stats

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"openttd-server-manager/internal/openttd/admin"
)

const (
	// DefaultFlushInterval is how long the Recorder collects before it writes.
	DefaultFlushInterval = 5 * time.Second
	// flushTimeout bounds one round of writes.
	flushTimeout = 10 * time.Second
	// maxFlushDelay is the longest pause between attempts while writing fails.
	maxFlushDelay = time.Minute

	// maxPending bounds the economy reports of a server waiting to be written.
	// Only a database that keeps failing lets them pile up.
	maxPending = 10000
	// maxPendingCommands does the same for the players and categories counted.
	maxPendingCommands = 10000

	pruneInterval = time.Hour
)

// ErrNotFound is returned for a game that does not exist.
var ErrNotFound = errors.New("game not found")

// Game identifies the map of a game, as far as the admin port describes it.
type Game struct {
	Seed      uint32
	StartDay  uint32 // first day of the starting year
	MapWidth  uint32 // in tiles
	MapHeight uint32
	Landscape string
}

// Company is what is recorded of a company. Money is in OpenTTD's base currency.
type Company struct {
	ID              uint8
	Name            string // empty as long as Name, Colour and InauguratedYear are not known
	Colour          uint8
	InauguratedYear uint32
	Money           int64
	Loan            int64
	Income          int64 // of the current year
	Value           int64
	Performance     uint16
	Cargo           uint16 // delivered in the last finished quarter
	Vehicles        admin.VehicleCounts
	Stations        admin.VehicleCounts
}

// Options configures a Recorder.
type Options struct {
	// FlushInterval defaults to DefaultFlushInterval.
	FlushInterval time.Duration
	// Logger defaults to slog.Default.
	Logger *slog.Logger
	// OnEconomy and OnCommands are called after new data was written, one call at
	// a time. They must not block or call the Recorder.
	OnEconomy  func(serverID string, update EconomyUpdate)
	OnCommands func(serverID string)
}

// Recorder writes and reads the statistics. It is safe for concurrent use.
//
// The database has a single connection, so nothing may issue a query outside its
// transaction, or while it holds open rows.
type Recorder struct {
	db       *sql.DB
	logger   *slog.Logger
	interval time.Duration
	opts     Options
	now      func() time.Time // replaced by tests

	// flushMu serialises the writes. It is taken before mu.
	flushMu   sync.Mutex
	cursors   map[string]cursor // where the recording of each server stands
	lastPrune time.Time

	mu       sync.Mutex // guards everything below; never held during I/O
	pending  map[string]*batch
	timer    *time.Timer // set while a write is scheduled
	failures int         // rounds of writes that failed in a row
	closed   bool
}

// batch is what waits to be written for one server.
type batch struct {
	ops      []op
	commands map[commandKey]commandCount
}

func (b *batch) empty() bool { return len(b.ops) == 0 && len(b.commands) == 0 }

// NewRecorder creates a recorder on a migrated database. Close it before the
// database.
func NewRecorder(db *sql.DB, opts Options) (*Recorder, error) {
	if db == nil {
		return nil, errors.New("new stats recorder: nil database")
	}
	if opts.FlushInterval <= 0 {
		opts.FlushInterval = DefaultFlushInterval
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	return &Recorder{
		db: db, logger: opts.Logger, interval: opts.FlushInterval, opts: opts, now: time.Now,
		cursors: map[string]cursor{}, pending: map[string]*batch{},
	}, nil
}

// batchLocked returns the batch of a server and makes sure it will be written.
func (r *Recorder) batchLocked(serverID string) *batch {
	b := r.pending[serverID]
	if b == nil {
		b = &batch{commands: map[commandKey]commandCount{}}
		r.pending[serverID] = b
	}
	if r.timer == nil {
		r.timer = time.AfterFunc(r.interval, r.flushDue)
	}
	return b
}

// droppable reports whether the history only gets coarser without an operation.
func droppable(o op) bool {
	switch o.(type) {
	case economyOp, refreshOp:
		return true
	}
	return false
}

// enqueue adds an operation. Those that may be dropped are, if too many wait.
func (r *Recorder) enqueue(serverID string, o op) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	b := r.batchLocked(serverID)
	if droppable(o) && len(b.ops) >= maxPending {
		return
	}
	b.ops = append(b.ops, o)
}

// flushDue writes what all servers have pending, and tries again later if that
// fails.
func (r *Recorder) flushDue() {
	r.mu.Lock()
	servers := slices.Sorted(maps.Keys(r.pending))
	r.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), flushTimeout)
	defer cancel()
	failed := false
	for _, id := range servers {
		if err := r.Flush(ctx, id); err != nil {
			failed = true
			r.logger.Warn("write statistics", "serverId", id, "error", err)
		}
	}
	if err := r.pruneIfDue(ctx); err != nil {
		r.logger.Warn("prune statistics", "error", err)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.timer = nil
	if failed {
		r.failures = min(r.failures+1, 10)
	} else {
		r.failures = 0
	}
	if len(r.pending) > 0 && !r.closed {
		delay := min(r.interval<<r.failures, max(maxFlushDelay, r.interval))
		r.timer = time.AfterFunc(delay, r.flushDue)
	}
}

// Flush writes what is pending for a server. What cannot be written is kept.
func (r *Recorder) Flush(ctx context.Context, serverID string) error {
	r.flushMu.Lock()
	defer r.flushMu.Unlock()
	return r.flushLocked(ctx, serverID)
}

func (r *Recorder) flushLocked(ctx context.Context, serverID string) error {
	r.mu.Lock()
	b := r.pending[serverID]
	delete(r.pending, serverID)
	r.mu.Unlock()
	if b == nil || b.empty() {
		return nil
	}

	w := &writer{serverID: serverID, now: r.now(), cur: r.cursors[serverID].clone()}
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		w.tx = tx
		for _, o := range b.ops {
			if err := o.apply(ctx, w); err != nil {
				return err
			}
		}
		return w.finish(ctx, b.commands)
	})
	if err != nil {
		r.restore(serverID, b)
		return fmt.Errorf("record statistics of server %s: %w", serverID, err)
	}
	r.cursors[serverID] = w.cur
	if r.opts.OnEconomy != nil && (w.reset || len(w.update.Snapshots) > 0) {
		r.opts.OnEconomy(serverID, w.update)
	}
	if r.opts.OnCommands != nil && len(b.commands) > 0 {
		r.opts.OnCommands(serverID)
	}
	return nil
}

// flushToRead writes what is pending before a read. If that fails, what was
// recorded before is still worth showing.
func (r *Recorder) flushToRead(ctx context.Context, serverID string) {
	if err := r.flushLocked(ctx, serverID); err != nil {
		r.logger.Warn("write statistics", "serverId", serverID, "error", err)
	}
}

// restore puts a batch that could not be written back in front of what has
// arrived since. The bounds of a batch hold for both together.
func (r *Recorder) restore(serverID string, b *batch) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	newer := r.batchLocked(serverID)
	ops := b.ops
	for _, o := range newer.ops {
		if !droppable(o) || len(ops) < maxPending {
			ops = append(ops, o)
		}
	}
	newer.ops = ops
	for key, count := range b.commands {
		later, known := newer.commands[key]
		if known {
			later.count += count.count
			count = later
		} else if len(newer.commands) >= maxPendingCommands {
			continue
		}
		newer.commands[key] = count
	}
}

func (r *Recorder) inTx(ctx context.Context, f func(*sql.Tx) error) (err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("rollback: %w", rbErr))
		}
	}()
	if err := f(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// Forget drops what is known and pending of a server that was deleted. Its rows
// go with the one of the server.
func (r *Recorder) Forget(serverID string) {
	r.flushMu.Lock()
	defer r.flushMu.Unlock()
	delete(r.cursors, serverID)
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.pending, serverID)
}

// Close writes everything pending and stops recording. It may be called again.
func (r *Recorder) Close(ctx context.Context) error {
	r.flushMu.Lock()
	defer r.flushMu.Unlock()
	r.mu.Lock()
	r.closed = true
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	servers := slices.Sorted(maps.Keys(r.pending))
	r.mu.Unlock()

	var errs []error
	for _, id := range servers {
		if err := r.flushLocked(ctx, id); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (r *Recorder) isClosed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}
