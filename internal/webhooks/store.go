package webhooks

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxNameRunes     = 80
	maxURLBytes      = 2048
	maxSecretBytes   = 256
	maxEvents        = 50
	maxEventBytes    = 64
	maxServerIDBytes = 128
	maxErrorBytes    = 500
)

// timeLayout is RFC 3339 with a fixed number of fraction digits, so that the
// lexical order of stored UTC timestamps is their chronological order.
const timeLayout = "2006-01-02T15:04:05.000000000Z07:00"

const selectColumns = `SELECT id, name, url, secret, format, events, server_id, enabled,
	last_status, last_error, last_sent_at, created_at, updated_at FROM webhooks`

// record is a webhook together with its secret. It never leaves the package.
type record struct {
	Webhook
	secret string
}

// Store reads and writes the webhooks table. It is safe for concurrent use.
//
// The database has a single connection, so no method may issue a query while it
// holds open rows.
type Store struct {
	db *sql.DB
}

// NewStore creates a store on a migrated database.
func NewStore(db *sql.DB) (*Store, error) {
	if db == nil {
		return nil, errors.New("new webhook store: nil database")
	}
	return &Store{db: db}, nil
}

// List returns all webhooks, newest first. The slice is never nil.
func (s *Store) List(ctx context.Context) ([]Webhook, error) {
	records, err := s.query(ctx, selectColumns+` ORDER BY created_at DESC, id ASC`)
	if err != nil {
		return []Webhook{}, fmt.Errorf("list webhooks: %w", err)
	}
	hooks := make([]Webhook, 0, len(records))
	for _, r := range records {
		hooks = append(hooks, r.Webhook)
	}
	return hooks, nil
}

// Get returns one webhook, or ErrNotFound.
func (s *Store) Get(ctx context.Context, id string) (Webhook, error) {
	r, err := s.getRecord(ctx, id)
	if err != nil {
		return Webhook{}, err
	}
	return r.Webhook, nil
}

func (s *Store) getRecord(ctx context.Context, id string) (record, error) {
	r, err := scanRecord(s.db.QueryRowContext(ctx, selectColumns+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return record{}, ErrNotFound
	}
	if err != nil {
		return record{}, fmt.Errorf("get webhook %s: %w", id, err)
	}
	return r, nil
}

// Create validates req and stores a new webhook.
func (s *Store) Create(ctx context.Context, req CreateRequest) (Webhook, error) {
	if req.Format == "" {
		req.Format = FormatGeneric
	}
	now := time.Now().UTC().Format(timeLayout)
	r := record{
		Webhook: Webhook{
			Name:      req.Name,
			URL:       req.URL,
			Format:    req.Format,
			Events:    req.Events,
			ServerID:  req.ServerID,
			Enabled:   req.Enabled == nil || *req.Enabled,
			CreatedAt: now,
			UpdatedAt: now,
		},
		secret: req.Secret,
	}
	if err := r.normalize(); err != nil {
		return Webhook{}, err
	}
	id, err := newID()
	if err != nil {
		return Webhook{}, fmt.Errorf("create webhook: %w", err)
	}
	r.ID = id
	events, err := json.Marshal(r.Events)
	if err != nil {
		return Webhook{}, fmt.Errorf("create webhook: encode events: %w", err)
	}
	const query = `INSERT INTO webhooks
		(id, name, url, secret, format, events, server_id, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	if _, err := s.db.ExecContext(ctx, query, r.ID, r.Name, r.URL, r.secret, r.Format,
		string(events), r.ServerID, r.Enabled, r.CreatedAt, r.UpdatedAt); err != nil {
		return Webhook{}, fmt.Errorf("create webhook: %w", err)
	}
	return r.Webhook, nil
}

// Update applies the non-nil fields of req to a webhook.
func (s *Store) Update(ctx context.Context, id string, req UpdateRequest) (hook Webhook, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Webhook{}, fmt.Errorf("update webhook %s: %w", id, err)
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("update webhook %s: rollback: %w", id, rbErr))
		}
	}()

	r, err := scanRecord(tx.QueryRowContext(ctx, selectColumns+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Webhook{}, ErrNotFound
	}
	if err != nil {
		return Webhook{}, fmt.Errorf("update webhook %s: %w", id, err)
	}
	assign(&r.Name, req.Name)
	assign(&r.URL, req.URL)
	assign(&r.secret, req.Secret)
	assign(&r.Format, req.Format)
	assign(&r.Events, req.Events)
	assign(&r.ServerID, req.ServerID)
	assign(&r.Enabled, req.Enabled)
	if err := r.normalize(); err != nil {
		return Webhook{}, err
	}
	r.UpdatedAt = time.Now().UTC().Format(timeLayout)
	events, err := json.Marshal(r.Events)
	if err != nil {
		return Webhook{}, fmt.Errorf("update webhook %s: encode events: %w", id, err)
	}
	const query = `UPDATE webhooks SET name = ?, url = ?, secret = ?, format = ?, events = ?,
		server_id = ?, enabled = ?, updated_at = ? WHERE id = ?`
	if _, err := tx.ExecContext(ctx, query, r.Name, r.URL, r.secret, r.Format, string(events),
		r.ServerID, r.Enabled, r.UpdatedAt, id); err != nil {
		return Webhook{}, fmt.Errorf("update webhook %s: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return Webhook{}, fmt.Errorf("update webhook %s: commit: %w", id, err)
	}
	return r.Webhook, nil
}

// assign overwrites dst if a new value was given.
func assign[T any](dst, src *T) {
	if src != nil {
		*dst = *src
	}
}

// Delete removes a webhook, or returns ErrNotFound.
func (s *Store) Delete(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM webhooks WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete webhook %s: %w", id, err)
	}
	return requireRow(result, "delete webhook "+id)
}

// RecordDelivery stores the outcome of the latest delivery of a webhook. A
// statusCode of 0 means no response was received; errMsg is empty on success.
func (s *Store) RecordDelivery(ctx context.Context, id string, statusCode int, errMsg string, sentAt time.Time) error {
	const query = `UPDATE webhooks SET last_status = ?, last_error = ?, last_sent_at = ? WHERE id = ?`
	result, err := s.db.ExecContext(ctx, query,
		statusCode, truncate(errMsg, maxErrorBytes), sentAt.UTC().Format(timeLayout), id)
	if err != nil {
		return fmt.Errorf("record delivery of webhook %s: %w", id, err)
	}
	return requireRow(result, "record delivery of webhook "+id)
}

// listMatching returns the enabled webhooks, including their secrets, that
// select action on the server serverID.
func (s *Store) listMatching(ctx context.Context, serverID, action string) ([]record, error) {
	records, err := s.query(ctx,
		selectColumns+` WHERE enabled = 1 AND (server_id = '' OR server_id = ?)
		ORDER BY created_at ASC, id ASC`, serverID)
	if err != nil {
		return nil, fmt.Errorf("list webhooks matching %s: %w", action, err)
	}
	return slices.DeleteFunc(records, func(r record) bool { return !MatchesEvent(r.Events, action) }), nil
}

func (s *Store) query(ctx context.Context, query string, args ...any) (records []record, err error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("close rows: %w", cerr))
		}
	}()
	for rows.Next() {
		r, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	return records, rows.Err()
}

func scanRecord(row interface{ Scan(...any) error }) (record, error) {
	var r record
	var events string
	if err := row.Scan(&r.ID, &r.Name, &r.URL, &r.secret, &r.Format, &events, &r.ServerID, &r.Enabled,
		&r.LastStatus, &r.LastError, &r.LastSentAt, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return record{}, fmt.Errorf("scan webhook: %w", err)
	}
	if err := json.Unmarshal([]byte(events), &r.Events); err != nil {
		return record{}, fmt.Errorf("webhook %s: decode events: %w", r.ID, err)
	}
	if r.Events == nil {
		r.Events = []string{}
	}
	r.HasSecret = r.secret != ""
	return r, nil
}

func requireRow(result sql.Result, op string) error {
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// normalize trims and validates the configurable fields of r. Error messages
// never repeat URLs or secrets, which may contain credentials.
func (r *record) normalize() error {
	r.Name = strings.TrimSpace(r.Name)
	switch {
	case r.Name == "":
		return invalid("name is required")
	case !clean(r.Name):
		return invalid("name contains invalid characters")
	case utf8.RuneCountInString(r.Name) > maxNameRunes:
		return invalid("name exceeds %d characters", maxNameRunes)
	}

	r.URL = strings.TrimSpace(r.URL)
	if err := validateURL(r.URL); err != nil {
		return err
	}

	switch r.Format {
	case FormatGeneric, FormatDiscord, FormatSlack:
	default:
		return invalid("format must be %q, %q or %q", FormatGeneric, FormatDiscord, FormatSlack)
	}

	if len(r.Events) == 0 {
		return invalid("at least one event is required")
	}
	if len(r.Events) > maxEvents {
		return invalid("at most %d events are allowed", maxEvents)
	}
	events := make([]string, 0, len(r.Events))
	for _, e := range r.Events {
		if !validEvent(e) {
			return invalid("events must be %q or consist of a-z, 0-9, '_' and '.'", eventAll)
		}
		if !slices.Contains(events, e) {
			events = append(events, e)
		}
	}
	r.Events = events

	r.ServerID = strings.TrimSpace(r.ServerID)
	if len(r.ServerID) > maxServerIDBytes || !clean(r.ServerID) {
		return invalid("invalid server id")
	}

	if len(r.secret) > maxSecretBytes {
		return invalid("secret exceeds %d bytes", maxSecretBytes)
	}
	if !clean(r.secret) {
		return invalid("secret contains invalid characters")
	}
	r.HasSecret = r.secret != ""
	return nil
}

func validateURL(raw string) error {
	if raw == "" {
		return invalid("url is required")
	}
	if len(raw) > maxURLBytes {
		return invalid("url exceeds %d bytes", maxURLBytes)
	}
	if !clean(raw) {
		return invalid("url contains invalid characters")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return invalid("url cannot be parsed")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return invalid("url must use http or https")
	}
	if u.Hostname() == "" {
		return invalid("url must have a host")
	}
	if u.User != nil {
		return invalid("url must not contain user credentials")
	}
	return nil
}

func validEvent(e string) bool {
	if e == eventAll {
		return true
	}
	if e == "" || len(e) > maxEventBytes {
		return false
	}
	return strings.IndexFunc(e, func(c rune) bool {
		return (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' && c != '.'
	}) < 0
}

// clean reports whether s is valid UTF-8 without control characters.
func clean(s string) bool {
	return utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidInput, fmt.Sprintf(format, args...))
}

// truncate shortens s to at most limit bytes without splitting a rune.
func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	const ellipsis = "…"
	cut := limit - len(ellipsis)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + ellipsis
}

func newID() (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate id: %w", err)
	}
	return "wh_" + hex.EncodeToString(b), nil
}
