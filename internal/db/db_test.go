package db

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// appliedVersions lists the applied migrations in lexical order.
const appliedVersions = "SELECT group_concat(version) FROM (SELECT version FROM schema_migrations ORDER BY version)"

func openTest(t *testing.T, path string) *sql.DB {
	t.Helper()
	conn, err := Open(t.Context(), path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return conn
}

func queryString(t *testing.T, conn *sql.DB, query string) string {
	t.Helper()
	var s string
	if err := conn.QueryRowContext(t.Context(), query).Scan(&s); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return s
}

func mustExec(t *testing.T, conn *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := conn.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func TestOpenAppliesPragmas(t *testing.T) {
	// Characters that are special in a DSN or URI must survive.
	dir := filepath.Join(t.TempDir(), "my data #1 %20")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "test.db")
	conn := openTest(t, path)

	for pragma, want := range map[string]string{"journal_mode": "wal", "foreign_keys": "1", "busy_timeout": "5000"} {
		if got := queryString(t, conn, "PRAGMA "+pragma); got != want {
			t.Errorf("%s = %q, want %q", pragma, got, want)
		}
	}
	if got := conn.Stats().MaxOpenConnections; got != 1 {
		t.Errorf("MaxOpenConnections = %d, want 1", got)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("database file not at the requested path: %v", err)
	}
}

func TestOpenErrors(t *testing.T) {
	if _, err := Open(t.Context(), ""); err == nil {
		t.Error("empty path: expected an error")
	}
	if _, err := Open(t.Context(), filepath.Join(t.TempDir(), "missing", "x.db")); err == nil {
		t.Error("missing parent directory: expected an error")
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")

	first, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Migrate(t.Context(), first); err != nil {
			t.Fatalf("Migrate: %v", err)
		}
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	// Re-opening an already migrated database must work too.
	conn := openTest(t, path)
	if err := Migrate(t.Context(), conn); err != nil {
		t.Fatalf("Migrate after reopen: %v", err)
	}
	if got := queryString(t, conn, appliedVersions); got != "001_initial,002_activity_log,003_backups_webhooks,004_openttd_version,005_public_status,006_stats,007_two_factor,008_user_language,009_admin_access" {
		t.Errorf("applied versions = %q", got)
	}
	for _, table := range []string{"users", "sessions", "servers", "activity_log", "backup_schedules", "webhooks"} {
		queryString(t, conn, "SELECT COUNT(*) FROM "+table)
	}
}

// A database created before the activity log existed must be upgraded in place.
func TestMigrateAddsActivityLog(t *testing.T) {
	conn := openTest(t, Memory)
	initial, err := migrationFiles.ReadFile("migrations/001_initial.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(t.Context(), conn, fstest.MapFS{"001_initial.sql": {Data: initial}}); err != nil {
		t.Fatalf("migrate to 001: %v", err)
	}
	const insertServer = `INSERT INTO servers (id, name, game_port, admin_port, created_at, updated_at) VALUES ('a', 'x', 3979, 14000, 'now', 'now')`
	mustExec(t, conn, insertServer)
	mustExec(t, conn, `INSERT INTO users (id, username, password_hash, created_at, updated_at) VALUES ('u', 'admin', 'x', 'now', 'now')`)

	if err := Migrate(t.Context(), conn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	// Existing accounts keep signing in with the password alone.
	if got := queryString(t, conn, "SELECT COUNT(*) FROM users WHERE totp_secret = '' AND totp_pending_secret = ''"); got != "1" {
		t.Errorf("users without two-factor authentication after upgrade = %s, want 1", got)
	}
	if got := queryString(t, conn, appliedVersions); got != "001_initial,002_activity_log,003_backups_webhooks,004_openttd_version,005_public_status,006_stats,007_two_factor,008_user_language,009_admin_access" {
		t.Errorf("applied versions = %q", got)
	}
	if got := queryString(t, conn, "SELECT COUNT(*) FROM servers"); got != "1" {
		t.Errorf("servers after upgrade = %s, want 1", got)
	}
	if got := queryString(t, conn,
		"SELECT tbl_name FROM sqlite_master WHERE type = 'index' AND name = 'idx_activity_log_server_id_id'"); got != "activity_log" {
		t.Errorf("index table = %q", got)
	}

	mustExec(t, conn, `INSERT INTO activity_log (action, summary, created_at) VALUES ('a', 's', 'now')`)
	if got := queryString(t, conn, "SELECT id || '|' || server_id || '|' || actor FROM activity_log"); got != "1||system" {
		t.Errorf("defaults = %q", got)
	}
	// AUTOINCREMENT: the ID of a deleted entry is never handed out again, which
	// keeps pagination cursors stable.
	mustExec(t, conn, `DELETE FROM activity_log`)
	mustExec(t, conn, `INSERT INTO activity_log (action, summary, created_at) VALUES ('a', 's', 'now')`)
	if got := queryString(t, conn, "SELECT id FROM activity_log"); got != "2" {
		t.Errorf("id after delete = %s, want 2", got)
	}
}

func TestForeignKeyCascade(t *testing.T) {
	conn := openTest(t, Memory)
	if err := Migrate(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	const now = "2026-12-03T12:00:00Z"
	mustExec(t, conn, `INSERT INTO users (id, username, password_hash, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		"u1", "admin", "hash", now, now)
	mustExec(t, conn, `INSERT INTO sessions (id, user_id, token_hash, expires_at, created_at) VALUES (?, ?, ?, ?, ?)`,
		"s1", "u1", "token", now, now)

	if _, err := conn.ExecContext(t.Context(),
		`INSERT INTO sessions (id, user_id, token_hash, expires_at, created_at) VALUES (?, ?, ?, ?, ?)`,
		"s2", "ghost", "other", now, now); err == nil {
		t.Error("session for an unknown user was accepted")
	}
	if got := queryString(t, conn, "SELECT role FROM users"); got != "admin" {
		t.Errorf("default role = %q", got)
	}

	mustExec(t, conn, `DELETE FROM users WHERE id = ?`, "u1")
	if got := queryString(t, conn, "SELECT COUNT(*) FROM sessions"); got != "0" {
		t.Errorf("sessions after cascade = %s, want 0", got)
	}
}

func TestServerPortsAreUnique(t *testing.T) {
	conn := openTest(t, Memory)
	if err := Migrate(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	const insert = `INSERT INTO servers (id, name, game_port, admin_port, created_at, updated_at) VALUES (?, 'x', ?, ?, 'now', 'now')`
	mustExec(t, conn, insert, "a", 3979, 3977)
	for name, args := range map[string][]any{
		"game port":  {"b", 3979, 4000},
		"admin port": {"c", 4001, 3977},
	} {
		if _, err := conn.ExecContext(t.Context(), insert, args...); err == nil {
			t.Errorf("duplicate %s was accepted", name)
		}
	}
}

func TestFailedMigrationRollsBack(t *testing.T) {
	conn := openTest(t, Memory)
	files := fstest.MapFS{
		"001_ok.sql":     {Data: []byte("CREATE TABLE a (id INTEGER);")},
		"002_broken.sql": {Data: []byte("CREATE TABLE b (id INTEGER); THIS IS NOT SQL;")},
	}
	err := migrate(t.Context(), conn, files)
	if err == nil || !strings.Contains(err.Error(), "002_broken") {
		t.Fatalf("err = %v, want a failure naming 002_broken", err)
	}
	if got := queryString(t, conn, "SELECT group_concat(version) FROM schema_migrations"); got != "001_ok" {
		t.Errorf("applied versions = %q", got)
	}
	if got := queryString(t, conn, "SELECT COUNT(*) FROM sqlite_master WHERE name = 'b'"); got != "0" {
		t.Error("partial migration was not rolled back")
	}
}
