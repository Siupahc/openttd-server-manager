// Command server runs the OpenTTD Server Manager.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"openttd-server-manager/internal/api"
	"openttd-server-manager/internal/config"
	"openttd-server-manager/internal/db"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/ws"
	"openttd-server-manager/web"
)

// version is set at build time with -ldflags "-X main.version=...".
var version string

const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 2 * time.Minute
	shutdownTimeout   = 15 * time.Second
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// After the first signal, restore the default behaviour so that a second
	// one terminates the process immediately.
	context.AfterFunc(ctx, stop)

	if err := run(ctx); err != nil {
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}
}

// run serves until ctx is cancelled and then shuts down gracefully.
func run(ctx context.Context) (err error) {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.SlogLevel()}))
	slog.SetDefault(logger)
	build := cmp.Or(version, api.Version)
	logger.Info("starting openttd server manager", "version", build, "config", cfg)

	if err := cfg.EnsureDirs(); err != nil {
		return fmt.Errorf("prepare data directory: %w", err)
	}

	// Deferred calls run in reverse order: the hub is shut down first, then
	// the event bus is closed and finally the database.
	conn, err := db.Open(ctx, cfg.DBPath())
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

	bus := events.NewBus(logger)
	defer bus.Close()

	hub, err := ws.NewHub(ws.Options{Bus: bus, Version: build, Logger: logger})
	if err != nil {
		return fmt.Errorf("create websocket hub: %w", err)
	}

	webFS, err := web.DistFS()
	if err != nil {
		return fmt.Errorf("load web assets: %w", err)
	}
	apiServer, err := api.New(api.Options{
		Config:    cfg,
		WebSocket: hub,
		WebFS:     webFS,
		Version:   build,
		Logger:    logger,
	})
	if err != nil {
		return fmt.Errorf("create api server: %w", err)
	}

	httpServer := &http.Server{
		Handler:           apiServer.Handler(),
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen on %q: %w", cfg.ListenAddr, err)
	}
	logger.Info("listening", "addr", listener.Addr().String())

	serveErr := make(chan error, 1)
	go func() { serveErr <- httpServer.Serve(listener) }()

	select {
	case err := <-serveErr:
		return errors.Join(fmt.Errorf("serve http: %w", err), shutdown(httpServer, hub))
	case <-ctx.Done():
		logger.Info("shutting down")
		if err := shutdown(httpServer, hub); err != nil {
			return err
		}
		if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve http: %w", err)
		}
		return nil
	}
}

// shutdown stops the HTTP server and then the WebSocket hub, whose hijacked
// connections http.Server.Shutdown does not track.
func shutdown(httpServer *http.Server, hub *ws.Hub) error {
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	var errs []error
	if err := httpServer.Shutdown(ctx); err != nil {
		errs = append(errs, fmt.Errorf("shut down http server: %w", err), httpServer.Close())
	}
	if err := hub.Shutdown(ctx); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
