// Package activity implements the persistent activity log: a bounded, newest
// first history of what administrators, players and the manager itself did.
package activity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

// Standard actions. The part before the dot groups related actions, so that
// ListFilter.Action can select a whole group such as "player.".
const (
	ActionServerCreated    = "server.created"
	ActionServerDeleted    = "server.deleted"
	ActionServerStarted    = "server.started"
	ActionServerStopped    = "server.stopped"
	ActionServerRestarted  = "server.restarted"
	ActionServerCrashed    = "server.crashed"
	ActionServerPaused     = "server.paused"
	ActionServerUnpaused   = "server.unpaused"
	ActionConfigUpdated    = "config.updated"
	ActionSaveCreated      = "save.created"
	ActionSaveUploaded     = "save.uploaded"
	ActionSaveLoaded       = "save.loaded"
	ActionSaveDeleted      = "save.deleted"
	ActionPlayerJoined     = "player.joined"
	ActionPlayerLeft       = "player.left"
	ActionPlayerKicked     = "player.kicked"
	ActionPlayerBanned     = "player.banned"
	ActionPlayerUnbanned   = "player.unbanned"
	ActionPlayerMoved      = "player.moved"
	ActionCompanyFounded   = "company.founded"
	ActionCompanyRemoved   = "company.removed"
	ActionCompanyReset     = "company.reset"
	ActionBackupCreated    = "backup.created"
	ActionBackupDeleted    = "backup.deleted"
	ActionBackupRestored   = "backup.restored"
	ActionNewGRFUploaded   = "newgrf.uploaded"
	ActionNewGRFDeleted    = "newgrf.deleted"
	ActionVersionInstalled = "version.installed"
	ActionVersionDeleted   = "version.deleted"
)

// ActorSystem is the actor of entries recorded without one.
const ActorSystem = "system"

const (
	// DefaultRetention is the number of entries kept when Options.MaxEntries
	// is not set.
	DefaultRetention = 5000
	// DefaultListLimit is the page size used when ListFilter.Limit is not set.
	DefaultListLimit = 100
	// MaxListLimit is the largest page List returns.
	MaxListLimit = 500
)

const (
	maxSummaryBytes = 500
	maxActorBytes   = 128
	// pruneEvery is the number of writes between two automatic prunes.
	pruneEvery = 100
	ellipsis   = "…"
)

// ErrInvalidEntry is returned by Record for an entry without action or summary.
var ErrInvalidEntry = errors.New("invalid activity entry")

// Entry is one record of the activity log.
type Entry struct {
	ID        int64     `json:"id"`
	ServerID  string    `json:"serverId"`
	Actor     string    `json:"actor"`     // admin username, player name, or "system"
	Action    string    `json:"action"`    // e.g. "server.started", "player.kicked", "company.reset"
	Summary   string    `json:"summary"`   // human-readable description
	CreatedAt time.Time `json:"createdAt"` // UTC
}

// ListFilter selects the entries returned by List. The zero value returns the
// newest DefaultListLimit entries of all servers.
type ListFilter struct {
	// ServerID restricts the result to one server. Empty means global, across
	// all servers.
	ServerID string
	// Action restricts the result to one action or, when it ends with '.', to
	// all actions starting with it.
	Action string
	// BeforeID is a pagination cursor: when positive, only entries with a
	// smaller ID are returned.
	BeforeID int64
	// Limit is the page size. Values below 1 select DefaultListLimit and
	// values above MaxListLimit are clamped.
	Limit int
}

// Options configures a Store.
type Options struct {
	// MaxEntries is the retention cap across all servers; values below 1
	// select DefaultRetention.
	MaxEntries int
	// Logger defaults to slog.Default.
	Logger *slog.Logger
}

// Store reads and writes the activity_log table. It is safe for concurrent use.
//
// The database has a single connection, so no method may issue a query while it
// holds open rows.
type Store struct {
	db         *sql.DB
	logger     *slog.Logger
	maxEntries int
	// interval is the number of writes between two automatic prunes. The table
	// therefore never exceeds maxEntries by interval rows or more.
	interval uint64
	writes   atomic.Uint64
}

// NewStore creates a store on a migrated database.
func NewStore(db *sql.DB, opts Options) (*Store, error) {
	if db == nil {
		return nil, errors.New("new activity store: nil database")
	}
	if opts.MaxEntries <= 0 {
		opts.MaxEntries = DefaultRetention
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	return &Store{
		db:         db,
		logger:     opts.Logger,
		maxEntries: opts.MaxEntries,
		interval:   uint64(min(pruneEvery, opts.MaxEntries)),
	}, nil
}

// Record appends an entry and returns it as stored. An empty actor becomes
// ActorSystem. Actor and summary are reduced to a single line of valid UTF-8
// and truncated if necessary. An empty action or summary yields ErrInvalidEntry.
//
// Every few writes, starting with the first one of the store, Record also
// prunes the log. A failure to prune is only logged, because the entry has been
// recorded by then.
func (s *Store) Record(ctx context.Context, serverID, actor, action, summary string) (Entry, error) {
	action = strings.TrimSpace(action)
	if action == "" {
		return Entry{}, fmt.Errorf("record activity: %w: empty action", ErrInvalidEntry)
	}
	summary = sanitize(summary, maxSummaryBytes)
	if summary == "" {
		return Entry{}, fmt.Errorf("record activity %s: %w: empty summary", action, ErrInvalidEntry)
	}
	actor = sanitize(actor, maxActorBytes)
	if actor == "" {
		actor = ActorSystem
	}

	entry := Entry{
		ServerID:  serverID,
		Actor:     actor,
		Action:    action,
		Summary:   summary,
		CreatedAt: time.Now().UTC(),
	}
	const query = `INSERT INTO activity_log (server_id, actor, action, summary, created_at)
		VALUES (?, ?, ?, ?, ?)`
	result, err := s.db.ExecContext(ctx, query,
		entry.ServerID, entry.Actor, entry.Action, entry.Summary, entry.CreatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return Entry{}, fmt.Errorf("record activity %s: %w", action, err)
	}
	if entry.ID, err = result.LastInsertId(); err != nil {
		return Entry{}, fmt.Errorf("record activity %s: %w", action, err)
	}

	if (s.writes.Add(1)-1)%s.interval == 0 {
		if _, err := s.Prune(ctx); err != nil {
			s.logger.WarnContext(ctx, "automatic activity log pruning failed", "error", err)
		}
	}
	return entry, nil
}

// List returns the entries matching filter, newest first. The slice is never
// nil.
func (s *Store) List(ctx context.Context, filter ListFilter) (entries []Entry, err error) {
	query, args := listQuery(filter)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return []Entry{}, fmt.Errorf("list activity: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("list activity: close rows: %w", cerr))
		}
	}()

	entries = []Entry{}
	for rows.Next() {
		var e Entry
		var created string
		if err := rows.Scan(&e.ID, &e.ServerID, &e.Actor, &e.Action, &e.Summary, &created); err != nil {
			return []Entry{}, fmt.Errorf("list activity: scan: %w", err)
		}
		if e.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
			return []Entry{}, fmt.Errorf("activity %d: parse created_at: %w", e.ID, err)
		}
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return []Entry{}, fmt.Errorf("list activity: %w", err)
	}
	return entries, nil
}

// likeEscaper neutralises the wildcards of a LIKE pattern using ESCAPE '\'.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// listQuery builds the statement of List. Only constant SQL fragments are
// concatenated; every value of the filter is passed as a parameter.
func listQuery(filter ListFilter) (string, []any) {
	var where []string
	var args []any
	if filter.ServerID != "" {
		where = append(where, "server_id = ?")
		args = append(args, filter.ServerID)
	}
	switch {
	case filter.Action == "":
	case strings.HasSuffix(filter.Action, "."):
		where = append(where, `action LIKE ? ESCAPE '\'`)
		args = append(args, likeEscaper.Replace(filter.Action)+"%")
	default:
		where = append(where, "action = ?")
		args = append(args, filter.Action)
	}
	if filter.BeforeID > 0 {
		where = append(where, "id < ?")
		args = append(args, filter.BeforeID)
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultListLimit
	}
	limit = min(limit, MaxListLimit)

	query := "SELECT id, server_id, actor, action, summary, created_at FROM activity_log"
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY id DESC LIMIT ?"
	return query, append(args, limit)
}

// DeleteByServer removes all entries of one server. Calling it is optional: the
// log may also keep the history of deleted servers. An empty serverID is
// rejected so that manager-wide entries cannot be wiped by accident.
func (s *Store) DeleteByServer(ctx context.Context, serverID string) error {
	if serverID == "" {
		return errors.New("delete activity: empty server id")
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM activity_log WHERE server_id = ?`, serverID); err != nil {
		return fmt.Errorf("delete activity of server %s: %w", serverID, err)
	}
	return nil
}

// Prune removes all but the newest entries allowed by the retention cap and
// returns the number of entries deleted.
func (s *Store) Prune(ctx context.Context) (int64, error) {
	// The subquery yields the newest entry beyond the cap, or NULL, which
	// matches nothing, while the log is within bounds.
	const query = `DELETE FROM activity_log WHERE id <=
		(SELECT id FROM activity_log ORDER BY id DESC LIMIT 1 OFFSET ?)`
	result, err := s.db.ExecContext(ctx, query, s.maxEntries)
	if err != nil {
		return 0, fmt.Errorf("prune activity log: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("prune activity log: %w", err)
	}
	return n, nil
}

// sanitize turns s into a single trimmed line of valid UTF-8 of at most limit
// bytes. Runs of white space and control characters collapse into one space,
// and bidirectional control characters, which could reorder the surrounding
// text in the UI, are removed. A truncated result ends with an ellipsis.
func sanitize(s string, limit int) string {
	s = strings.ToValidUTF8(s, string(utf8.RuneError))
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Bidi_Control, r):
			return -1
		case unicode.IsControl(r):
			return ' '
		default:
			return r
		}
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= limit {
		return s
	}
	cut := limit - len(ellipsis)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimRight(s[:cut], " ") + ellipsis
}
