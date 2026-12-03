// Package backup creates, stores and prunes per-server backup archives, persists
// the backup schedules and runs them in the background.
//
// The archives of a server live in <backupsDir>/<serverID>/. An archive holds
// the configuration, savegames and NewGRFs of the server, never its secrets.
// All file access goes through an os.Root and symbolic links are never followed.
package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Errors returned by this package, to be matched with errors.Is.
var (
	ErrNotFound     = errors.New("backup not found")
	ErrInvalidInput = errors.New("invalid backup input")
	ErrInvalidName  = errors.New("invalid backup name")
)

// Limits and defaults of a Schedule.
const (
	DefaultIntervalMinutes = 360
	MinIntervalMinutes     = 15
	MaxIntervalMinutes     = 43200
	DefaultKeepCount       = 10
	MinKeepCount           = 1
	MaxKeepCount           = 100
)

const (
	dirPerm = 0o750
	// filePerm is restrictive because archives contain private.cfg.
	filePerm = 0o600
	// maxErrorBytes bounds the error message stored with a schedule.
	maxErrorBytes = 1000
)

// serverIDPattern keeps a server ID usable as a single path component.
var serverIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

// Schedule is the backup policy of one server and the outcome of its last
// scheduled run.
type Schedule struct {
	ServerID         string `json:"serverId"`
	Enabled          bool   `json:"enabled"`
	IntervalMinutes  int    `json:"intervalMinutes"` // MinIntervalMinutes..MaxIntervalMinutes
	KeepCount        int    `json:"keepCount"`       // MinKeepCount..MaxKeepCount
	IncludeAutosaves bool   `json:"includeAutosaves"`
	LastRunAt        string `json:"lastRunAt"` // RFC 3339 UTC or empty
	LastError        string `json:"lastError"`
	UpdatedAt        string `json:"updatedAt"` // RFC 3339 UTC, empty if never saved
}

// Store manages backup schedules and archives. It is safe for concurrent use.
type Store struct {
	db     *sql.DB
	dir    string
	logger *slog.Logger
	// now is the clock; tests replace it.
	now func() time.Time

	mu    sync.Mutex             // guards locks
	locks map[string]*sync.Mutex // per server, serialises Create and DeleteServer
}

// NewStore returns a Store on a migrated database that keeps its archives below
// backupsDir, which is created if needed. A nil logger selects slog.Default.
func NewStore(db *sql.DB, backupsDir string, logger *slog.Logger) (*Store, error) {
	if db == nil {
		return nil, fmt.Errorf("new backup store: %w: nil database", ErrInvalidInput)
	}
	if backupsDir == "" {
		return nil, fmt.Errorf("new backup store: %w: empty backups directory", ErrInvalidInput)
	}
	abs, err := filepath.Abs(backupsDir)
	if err != nil {
		return nil, fmt.Errorf("new backup store: resolve %s: %w", backupsDir, err)
	}
	if err := os.MkdirAll(abs, dirPerm); err != nil {
		return nil, fmt.Errorf("new backup store: create backups directory: %w", err)
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Store{db: db, dir: abs, logger: logger, now: time.Now, locks: map[string]*sync.Mutex{}}, nil
}

const scheduleColumns = `server_id, enabled, interval_minutes, keep_count, include_autosaves,
	last_run_at, last_error, updated_at`

type scanner interface{ Scan(dest ...any) error }

func scanSchedule(row scanner) (Schedule, error) {
	var s Schedule
	err := row.Scan(&s.ServerID, &s.Enabled, &s.IntervalMinutes, &s.KeepCount, &s.IncludeAutosaves,
		&s.LastRunAt, &s.LastError, &s.UpdatedAt)
	return s, err
}

// GetSchedule returns the schedule of a server, or the disabled default schedule
// if none has been saved.
func (s *Store) GetSchedule(ctx context.Context, serverID string) (Schedule, error) {
	if serverID == "" {
		return Schedule{}, fmt.Errorf("get backup schedule: %w: empty server id", ErrInvalidInput)
	}
	row := s.db.QueryRowContext(ctx,
		`SELECT `+scheduleColumns+` FROM backup_schedules WHERE server_id = ?`, serverID)
	schedule, err := scanSchedule(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Schedule{ServerID: serverID, IntervalMinutes: DefaultIntervalMinutes, KeepCount: DefaultKeepCount}, nil
	}
	if err != nil {
		return Schedule{}, fmt.Errorf("get backup schedule of %s: %w", serverID, err)
	}
	return schedule, nil
}

// SaveSchedule creates or updates a schedule and returns it as stored. The
// outcome of the last run is kept: LastRunAt, LastError and UpdatedAt of the
// argument are ignored. A server that does not exist yields ErrNotFound.
func (s *Store) SaveSchedule(ctx context.Context, schedule Schedule) (Schedule, error) {
	switch {
	case schedule.ServerID == "":
		return Schedule{}, fmt.Errorf("save backup schedule: %w: empty server id", ErrInvalidInput)
	case schedule.IntervalMinutes < MinIntervalMinutes || schedule.IntervalMinutes > MaxIntervalMinutes:
		return Schedule{}, fmt.Errorf("save backup schedule: %w: interval must be between %d and %d minutes",
			ErrInvalidInput, MinIntervalMinutes, MaxIntervalMinutes)
	case schedule.KeepCount < MinKeepCount || schedule.KeepCount > MaxKeepCount:
		return Schedule{}, fmt.Errorf("save backup schedule: %w: keep count must be between %d and %d",
			ErrInvalidInput, MinKeepCount, MaxKeepCount)
	}
	const query = `INSERT INTO backup_schedules
		(server_id, enabled, interval_minutes, keep_count, include_autosaves, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(server_id) DO UPDATE SET
			enabled = excluded.enabled,
			interval_minutes = excluded.interval_minutes,
			keep_count = excluded.keep_count,
			include_autosaves = excluded.include_autosaves,
			updated_at = excluded.updated_at
		RETURNING ` + scheduleColumns
	row := s.db.QueryRowContext(ctx, query,
		schedule.ServerID, schedule.Enabled, schedule.IntervalMinutes, schedule.KeepCount,
		schedule.IncludeAutosaves, formatTime(s.now()))
	saved, err := scanSchedule(row)
	if err != nil {
		// The only foreign key of the table refers to the server.
		if strings.Contains(err.Error(), "FOREIGN KEY constraint failed") {
			return Schedule{}, fmt.Errorf("save backup schedule: %w: server %s: %w", ErrNotFound, schedule.ServerID, err)
		}
		return Schedule{}, fmt.Errorf("save backup schedule of %s: %w", schedule.ServerID, err)
	}
	return saved, nil
}

// ListEnabledSchedules returns all enabled schedules, ordered by server ID. The
// slice is never nil.
func (s *Store) ListEnabledSchedules(ctx context.Context) (schedules []Schedule, err error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+scheduleColumns+` FROM backup_schedules WHERE enabled <> 0 ORDER BY server_id`)
	if err != nil {
		return []Schedule{}, fmt.Errorf("list backup schedules: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("list backup schedules: close rows: %w", cerr))
		}
	}()

	schedules = []Schedule{}
	for rows.Next() {
		schedule, err := scanSchedule(rows)
		if err != nil {
			return []Schedule{}, fmt.Errorf("list backup schedules: scan: %w", err)
		}
		schedules = append(schedules, schedule)
	}
	if err := rows.Err(); err != nil {
		return []Schedule{}, fmt.Errorf("list backup schedules: %w", err)
	}
	return schedules, nil
}

// RecordRun stores the outcome of a run; an empty errMsg means success. It
// yields ErrNotFound if the server has no saved schedule.
func (s *Store) RecordRun(ctx context.Context, serverID string, ranAt time.Time, errMsg string) error {
	if serverID == "" {
		return fmt.Errorf("record backup run: %w: empty server id", ErrInvalidInput)
	}
	result, err := s.db.ExecContext(ctx,
		`UPDATE backup_schedules SET last_run_at = ?, last_error = ?, updated_at = ? WHERE server_id = ?`,
		formatTime(ranAt), truncate(errMsg, maxErrorBytes), formatTime(s.now()), serverID)
	if err != nil {
		return fmt.Errorf("record backup run of %s: %w", serverID, err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("record backup run of %s: %w", serverID, err)
	}
	if n == 0 {
		return fmt.Errorf("record backup run: %w: no schedule for server %s", ErrNotFound, serverID)
	}
	return nil
}

func formatTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// truncate cuts s to at most limit bytes without splitting a rune.
func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

func checkServerID(serverID string) error {
	if !serverIDPattern.MatchString(serverID) {
		return fmt.Errorf("%w: invalid server id %q", ErrInvalidInput, serverID)
	}
	return nil
}

// lockServer locks the mutex of one server and returns its unlock function.
func (s *Store) lockServer(serverID string) func() {
	s.mu.Lock()
	l, ok := s.locks[serverID]
	if !ok {
		l = &sync.Mutex{}
		s.locks[serverID] = l
	}
	s.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// serverRoot opens the backup directory of a server, which must be an actual
// directory. With create it is made if missing; without, a missing directory
// yields an error matching fs.ErrNotExist. The caller closes the root.
func (s *Store) serverRoot(serverID string, create bool) (*os.Root, error) {
	if create {
		if err := os.MkdirAll(s.dir, dirPerm); err != nil {
			return nil, fmt.Errorf("create backups directory: %w", err)
		}
	}
	base, err := os.OpenRoot(s.dir)
	if err != nil {
		return nil, fmt.Errorf("open backups directory: %w", err)
	}
	defer base.Close() // read only: a close error cannot lose data

	if create {
		if err := base.Mkdir(serverID, dirPerm); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("create backup directory of %s: %w", serverID, err)
		}
	}
	info, err := base.Lstat(serverID)
	if err != nil {
		return nil, fmt.Errorf("inspect backup directory of %s: %w", serverID, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("backup directory of %s is a link or not a directory", serverID)
	}
	root, err := base.OpenRoot(serverID)
	if err != nil {
		return nil, fmt.Errorf("open backup directory of %s: %w", serverID, err)
	}
	return root, nil
}

// DeleteServer removes all archives of a server. It is not an error if there are
// none. The schedule is removed by the database together with the server.
func (s *Store) DeleteServer(serverID string) (err error) {
	if err := checkServerID(serverID); err != nil {
		return fmt.Errorf("delete backups: %w", err)
	}
	defer s.lockServer(serverID)()

	base, err := os.OpenRoot(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("delete backups of %s: %w", serverID, err)
	}
	defer base.Close() // read only: a close error cannot lose data

	// RemoveAll removes links themselves rather than following them.
	if err := base.RemoveAll(serverID); err != nil {
		return fmt.Errorf("delete backups of %s: %w", serverID, err)
	}
	return nil
}

// syncRoot makes changes to the entries of root durable. Windows cannot sync
// directories.
func syncRoot(root *os.Root) (err error) {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, d.Close()) }()
	return d.Sync()
}
