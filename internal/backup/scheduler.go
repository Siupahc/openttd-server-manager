package backup

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

const (
	defaultTick = time.Minute
	// recordTimeout bounds storing the outcome of a run, which also happens
	// while shutting down.
	recordTimeout = 5 * time.Second
)

// Runner performs one scheduled backup.
type Runner interface {
	RunScheduledBackup(ctx context.Context, serverID string, includeAutosaves bool, keepCount int) error
}

// RunObserver is optionally implemented by a Runner that wants to know when the
// outcome of one of its runs has been stored in the schedule.
type RunObserver interface {
	ScheduledRunRecorded(ctx context.Context, serverID string)
}

// Scheduler runs the enabled backup schedules that are due, one at a time.
type Scheduler struct {
	// Now is the clock and Interval the time between two checks. Both may be
	// changed before Start.
	Now      func() time.Time
	Interval time.Duration

	store  *Store
	runner Runner
	logger *slog.Logger

	runMu sync.Mutex // serialises RunOnce

	mu      sync.Mutex // guards started
	started bool
	wg      sync.WaitGroup
}

// NewScheduler returns a scheduler that checks once a minute. A nil logger
// selects slog.Default.
func NewScheduler(store *Store, runner Runner, logger *slog.Logger) *Scheduler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Scheduler{Now: time.Now, Interval: defaultTick, store: store, runner: runner, logger: logger}
}

// Start begins checking the schedules in the background until ctx is cancelled.
// It returns immediately; further calls do nothing.
func (s *Scheduler) Start(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return
	}
	s.started = true

	interval := s.Interval
	if interval <= 0 {
		interval = defaultTick
	}
	s.wg.Go(func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.RunOnce(ctx)
			}
		}
	})
}

// Wait blocks until the goroutine begun by Start has ended, including a run that
// was active when its context was cancelled.
func (s *Scheduler) Wait() { s.wg.Wait() }

// RunOnce runs every enabled schedule that is due and records the results.
// Failures are recorded and logged; they do not stop the other schedules.
func (s *Scheduler) RunOnce(ctx context.Context) {
	s.runMu.Lock()
	defer s.runMu.Unlock()

	schedules, err := s.store.ListEnabledSchedules(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.ErrorContext(ctx, "loading backup schedules failed", "error", err)
		}
		return
	}
	for _, listed := range schedules {
		if ctx.Err() != nil {
			return
		}
		// Read again: earlier runs may have taken long enough for it to change.
		schedule, err := s.store.GetSchedule(ctx, listed.ServerID)
		if err != nil {
			s.logger.ErrorContext(ctx, "loading backup schedule failed", "server_id", listed.ServerID, "error", err)
			continue
		}
		if schedule.Enabled && due(schedule, s.Now()) {
			s.run(ctx, schedule)
		}
	}
}

// due reports whether a schedule has to run at now. One that never ran, or whose
// last run time is unreadable, is due.
func due(schedule Schedule, now time.Time) bool {
	if schedule.LastRunAt == "" {
		return true
	}
	last, err := time.Parse(time.RFC3339, schedule.LastRunAt)
	if err != nil {
		return true
	}
	return now.Sub(last) >= time.Duration(schedule.IntervalMinutes)*time.Minute
}

// run performs one backup and records its outcome, also after a failure, so that
// a failing server is not retried before its interval has passed.
func (s *Scheduler) run(ctx context.Context, schedule Schedule) {
	startedAt := s.Now()
	message := ""
	if err := s.invoke(ctx, schedule); err != nil {
		message = err.Error()
		s.logger.WarnContext(ctx, "scheduled backup failed", "server_id", schedule.ServerID, "error", err)
	}

	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	err := s.store.RecordRun(recordCtx, schedule.ServerID, startedAt, message)
	switch {
	case errors.Is(err, ErrNotFound):
		s.logger.DebugContext(ctx, "backup schedule removed during its run", "server_id", schedule.ServerID)
	case err != nil:
		s.logger.ErrorContext(ctx, "recording backup run failed", "server_id", schedule.ServerID, "error", err)
	default:
		if observer, ok := s.runner.(RunObserver); ok {
			observer.ScheduledRunRecorded(recordCtx, schedule.ServerID)
		}
	}
}

// invoke calls the runner, turning a panic into an error so that it cannot take
// down the manager.
func (s *Scheduler) invoke(ctx context.Context, schedule Schedule) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("backup runner panicked: %v", p)
		}
	}()
	return s.runner.RunScheduledBackup(ctx, schedule.ServerID, schedule.IncludeAutosaves, schedule.KeepCount)
}
