package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"

	"openttd-server-manager/internal/auth"
	"openttd-server-manager/internal/config"
	"openttd-server-manager/internal/db"
)

const resetTwoFactorCommand = "reset-2fa"

// runCommand runs a maintenance command instead of the server. It may run next
// to a running manager, for example through "docker exec". Unknown commands are
// an error, so that a typo never starts a second manager on the same data.
func runCommand(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 2 || args[0] != resetTwoFactorCommand {
		return errors.New("usage: openttd-manager [" + resetTwoFactorCommand + " <username>]")
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	return resetTwoFactor(ctx, cfg.DBPath(), args[1], out)
}

// resetTwoFactor lets a user who lost both the authenticator app and the
// recovery codes sign in with the password alone.
func resetTwoFactor(ctx context.Context, dbPath, username string, out io.Writer) (err error) {
	// Opening a missing database would create it.
	if _, err := os.Stat(dbPath); err != nil {
		return fmt.Errorf("find database: %w", err)
	}
	conn, err := db.Open(ctx, dbPath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() {
		if closeErr := conn.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close database: %w", closeErr))
		}
	}()
	if err := db.Migrate(ctx, conn); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	service, err := auth.NewService(conn, auth.Options{Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		return fmt.Errorf("create auth service: %w", err)
	}
	if err := service.ResetTwoFactor(ctx, username); err != nil {
		return fmt.Errorf("user %q: %w", username, err)
	}
	if _, err := fmt.Fprintf(out, "Two-factor authentication of %q is off: sign in with the password, then enable it again.\n", username); err != nil {
		return fmt.Errorf("write result: %w", err)
	}
	return nil
}
