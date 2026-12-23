// Command server runs the OpenTTD Server Manager.
package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/api"
	"openttd-server-manager/internal/auth"
	"openttd-server-manager/internal/backup"
	"openttd-server-manager/internal/bananas"
	"openttd-server-manager/internal/config"
	"openttd-server-manager/internal/db"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/newgrf"
	"openttd-server-manager/internal/openttd/versions"
	"openttd-server-manager/internal/server"
	"openttd-server-manager/internal/updates"
	"openttd-server-manager/internal/webhooks"
	"openttd-server-manager/internal/ws"
	"openttd-server-manager/web"
)

// version is set at build time with -ldflags "-X main.version=...".
var version string

// defaultUpdateRepo is the GitHub "owner/repo" checked for newer releases
// unless UPDATE_CHECK_REPO names another. It is set at build time with
// -ldflags "-X main.defaultUpdateRepo=...".
var defaultUpdateRepo string

const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 2 * time.Minute
	pruneInterval     = time.Hour

	// Shutdown budget per stage. The manager gets the largest share: it has to
	// stop the OpenTTD processes, killing those that take too long.
	httpShutdownTimeout    = 10 * time.Second
	hubShutdownTimeout     = 5 * time.Second
	managerShutdownTimeout = 45 * time.Second
	schedulerStopTimeout   = 5 * time.Second
	webhookShutdownTimeout = 5 * time.Second
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// After the first signal, restore the default behaviour so that a second
	// one terminates the process immediately.
	context.AfterFunc(ctx, stop)

	if len(os.Args) > 1 {
		if err := runCommand(ctx, os.Args[1:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		return
	}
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

	// Shutdown stops the HTTP server, the hub, the backup scheduler and the
	// server manager. Deferred calls then run in reverse order: the pending
	// webhook deliveries are made, the NewGRF library is closed, the session
	// pruning ends, the event bus is closed and finally the database.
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
	var setupToken string
	needsSetup, err := authSvc.NeedsSetup(ctx)
	if err != nil {
		return fmt.Errorf("check setup status: %w", err)
	}
	if needsSetup {
		setupToken, err = generateSetupToken()
		if err != nil {
			return fmt.Errorf("generate setup token: %w", err)
		}
		logger.Info("first-run setup required — use this one-time token to create the admin account", "setupToken", setupToken)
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

	grfStore, err := newgrf.NewStore(cfg.NewGRFsDir())
	if err != nil {
		return fmt.Errorf("open newgrf library: %w", err)
	}
	defer func() {
		if closeErr := grfStore.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()
	backupStore, err := backup.NewStore(conn, cfg.BackupsDir(), logger)
	if err != nil {
		return fmt.Errorf("create backup store: %w", err)
	}
	webhookStore, err := webhooks.NewStore(conn)
	if err != nil {
		return fmt.Errorf("create webhook store: %w", err)
	}

	// Probed once: it names the default release for the version manager and
	// decides the flavor of the servers that run the default binary.
	defaultVersion := defaultOpenTTDVersion(ctx, cfg.OpenTTDBin, logger)
	versionOpts := versions.Options{
		Dir:            cfg.VersionsDir(),
		DefaultVersion: defaultVersion,
		BundledDir:     bundledDir(ctx, cfg.OpenTTDBundledDir, defaultVersion, logger),
		GitHubToken:    cfg.GitHubToken,
		Logger:         logger,
	}
	// linux/arm64 builds of OpenTTD and JGRPP are published as the arm64-builds
	// release of this project's repository, unless ARM64_BUILDS_REPO names another.
	if arm64Repo := cmp.Or(cfg.ARM64BuildsRepo, defaultUpdateRepo); arm64Repo != "" {
		versionOpts.ARM64BaseURL = "https://api.github.com/repos/" + arm64Repo
	}
	versionManager, err := versions.NewManager(versionOpts)
	if err != nil {
		return fmt.Errorf("create openttd version manager: %w", err)
	}
	// Before LoadExisting, which pins the servers to the installed release.
	// Without it, they keep following the default binary.
	if _, err := versionManager.SeedBundled(ctx); err != nil {
		logger.Warn("could not install the bundled openttd release; servers keep following the default binary",
			"dir", cfg.OpenTTDBundledDir, "error", err)
	}

	manager, err := server.NewManager(server.Options{
		Config: cfg, DB: conn, Bus: bus, Logger: logger, Activity: activityStore,
		NewGRFs: grfStore, Backups: backupStore, Versions: versionManager,
		DefaultVersion: defaultVersion,
	})
	if err != nil {
		return fmt.Errorf("create server manager: %w", err)
	}
	// Subscribed before anything can happen, and shut down after the manager, so
	// that the events of the shutdown are delivered too.
	dispatcher, err := webhooks.NewDispatcher(webhooks.DispatcherOptions{
		Store: webhookStore, Bus: bus, ServerName: manager.ServerName, Logger: logger,
	})
	if err != nil {
		return fmt.Errorf("start webhook dispatcher: %w", err)
	}
	defer shutdownDispatcher(dispatcher, logger)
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
		Config:     cfg,
		WebSocket:  hub,
		WebFS:      webFS,
		Auth:       authSvc,
		SetupToken: setupToken,
		Servers:    manager,
		Webhooks:   &webhookService{Store: webhookStore, dispatcher: dispatcher, bus: bus},
		Bananas:    bananas.NewClient(bananas.Options{Logger: logger}),
		Updates: updates.NewChecker(updates.Options{
			CurrentVersion: build,
			Repo:           cmp.Or(cfg.UpdateCheckRepo, defaultUpdateRepo),
			Disabled:       cfg.DisableUpdateCheck,
			GitHubToken:    cfg.GitHubToken,
			Logger:         logger,
		}),
		Version: build,
		Logger:  logger,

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

	// The scheduler is stopped by shutdown, before the manager.
	scheduler := backup.NewScheduler(backupStore, manager, logger)
	schedulerCtx, cancelScheduler := context.WithCancel(ctx)
	stopScheduler := func() {
		cancelScheduler() // a running backup leaves nothing behind
		scheduler.Wait()
	}
	defer stopScheduler()
	scheduler.Start(schedulerCtx)

	// Only now that the manager is reachable, and sure to be shut down below,
	// are processes launched. A server that fails to start must not take the
	// manager down.
	if err := manager.StartAutoStartServers(ctx); err != nil {
		logger.Error("auto start servers", "error", err)
	}

	select {
	case err := <-serveErr:
		return errors.Join(fmt.Errorf("serve http: %w", err), shutdown(httpServer, hub, stopScheduler, manager))
	case <-ctx.Done():
		logger.Info("shutting down")
		if err := shutdown(httpServer, hub, stopScheduler, manager); err != nil {
			return err
		}
		if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve http: %w", err)
		}
		return nil
	}
}

// generateSetupToken returns a random 192-bit URL-safe token required to claim
// the initial administrator account on first launch.
func generateSetupToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// defaultOpenTTDVersion returns the release of the default OpenTTD binary, empty
// if it cannot be told.
func defaultOpenTTDVersion(ctx context.Context, bin string, logger *slog.Logger) string {
	release, err := api.ProbeOpenTTDVersion(ctx, bin)
	if err != nil {
		logger.Warn("determine default openttd version", "binary", bin, "error", err)
	}
	return release
}

// bundledDir returns dir if it holds the release of the default binary, which
// the version manager then installs from there; else "". OPENTTD_BIN may name
// another binary than the bundled one, whose release must not be installed
// under the default version.
func bundledDir(ctx context.Context, dir, defaultVersion string, logger *slog.Logger) string {
	if dir == "" || defaultVersion == "" {
		return ""
	}
	release, err := api.ProbeOpenTTDVersion(ctx, filepath.Join(dir, "openttd"))
	if err != nil {
		logger.Warn("determine bundled openttd version", "dir", dir, "error", err)
		return ""
	}
	if release != defaultVersion {
		logger.Info("the bundled openttd release is not the default one; it is not installed",
			"dir", dir, "bundledVersion", release, "defaultVersion", defaultVersion)
		return ""
	}
	return dir
}

// shutdown stops the HTTP server, then the WebSocket hub, whose hijacked
// connections http.Server.Shutdown does not track, then the backup scheduler and
// finally the OpenTTD servers. Every stage runs, with its own time limit, even
// if one before it failed.
func shutdown(httpServer *http.Server, hub *ws.Hub, stopScheduler func(), manager *server.Manager) error {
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
		stage(schedulerStopTimeout, func(ctx context.Context) error {
			stopped := make(chan struct{})
			go func() {
				defer close(stopped)
				stopScheduler()
			}()
			select {
			case <-stopped:
				return nil
			case <-ctx.Done():
				return fmt.Errorf("stop backup scheduler: %w", ctx.Err())
			}
		}),
		stage(managerShutdownTimeout, manager.Shutdown),
	)
}

// shutdownDispatcher makes the pending webhook deliveries. Giving up on them is
// no failure of the manager.
func shutdownDispatcher(dispatcher *webhooks.Dispatcher, logger *slog.Logger) {
	ctx, cancel := context.WithTimeout(context.Background(), webhookShutdownTimeout)
	defer cancel()
	if err := dispatcher.Shutdown(ctx); err != nil {
		logger.Warn("dropped pending webhook deliveries", "error", err)
	}
}

// webhookService is the webhook store of the API: it announces changes, and has
// the dispatcher send test deliveries.
type webhookService struct {
	*webhooks.Store
	dispatcher *webhooks.Dispatcher
	bus        *events.Bus
}

var _ api.WebhookService = (*webhookService)(nil)

// changed announces that a webhook was added, changed or removed.
func (s *webhookService) changed(id string) {
	s.bus.Publish(events.Event{Type: events.TypeWebhooksChanged, Data: map[string]string{"id": id}})
}

// Create implements api.WebhookService.
func (s *webhookService) Create(ctx context.Context, req webhooks.CreateRequest) (webhooks.Webhook, error) {
	hook, err := s.Store.Create(ctx, req)
	if err == nil {
		s.changed(hook.ID)
	}
	return hook, err
}

// Update implements api.WebhookService.
func (s *webhookService) Update(ctx context.Context, id string, req webhooks.UpdateRequest) (webhooks.Webhook, error) {
	hook, err := s.Store.Update(ctx, id, req)
	if err == nil {
		s.changed(id)
	}
	return hook, err
}

// Delete implements api.WebhookService.
func (s *webhookService) Delete(ctx context.Context, id string) error {
	err := s.Store.Delete(ctx, id)
	if err == nil {
		s.changed(id)
	}
	return err
}

// SendTest implements api.WebhookService. The dispatcher announces the recorded
// outcome itself.
func (s *webhookService) SendTest(ctx context.Context, id string) (webhooks.TestResult, error) {
	return s.dispatcher.SendTest(ctx, id)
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
