package main

import (
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"openttd-server-manager/internal/auth"
	"openttd-server-manager/internal/db"
)

func TestResetTwoFactor(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "manager.db")
	if err := resetTwoFactor(t.Context(), path, "admin", io.Discard); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing database: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a database was created: %v", err)
	}

	// The manager keeps running, and its database open, meanwhile.
	conn, err := db.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()
	if err := db.Migrate(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	service, err := auth.NewService(conn, auth.Options{
		Logger:     slog.New(slog.DiscardHandler),
		HashParams: &auth.ArgonParams{Memory: 64, Time: 1, Threads: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	const password = "correct horse battery"
	user, err := service.SetupAdmin(t.Context(), "admin", password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(t.Context(), `UPDATE users SET totp_secret = 'GEZDGNBVGY3TQOJQ' WHERE id = ?`, user.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Login(t.Context(), "admin", password, ""); !errors.Is(err, auth.ErrCodeRequired) {
		t.Fatalf("login before the reset: %v", err)
	}

	if err := resetTwoFactor(t.Context(), path, "nobody", io.Discard); !errors.Is(err, auth.ErrUserNotFound) {
		t.Errorf("unknown user: %v", err)
	}
	var out strings.Builder
	if err := resetTwoFactor(t.Context(), path, "admin", &out); err != nil || !strings.Contains(out.String(), "is off") {
		t.Errorf("reset = %v, output %q", err, out.String())
	}
	if _, err := service.Login(t.Context(), "admin", password, ""); err != nil {
		t.Errorf("login after the reset: %v", err)
	}
}

func TestRunCommandRejectsUnknownArguments(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"reset2fa", "admin"}, {"reset-2fa"}, {"reset-2fa", "a", "b"}, {"--help"}} {
		if err := runCommand(t.Context(), args, io.Discard); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Errorf("runCommand(%v) = %v", args, err)
		}
	}
}
