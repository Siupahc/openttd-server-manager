// Package api exposes the HTTP API, the WebSocket route and the embedded SPA.
package api

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"openttd-server-manager/internal/auth"
	"openttd-server-manager/internal/bananas"
	"openttd-server-manager/internal/config"
	"openttd-server-manager/internal/server"
	"openttd-server-manager/internal/updates"
)

// Version is the build version. Release builds override it with:
//
//	go build -ldflags "-X main.version=1.2.3" ./cmd/server
var Version = "0.1.0-dev"

// SessionDisconnector closes the long lived connections of a login session.
// *ws.Hub implements it.
type SessionDisconnector interface {
	// DisconnectSession takes the session's auth.SessionInfo.TokenHash.
	DisconnectSession(sessionID string)
}

// Options configures a Server. WebSocket, WebFS, Auth, Servers and Webhooks are
// required.
type Options struct {
	Config    config.Config
	WebSocket http.Handler
	WebFS     fs.FS
	Auth      *auth.Service
	// SetupToken, when non-empty, must be supplied to POST /api/v1/auth/setup
	// to create the initial administrator account.
	SetupToken string
	// SessionDisconnector is told about logouts. It defaults to WebSocket if
	// that implements it.
	SessionDisconnector SessionDisconnector
	// Servers is implemented by *server.Manager.
	Servers ServerService
	// Webhooks manages the outgoing webhooks.
	Webhooks WebhookService
	// Bananas reaches the online content service. Without it the BaNaNaS routes
	// answer 503.
	Bananas *bananas.Client
	// Updates looks for newer releases of the manager. Without it update checks
	// are reported as disabled.
	Updates *updates.Checker
	// LoginRateLimit limits login attempts; the zero value selects the defaults.
	LoginRateLimit LoginRateLimit
	// MaxUploadBytes is the largest savegame the servers accept, which sizes the
	// limit of upload bodies; zero or less selects saves.DefaultMaxUploadBytes.
	// It must not exceed what the server service accepts.
	MaxUploadBytes int64
	// Version defaults to the package variable Version.
	Version string
	Logger  *slog.Logger
}

// Server builds the HTTP handler of the manager.
type Server struct {
	cfg        config.Config
	version    string
	logger     *slog.Logger
	startedAt  time.Time
	openttd    *openttdProbe
	auth       *auth.Service
	setupToken string
	servers    ServerService
	webhooks   WebhookService
	bananas    *bananas.Client  // may be nil
	updates    *updates.Checker // may be nil
	logins     *rateLimiter
	setups     *rateLimiter
	sessions   SessionDisconnector // may be nil
	// uploadBodyLimit bounds the body of a savegame upload.
	uploadBodyLimit int64
	// trustedProxies may report client addresses in X-Forwarded-For.
	trustedProxies []netip.Prefix
	handler        http.Handler
}

// New creates a Server and registers its routes.
func New(opts Options) (*Server, error) {
	if opts.WebSocket == nil {
		return nil, errors.New("new api server: nil websocket handler")
	}
	if opts.WebFS == nil {
		return nil, errors.New("new api server: nil web filesystem")
	}
	if opts.Auth == nil {
		return nil, errors.New("new api server: nil auth service")
	}
	if opts.Servers == nil {
		return nil, errors.New("new api server: nil server service")
	}
	if opts.Webhooks == nil {
		return nil, errors.New("new api server: nil webhook service")
	}
	if opts.SessionDisconnector == nil {
		// Stays nil if the handler does not implement it.
		opts.SessionDisconnector, _ = opts.WebSocket.(SessionDisconnector)
	}
	if opts.Version == "" {
		opts.Version = Version
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	s := &Server{
		cfg:        opts.Config,
		version:    opts.Version,
		logger:     opts.Logger,
		startedAt:  time.Now(),
		openttd:    newOpenTTDProbe(opts.Config.OpenTTDBin, opts.Logger),
		auth:       opts.Auth,
		setupToken: strings.TrimSpace(opts.SetupToken),
		servers:    opts.Servers,
		webhooks:   opts.Webhooks,
		bananas:    opts.Bananas,
		updates:    opts.Updates,
		logins:     newRateLimiter(opts.LoginRateLimit),
		setups:     newRateLimiter(opts.LoginRateLimit),
		sessions:   opts.SessionDisconnector,

		uploadBodyLimit: uploadBodyLimit(opts.MaxUploadBytes),

		trustedProxies: slices.Clone(opts.Config.TrustedProxies),
	}

	mux := http.NewServeMux()
	s.registerRoutes(mux, opts.WebSocket)
	// Unknown API paths must never fall through to the SPA.
	mux.HandleFunc("/api", notFound)
	mux.HandleFunc("/api/", notFound)
	mux.Handle("/", newSPAHandler(opts.WebFS, s.logger))

	s.handler = s.logRequests(s.recoverPanics(mux))
	return s, nil
}

// Handler returns the root handler including middleware.
func (s *Server) Handler() http.Handler {
	return s.handler
}

func notFound(w http.ResponseWriter, _ *http.Request) {
	WriteError(w, http.StatusNotFound, CodeNotFound, "resource not found")
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	WriteError(w, http.StatusMethodNotAllowed, CodeMethodNotAllowed, "method not allowed")
}

// registerRoutes registers the API endpoints. Every other method on one of
// their paths is answered with a JSON 405 listing the supported ones.
func (s *Server) registerRoutes(mux *http.ServeMux, webSocket http.Handler) {
	allowed := make(map[string][]string)
	public := func(method, pattern string, handler http.Handler) {
		mux.Handle(method+" "+pattern, handler)
		allowed[pattern] = append(allowed[pattern], method)
		if method == http.MethodGet {
			allowed[pattern] = append(allowed[pattern], http.MethodHead) // implied by ServeMux
		}
	}
	requireAuth := s.auth.RequireAuth(unauthorized)
	protected := func(method, pattern string, handler http.Handler) {
		public(method, pattern, requireAuth(attributeActor(handler)))
	}
	f := func(h http.HandlerFunc) http.Handler { return h }

	public(http.MethodGet, "/api/health", f(s.handleHealth))
	public(http.MethodGet, "/api/v1/auth/status", f(s.handleAuthStatus))
	public(http.MethodPost, "/api/v1/auth/setup", f(s.handleSetup))
	public(http.MethodPost, "/api/v1/auth/login", f(s.handleLogin))
	public(http.MethodPost, "/api/v1/auth/logout", f(s.handleLogout))
	// Read-only and opt-in per server; see server.PublicServerStatus.
	public(http.MethodGet, "/api/v1/public/servers/{id}", f(s.handlePublicServerStatus))

	protected(http.MethodGet, "/api/v1/auth/me", f(s.handleMe))
	protected(http.MethodPatch, "/api/v1/auth/me", f(s.handleUpdateProfile))
	protected(http.MethodGet, "/api/v1/auth/2fa", f(s.handleTwoFactorStatus))
	protected(http.MethodPost, "/api/v1/auth/2fa/prepare", f(s.handlePrepareTwoFactor))
	protected(http.MethodPost, "/api/v1/auth/2fa/enable", f(s.handleEnableTwoFactor))
	protected(http.MethodPost, "/api/v1/auth/2fa/disable", f(s.handleDisableTwoFactor))
	protected(http.MethodPost, "/api/v1/auth/2fa/recovery-codes", f(s.handleRegenerateRecoveryCodes))
	protected(http.MethodGet, "/api/v1/system/info", f(s.handleSystemInfo))
	protected(http.MethodGet, "/api/ws", webSocket)
	protected(http.MethodGet, "/api/v1/settings/catalog", f(s.handleGetSettingsCatalog))
	protected(http.MethodGet, "/api/v1/servers", f(s.handleListServers))
	protected(http.MethodPost, "/api/v1/servers", f(s.handleCreateServer))
	protected(http.MethodGet, "/api/v1/servers/{id}", f(s.handleGetServer))
	protected(http.MethodDelete, "/api/v1/servers/{id}", f(s.handleDeleteServer))
	protected(http.MethodPost, "/api/v1/servers/{id}/start", f(s.handleStartServer))
	protected(http.MethodPost, "/api/v1/servers/{id}/stop", f(s.handleStopServer))
	protected(http.MethodPost, "/api/v1/servers/{id}/restart", f(s.handleRestartServer))
	protected(http.MethodPost, "/api/v1/servers/{id}/pause", f(s.handlePauseServer))
	protected(http.MethodPost, "/api/v1/servers/{id}/unpause", f(s.handleUnpauseServer))
	protected(http.MethodGet, "/api/v1/servers/{id}/logs", f(s.handleServerLogs))
	protected(http.MethodPost, "/api/v1/servers/{id}/command", f(s.handleServerCommand))
	protected(http.MethodPatch, "/api/v1/servers/{id}", f(s.handleUpdateServer))
	protected(http.MethodGet, "/api/v1/servers/{id}/admin-access", f(s.handleGetAdminAccess))
	protected(http.MethodPost, "/api/v1/servers/{id}/admin-access/rotate", f(s.handleRotateAdminPassword))
	protected(http.MethodGet, "/api/v1/servers/{id}/settings", f(s.handleGetSettings))
	protected(http.MethodPatch, "/api/v1/servers/{id}/settings", f(s.handlePatchSettings))
	protected(http.MethodGet, "/api/v1/servers/{id}/config/{file}", f(s.handleGetRawConfig))
	protected(http.MethodPut, "/api/v1/servers/{id}/config/{file}", f(s.handlePutRawConfig))
	protected(http.MethodGet, "/api/v1/servers/{id}/saves", f(s.handleListSaves))
	protected(http.MethodDelete, "/api/v1/servers/{id}/saves", f(s.handleDeleteSave))
	protected(http.MethodPost, "/api/v1/servers/{id}/saves/save-now", f(s.handleSaveNow))
	protected(http.MethodPost, "/api/v1/servers/{id}/saves/upload", f(s.handleUploadSave))
	protected(http.MethodGet, "/api/v1/servers/{id}/saves/download", f(s.handleDownloadSave))
	protected(http.MethodPost, "/api/v1/servers/{id}/saves/rename", f(s.handleRenameSave))
	protected(http.MethodPost, "/api/v1/servers/{id}/saves/load", f(s.handleLoadSave))
	protected(http.MethodPost, "/api/v1/servers/{id}/players/{clientId}/kick", f(s.handleKickPlayer))
	protected(http.MethodPost, "/api/v1/servers/{id}/players/{clientId}/ban", f(s.handleBanPlayer))
	protected(http.MethodPost, "/api/v1/servers/{id}/players/{clientId}/move", f(s.handleMovePlayer))
	protected(http.MethodGet, "/api/v1/servers/{id}/bans", f(s.handleListBans))
	protected(http.MethodPost, "/api/v1/servers/{id}/bans", f(s.handleBanIP))
	protected(http.MethodDelete, "/api/v1/servers/{id}/bans", f(s.handleUnban))
	protected(http.MethodGet, "/api/v1/servers/{id}/economy", f(s.handleEconomy))
	protected(http.MethodGet, "/api/v1/servers/{id}/build-activity", f(s.handleBuildActivity))
	protected(http.MethodPost, "/api/v1/servers/{id}/companies/{companyId}/reset", f(s.handleResetCompany))
	protected(http.MethodPost, "/api/v1/servers/{id}/companies/{companyId}/evict", f(s.handleEvictCompanyPlayers))
	protected(http.MethodGet, "/api/v1/servers/{id}/chat", f(s.handleChatHistory))
	protected(http.MethodPost, "/api/v1/servers/{id}/chat", f(s.handleSendChat))
	protected(http.MethodGet, "/api/v1/activity", f(s.handleListActivity))
	protected(http.MethodGet, "/api/v1/servers/{id}/activity", f(s.handleServerActivity))

	protected(http.MethodGet, "/api/v1/newgrfs", f(s.handleListNewGRFs))
	protected(http.MethodDelete, "/api/v1/newgrfs", f(s.handleDeleteNewGRF))
	protected(http.MethodPost, "/api/v1/newgrfs/upload", f(s.handleUploadNewGRF))
	protected(http.MethodGet, "/api/v1/servers/{id}/newgrfs", f(s.handleGetServerNewGRFs))
	protected(http.MethodPut, "/api/v1/servers/{id}/newgrfs", f(s.handlePutServerNewGRFs))
	protected(http.MethodGet, "/api/v1/servers/{id}/backups", f(s.handleListBackups))
	protected(http.MethodPost, "/api/v1/servers/{id}/backups", f(s.handleCreateBackup))
	protected(http.MethodDelete, "/api/v1/servers/{id}/backups", f(s.handleDeleteBackup))
	protected(http.MethodPut, "/api/v1/servers/{id}/backups/schedule", f(s.handlePutBackupSchedule))
	protected(http.MethodGet, "/api/v1/servers/{id}/backups/download", f(s.handleDownloadBackup))
	protected(http.MethodPost, "/api/v1/servers/{id}/backups/restore", f(s.handleRestoreBackup))
	protected(http.MethodPost, "/api/v1/system/check-update", f(s.handleCheckUpdate))
	protected(http.MethodGet, "/api/v1/versions", f(s.handleListVersions))
	protected(http.MethodPost, versionInstallPath, f(s.handleInstallVersion))
	protected(http.MethodDelete, versionPath, f(s.handleDeleteVersion))
	protected(http.MethodGet, "/api/v1/bananas", f(s.handleSearchBananas))
	protected(http.MethodPost, "/api/v1/bananas/install", f(s.handleInstallBananas))
	protected(http.MethodGet, "/api/v1/webhooks", f(s.handleListWebhooks))
	protected(http.MethodPost, "/api/v1/webhooks", f(s.handleCreateWebhook))
	protected(http.MethodPatch, "/api/v1/webhooks/{id}", f(s.handleUpdateWebhook))
	protected(http.MethodDelete, "/api/v1/webhooks/{id}", f(s.handleDeleteWebhook))
	protected(http.MethodPost, "/api/v1/webhooks/{id}/test", f(s.handleTestWebhook))

	for pattern, methods := range allowed {
		allow := strings.Join(methods, ", ")
		switch pattern {
		case versionInstallPath:
			// A pattern without method would conflict with DELETE versionPath,
			// whose handlers answer for this path instead.
		case versionPath:
			install := strings.Join(allowed[versionInstallPath], ", ")
			mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
				if r.PathValue("version") == versionInstallName {
					methodNotAllowed(w, install)
					return
				}
				methodNotAllowed(w, allow)
			})
		default:
			mux.HandleFunc(pattern, func(w http.ResponseWriter, _ *http.Request) {
				methodNotAllowed(w, allow)
			})
		}
	}
}

// attributeActor makes the authenticated user the actor of what the request
// does, as recorded in the activity log. It has to run after authentication.
func attributeActor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, ok := auth.UserFromContext(r.Context()); ok {
			r = r.WithContext(server.WithActor(r.Context(), user.Username))
		}
		next.ServeHTTP(w, r)
	})
}

// responseRecorder remembers what has been sent to the client.
type responseRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (r *responseRecorder) WriteHeader(status int) {
	// Informational responses other than 101 are followed by a final status.
	if !r.wroteHeader && (status >= http.StatusOK || status == http.StatusSwitchingProtocols) {
		r.status, r.wroteHeader = status, true
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	if !r.wroteHeader {
		r.status, r.wroteHeader = http.StatusOK, true
	}
	return r.ResponseWriter.Write(b)
}

// Hijack lets the WebSocket upgrade take over the connection.
func (r *responseRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(r.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, fmt.Errorf("hijack connection: %w", err)
	}
	r.wroteHeader = true
	return conn, rw, nil
}

// Unwrap gives http.ResponseController access to the underlying writer.
func (r *responseRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// logRequests logs every request once it has completed. For WebSocket
// connections that is when they close. Health checks are logged at debug level.
// Query strings are left out as they may carry credentials.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &responseRecorder{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			level := slog.LevelInfo
			if r.URL.Path == "/api/health" {
				level = slog.LevelDebug
			}
			s.logger.Log(r.Context(), level, "http request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", rec.status,
				"duration", time.Since(start),
				"remote", r.RemoteAddr,
			)
		}()
		next.ServeHTTP(rec, r)
	})
}

// recoverPanics turns a panicking handler into a 500 JSON error.
func (s *Server) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(v) // the documented way to abort a response silently
			}
			s.logger.Error("panic while serving request",
				"method", r.Method, "path", r.URL.Path, "panic", v, "stack", string(debug.Stack()))
			if rec, ok := w.(*responseRecorder); ok && rec.wroteHeader {
				// Too late for an error response: cut the connection so that
				// the client does not mistake a truncated body for success.
				panic(http.ErrAbortHandler)
			}
			WriteError(w, http.StatusInternalServerError, CodeInternal, "internal server error")
		}()
		next.ServeHTTP(w, r)
	})
}
