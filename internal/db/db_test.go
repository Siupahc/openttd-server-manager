package db

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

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
	if got := queryString(t, conn, "SELECT group_concat(version) FROM schema_migrations"); got != "001_initial" {
		t.Errorf("applied versions = %q", got)
	}
	for _, table := range []string{"users", "sessions", "servers"} {
		queryString(t, conn, "SELECT COUNT(*) FROM "+table)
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
