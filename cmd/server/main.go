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
	"sync"
	"syscall"
	"time"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/api"
	"openttd-server-manager/internal/auth"
	"openttd-server-manager/internal/config"
	"openttd-server-manager/internal/db"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/server"
	"openttd-server-manager/internal/ws"
	"openttd-server-manager/web"
)

// version is set at build time with -ldflags "-X main.version=...".
var version string

const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 2 * time.Minute
	pruneInterval     = time.Hour

	// Shutdown budget per stage. The manager gets the largest share: it has to
	// stop the OpenTTD processes, killing those that take too long.
	httpShutdownTimeout    = 10 * time.Second
	hubShutdownTimeout     = 5 * time.Second
	managerShutdownTimeout = 25 * time.Second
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

	// Shutdown stops the HTTP server, the hub and the server manager. Deferred
	// calls then run in reverse order: the session pruning ends, the event bus
	// is closed and finally the database.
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

	authSvc, err := auth.NewService(conn, auth.Options{Logger: logger})
	if err != nil {
		return fmt.Errorf("create auth service: %w", err)
	}
	if err := authSvc.Bootstrap(ctx, cfg.AdminUser, cfg.AdminPassword); err != nil {
		return fmt.Errorf("bootstrap admin account from ADMIN_USER and ADMIN_PASSWORD: %w", err)
	}
	pruneSessions(ctx, authSvc, logger)
	pruneCtx, stopPruning := context.WithCancel(ctx)
	var pruning sync.WaitGroup
	pruning.Go(func() { pruneSessionsEvery(pruneCtx, pruneInterval, authSvc, logger) })
	defer func() {
		stopPruning()
		pruning.Wait()
	}()

	activityStore, err := activity.NewStore(conn, activity.Options{Logger: logger})
	if err != nil {
		return fmt.Errorf("create activity store: %w", err)
	}

	manager, err := server.NewManager(server.Options{Config: cfg, DB: conn, Bus: bus, Logger: logger, Activity: activityStore})
	if err != nil {
		return fmt.Errorf("create server manager: %w", err)
	}
	if err := manager.LoadExisting(ctx); err != nil {
		return fmt.Errorf("load existing servers: %w", err)
	}

	hub, err := ws.NewHub(ws.Options{
		Bus:      bus,
		Snapshot: manager,
		Commands: &commandAdapter{runner: manager, logger: logger},
		Chat:     &chatAdapter{manager: manager, logger: logger},
		Version:  build,
		Logger:   logger,

		SessionExtractor: webSocketSession,
		ActorExtractor:   webSocketActor,
	})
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
		Auth:      authSvc,
		Servers:   manager,
		Version:   build,
		Logger:    logger,

		SessionDisconnector: hub,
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

	// Only now that the manager is reachable, and sure to be shut down below,
	// are processes launched. A server that fails to start must not take the
	// manager down.
	if err := manager.StartAutoStartServers(ctx); err != nil {
		logger.Error("auto start servers", "error", err)
	}

	select {
	case err := <-serveErr:
		return errors.Join(fmt.Errorf("serve http: %w", err), shutdown(httpServer, hub, manager))
	case <-ctx.Done():
		logger.Info("shutting down")
		if err := shutdown(httpServer, hub, manager); err != nil {
			return err
		}
		if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve http: %w", err)
		}
		return nil
	}
}

// shutdown stops the HTTP server, then the WebSocket hub, whose hijacked
// connections http.Server.Shutdown does not track, and finally the OpenTTD
// servers. Every stage runs, with its own time limit, even if one before it
// failed.
func shutdown(httpServer *http.Server, hub *ws.Hub, manager *server.Manager) error {
	stage := func(timeout time.Duration, stop func(context.Context) error) error {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		return stop(ctx)
	}
	return errors.Join(
		stage(httpShutdownTimeout, func(ctx context.Context) error {
			if err := httpServer.Shutdown(ctx); err != nil {
				return errors.Join(fmt.Errorf("shut down http server: %w", err), httpServer.Close())
			}
			return nil
		}),
		stage(hubShutdownTimeout, func(ctx context.Context) error {
			err := hub.Shutdown(ctx)
			if errors.Is(err, context.DeadlineExceeded) {
				// A peer that never answers the close handshake, such as a
				// sleeping laptop, has been cut off. That is no failure.
				slog.Warn("dropped unresponsive websocket clients", "error", err)
				return nil
			}
			return err
		}),
		stage(managerShutdownTimeout, manager.Shutdown),
	)
}

// pruneSessions removes expired sessions. A failure is not fatal: expired
// sessions are rejected anyway.
func pruneSessions(ctx context.Context, authSvc *auth.Service, logger *slog.Logger) {
	n, err := authSvc.PruneExpiredSessions(ctx)
	switch {
	case err != nil && ctx.Err() == nil:
		logger.Warn("prune expired sessions", "error", err)
	case n > 0:
		logger.Debug("pruned expired sessions", "count", n)
	}
}

// pruneSessionsEvery prunes periodically until ctx is done.
func pruneSessionsEvery(ctx context.Context, interval time.Duration, authSvc *auth.Service, logger *slog.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pruneSessions(ctx, authSvc, logger)
		}
	}
}

// webSocketSession ties a WebSocket connection to the login session that
// authenticated its upgrade request, so that it ends with it.
func webSocketSession(r *http.Request) (sessionID string, expiresAt time.Time) {
	session, ok := auth.SessionFromContext(r.Context())
	if !ok {
		return "", time.Time{}
	}
	return session.TokenHash, session.ExpiresAt
}

// webSocketActor names the user who opened a WebSocket connection.
func webSocketActor(r *http.Request) string {
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		return ""
	}
	return user.Username
}

// commandAdapter runs the console commands of WebSocket clients on the server
// manager.
type commandAdapter struct {
	runner api.ServerService
	logger *slog.Logger
}

var _ ws.CommandHandler = (*commandAdapter)(nil)

// ExecuteConsoleCommand implements ws.CommandHandler. The returned errors are
// shown to clients, so internal details are only logged.
func (a *commandAdapter) ExecuteConsoleCommand(ctx context.Context, serverID, command string) ([]ws.RconLine, error) {
	output, err := a.runner.RunCommand(ctx, serverID, command)
	if err != nil {
		return nil, publicError(a.logger, consoleCommandFailure, serverID, err)
	}
	lines := make([]ws.RconLine, 0, len(output))
	for _, line := range output {
		lines = append(lines, ws.RconLine{Colour: line.Colour, Output: line.Output})
	}
	return lines, nil
}

// chatAdapter sends the chat messages of WebSocket clients through the server
// manager.
type chatAdapter struct {
	manager api.ServerService
	logger  *slog.Logger
}

var _ ws.ChatHandler = (*chatAdapter)(nil)

// SendChat implements ws.ChatHandler. The returned errors are shown to clients,
// so internal details are only logged.
func (a *chatAdapter) SendChat(ctx context.Context, serverID, actor string, req ws.ChatRequest) error {
	if actor != "" {
		ctx = server.WithActor(ctx, actor)
	}
	_, err := a.manager.SendChat(ctx, serverID, server.SendChatRequest{
		Scope:    req.Scope,
		TargetID: req.TargetID,
		Message:  req.Message,
	})
	if err != nil {
		return publicError(a.logger, chatFailure, serverID, err)
	}
	return nil
}

// failure words the errors of one kind of WebSocket request.
type failure struct {
	timedOut, cancelled, failed string // shown to clients
	operation                   string // logged
}

var (
	consoleCommandFailure = failure{
		timedOut:  "command timed out; it may still be executed",
		cancelled: "command cancelled",
		failed:    "command failed",
		operation: "run console command",
	}
	chatFailure = failure{
		timedOut:  "chat message timed out; it may still be delivered",
		cancelled: "chat message cancelled",
		failed:    "chat message failed",
		operation: "send chat message",
	}
)

// publicError turns an error of the server manager into one that can be shown to
// a WebSocket client. Internal errors are logged and replaced.
func publicError(logger *slog.Logger, f failure, serverID string, err error) error {
	_, code, message := api.DescribeServerError(err)
	if code != api.CodeInternal {
		return errors.New(message)
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New(f.timedOut)
	case errors.Is(err, context.Canceled):
		return errors.New(f.cancelled)
	}
	logger.Error(f.operation, "serverId", serverID, "error", err)
	return errors.New(f.failed)
}
