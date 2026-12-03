// Package db opens the SQLite database and applies the embedded migrations.
package db

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure Go SQLite driver, registered as "sqlite"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Memory is the path that opens a private in-memory database.
const Memory = ":memory:"

// Open opens the SQLite database at dbPath, creating the file if needed.
//
// The pool is limited to a single connection, which serialises all access and
// avoids SQLITE_BUSY write contention. As a consequence, code holding a
// transaction or an open *sql.Rows must not issue another query on the *sql.DB.
func Open(ctx context.Context, dbPath string) (*sql.DB, error) {
	if dbPath == "" {
		return nil, errors.New("open database: empty path")
	}
	dsn, err := dataSourceName(dbPath)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database %q: %w", dbPath, err)
	}
	conn.SetMaxOpenConns(1)
	conn.SetMaxIdleConns(1)
	conn.SetConnMaxLifetime(0)
	conn.SetConnMaxIdleTime(0)

	if err := conn.PingContext(ctx); err != nil {
		return nil, errors.Join(fmt.Errorf("connect to database %q: %w", dbPath, err), conn.Close())
	}
	return conn, nil
}

// dataSourceName builds a DSN whose pragmas are applied to every connection the
// pool ever creates, not only to the first one.
func dataSourceName(dbPath string) (string, error) {
	query := url.Values{
		// busy_timeout comes first so that switching to WAL can wait for locks.
		"_pragma": {"busy_timeout(5000)", "journal_mode(WAL)", "foreign_keys(ON)"},
		"_txlock": {"immediate"},
	}.Encode()

	if dbPath == Memory {
		return Memory + "?" + query, nil
	}
	abs, err := filepath.Abs(dbPath)
	if err != nil {
		return "", fmt.Errorf("resolve path %q: %w", dbPath, err)
	}
	// A file: URI escapes characters such as '?' and '#' that may occur in paths.
	slashed := filepath.ToSlash(abs)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed // Windows drive letter: file:///C:/...
	}
	uri := url.URL{Scheme: "file", Path: slashed, RawQuery: query}
	return uri.String(), nil
}

// Migrate applies all embedded migrations that have not been applied yet.
func Migrate(ctx context.Context, conn *sql.DB) error {
	sub, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return fmt.Errorf("open embedded migrations: %w", err)
	}
	return migrate(ctx, conn, sub)
}

// migrate applies the *.sql files of files in lexical order, each one in its
// own transaction together with its schema_migrations record.
func migrate(ctx context.Context, conn *sql.DB, files fs.FS) error {
	const createTable = `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    TEXT PRIMARY KEY,
		applied_at TEXT NOT NULL
	)`
	if _, err := conn.ExecContext(ctx, createTable); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		return fmt.Errorf("list migrations: %w", err)
	}
	slices.Sort(names)

	for _, name := range names {
		script, err := fs.ReadFile(files, name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}
		version := strings.TrimSuffix(path.Base(name), ".sql")
		if err := apply(ctx, conn, version, string(script)); err != nil {
			return fmt.Errorf("apply migration %s: %w", version, err)
		}
	}
	return nil
}

func apply(ctx context.Context, conn *sql.DB, version, script string) (err error) {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("rollback: %w", rbErr))
		}
	}()

	var count int
	row := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, version)
	if err := row.Scan(&count); err != nil {
		return fmt.Errorf("check version: %w", err)
	}
	if count > 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, script); err != nil {
		return fmt.Errorf("execute script: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
		version, time.Now().UTC().Format(time.RFC3339),
	); err != nil {
		return fmt.Errorf("record version: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
