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
	"runtime/debug"
	"time"

	"openttd-server-manager/internal/config"
)

// Version is the build version. Release builds override it with:
//
//	go build -ldflags "-X main.version=1.2.3" ./cmd/server
var Version = "0.1.0-dev"

// Options configures a Server. WebSocket and WebFS are required.
type Options struct {
	Config    config.Config
	WebSocket http.Handler
	WebFS     fs.FS
	// Version defaults to the package variable Version.
	Version string
	Logger  *slog.Logger
}

// Server builds the HTTP handler of the manager.
type Server struct {
	cfg       config.Config
	version   string
	logger    *slog.Logger
	startedAt time.Time
	openttd   *openttdProbe
	handler   http.Handler
}

// New creates a Server and registers its routes.
func New(opts Options) (*Server, error) {
	if opts.WebSocket == nil {
		return nil, errors.New("new api server: nil websocket handler")
	}
	if opts.WebFS == nil {
		return nil, errors.New("new api server: nil web filesystem")
	}
	if opts.Version == "" {
		opts.Version = Version
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	s := &Server{
		cfg:       opts.Config,
		version:   opts.Version,
		logger:    opts.Logger,
		startedAt: time.Now(),
		openttd:   newOpenTTDProbe(opts.Config.OpenTTDBin, opts.Logger),
	}

	mux := http.NewServeMux()
	// get registers a GET route and a JSON 405 for every other method.
	get := func(pattern string, handler http.Handler) {
		mux.Handle("GET "+pattern, handler)
		mux.HandleFunc(pattern, methodNotAllowed)
	}
	get("/api/health", http.HandlerFunc(s.handleHealth))
	get("/api/v1/system/info", http.HandlerFunc(s.handleSystemInfo))
	get("/api/ws", opts.WebSocket)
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

func methodNotAllowed(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Allow", "GET, HEAD")
	WriteError(w, http.StatusMethodNotAllowed, CodeMethodNotAllowed, "method not allowed")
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
