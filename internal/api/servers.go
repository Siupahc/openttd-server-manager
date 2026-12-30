package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/backup"
	"openttd-server-manager/internal/newgrf"
	"openttd-server-manager/internal/openttd/admin"
	"openttd-server-manager/internal/openttd/settings"
	"openttd-server-manager/internal/openttd/versions"
	"openttd-server-manager/internal/process"
	"openttd-server-manager/internal/saves"
	"openttd-server-manager/internal/server"
	"openttd-server-manager/internal/stats"
)

// ServerService manages the OpenTTD servers. *server.Manager implements it.
type ServerService interface {
	List() []server.ServerView
	Get(id string) (server.ServerView, error)
	// GetPublicStatus answers ErrNotFound for unknown servers and for those that
	// did not enable their public status page, alike.
	GetPublicStatus(id string) (server.PublicServerStatus, error)
	Create(ctx context.Context, req server.CreateRequest) (server.ServerView, error)
	Delete(ctx context.Context, id string, force bool) error
	Start(ctx context.Context, id string) error
	Stop(ctx context.Context, id string) error
	Restart(ctx context.Context, id string) error
	Pause(ctx context.Context, id string) error
	Unpause(ctx context.Context, id string) error
	Logs(id string) ([]process.LogEntry, error)
	RunCommand(ctx context.Context, id, command string) ([]admin.RconLine, error)

	UpdateServer(ctx context.Context, id string, req server.UpdateServerRequest) (server.ServerView, error)
	GetSettings(id string) (server.SettingsResponse, error)
	// GetAdminAccess answers ErrForbidden for a server that keeps its admin
	// port to the manager.
	GetAdminAccess(id string) (server.AdminAccess, error)
	RotateAdminPassword(ctx context.Context, id string) error
	PatchSettings(ctx context.Context, id string, patch map[string]any) (server.PatchSettingsResult, error)
	GetRawConfig(id string, file settings.ConfigFile) (server.RawConfigResponse, error)
	PutRawConfig(ctx context.Context, id string, file settings.ConfigFile, content string) (server.ServerView, error)

	ListSaves(id string) ([]saves.SaveFile, error)
	SaveNow(ctx context.Context, id, name string) (saves.SaveFile, error)
	UploadSave(ctx context.Context, id, filename string, r io.Reader, overwrite bool) (saves.SaveFile, error)
	OpenSave(id, savePath string) (*os.File, saves.SaveFile, error)
	RenameSave(ctx context.Context, id, savePath, newName string) (saves.SaveFile, error)
	DeleteSave(ctx context.Context, id, savePath string) error
	LoadSave(ctx context.Context, id, savePath string) error

	KickPlayer(ctx context.Context, id string, clientID uint32, reason string) error
	BanPlayer(ctx context.Context, id string, clientID uint32, reason string) (string, error)
	BanIP(ctx context.Context, id, ip, reason string) ([]string, error)
	Unban(ctx context.Context, id, ip string) ([]string, error)
	ListBans(ctx context.Context, id string) ([]string, error)
	MovePlayer(ctx context.Context, id string, clientID uint32, companyID uint8) error
	ResetCompany(ctx context.Context, id string, companyID uint8, force bool) error
	EvictCompanyPlayers(ctx context.Context, id string, companyID uint8) (int, error)
	GetEconomy(ctx context.Context, id string, gameID int64) (server.EconomyResponse, error)
	GetBuildActivity(ctx context.Context, id string, period stats.Range) (stats.Activity, error)
	ChatHistory(id string) ([]server.ChatMessage, error)
	SendChat(ctx context.Context, id string, req server.SendChatRequest) (server.ChatMessage, error)
	ListActivity(ctx context.Context, filter activity.ListFilter) ([]activity.Entry, error)

	ListLibraryNewGRFs() ([]server.LibraryNewGRF, error)
	UploadNewGRF(ctx context.Context, filename string, r io.Reader, overwrite bool) ([]newgrf.Item, error)
	DeleteNewGRF(ctx context.Context, filename string, force bool) error
	GetServerNewGRFs(id string) ([]server.ServerNewGRFEntry, error)
	SetServerNewGRFs(ctx context.Context, id string, inputs []server.ServerNewGRFInput) ([]server.ServerNewGRFEntry, server.ServerView, error)

	ListBackups(ctx context.Context, id string) (backup.Schedule, []backup.BackupFile, error)
	SaveBackupSchedule(ctx context.Context, id string, s backup.Schedule) (backup.Schedule, error)
	CreateBackup(ctx context.Context, id string, includeAutosaves bool) (backup.BackupFile, error)
	OpenBackup(id, name string) (*os.File, backup.BackupFile, error)
	DeleteBackup(ctx context.Context, id, name string) error
	RestoreBackup(ctx context.Context, id, name string) (server.RestoreBackupResult, error)

	ListOpenTTDVersions(ctx context.Context, forceRefresh bool) (server.VersionCatalog, error)
	InstallOpenTTDVersion(ctx context.Context, version string) (versions.InstalledVersion, error)
	DeleteOpenTTDVersion(ctx context.Context, version string, force bool) error
}

var _ ServerService = (*server.Manager)(nil)

// Time limits of the operations that outlive their request. Cancelling a stop
// kills OpenTTD, so a client going away must not do that.
const (
	deleteTimeout  = 30 * time.Second
	stopTimeout    = 30 * time.Second
	restartTimeout = 35 * time.Second
)

// ServerListResponse is the body of GET /api/v1/servers.
type ServerListResponse struct {
	Servers []server.ServerView `json:"servers"`
}

// LogsResponse is the body of GET /api/v1/servers/{id}/logs.
type LogsResponse struct {
	Entries []process.LogEntry `json:"entries"`
}

// CommandRequest is the body of POST /api/v1/servers/{id}/command.
type CommandRequest struct {
	Command string `json:"command"`
}

// RconLineDTO is one line of console command output.
type RconLineDTO struct {
	Colour uint16 `json:"colour"`
	Output string `json:"output"`
}

// CommandResponse answers POST /api/v1/servers/{id}/command.
type CommandResponse struct {
	Command string        `json:"command"`
	Lines   []RconLineDTO `json:"lines"`
}

// DescribeServerError maps an error of the server manager to the HTTP status,
// error code and client-safe message describing it. Unrecognised errors yield
// CodeInternal and a generic message; the caller is expected to log those.
func DescribeServerError(err error) (status int, code, message string) {
	// Validation and conflict messages are written for users and never contain
	// secrets. Joined validation errors span several lines.
	detail := func() string { return strings.ReplaceAll(err.Error(), "\n", "; ") }
	switch {
	// Both match errors of package server too, and say more.
	case errors.Is(err, versions.ErrNotFound):
		return http.StatusNotFound, CodeNotFound, versions.ErrNotFound.Error()
	case errors.Is(err, versions.ErrChecksumMismatch):
		return http.StatusBadGateway, CodeUpstream, versions.ErrChecksumMismatch.Error()
	// The message says why, and when to try again.
	case errors.Is(err, versions.ErrRateLimited), errors.Is(err, server.ErrUpstream):
		return http.StatusBadGateway, CodeUpstream, strings.TrimPrefix(detail(), server.ErrUpstream.Error()+": ")
	case errors.Is(err, versions.ErrUnsupportedPlatform):
		return http.StatusBadRequest, CodeInvalidInput, detail()
	case errors.Is(err, versions.ErrAlreadyInstalling):
		return http.StatusConflict, CodeConflict, detail()
	// A missing savegame, NewGRF or backup matches server.ErrNotFound too:
	// these must come first.
	case errors.Is(err, saves.ErrNotFound):
		return http.StatusNotFound, CodeNotFound, saves.ErrNotFound.Error()
	case errors.Is(err, newgrf.ErrNotFound):
		return http.StatusNotFound, CodeNotFound, newgrf.ErrNotFound.Error()
	case errors.Is(err, backup.ErrNotFound):
		return http.StatusNotFound, CodeNotFound, backup.ErrNotFound.Error()
	case errors.Is(err, server.ErrNotFound):
		// The error of a missing server only adds its ID to the sentinel. Others,
		// such as that of a missing client, say what could not be found.
		if strings.HasPrefix(err.Error(), server.ErrNotFound.Error()) {
			return http.StatusNotFound, CodeNotFound, server.ErrNotFound.Error()
		}
		return http.StatusNotFound, CodeNotFound, detail()
	case errors.Is(err, server.ErrInvalidInput):
		return http.StatusBadRequest, CodeInvalidInput, detail()
	case errors.Is(err, server.ErrForbidden):
		return http.StatusForbidden, CodeForbidden, detail()
	case errors.Is(err, server.ErrTooLarge):
		return http.StatusRequestEntityTooLarge, CodeTooLarge, detail()
	case errors.Is(err, server.ErrNoPortsAvailable):
		return http.StatusConflict, CodeNoPortsAvailable, detail()
	case errors.Is(err, server.ErrNotRunning):
		return http.StatusConflict, CodeServerNotRunning, server.ErrNotRunning.Error()
	case errors.Is(err, server.ErrConflict):
		return http.StatusConflict, CodeConflict, detail()
	case errors.Is(err, server.ErrAdminUnavailable):
		return http.StatusServiceUnavailable, CodeAdminUnavailable, server.ErrAdminUnavailable.Error()
	default:
		return http.StatusInternalServerError, CodeInternal, "internal server error"
	}
}

func (s *Server) serverError(w http.ResponseWriter, r *http.Request, err error) {
	status, code, message := DescribeServerError(err)
	if code == CodeInternal {
		s.internalError(w, r, err)
		return
	}
	WriteError(w, status, code, message)
}

func writeNoContent(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListServers(w http.ResponseWriter, _ *http.Request) {
	views := s.servers.List()
	if views == nil {
		views = []server.ServerView{}
	}
	WriteJSON(w, http.StatusOK, ServerListResponse{Servers: views})
}

func (s *Server) handleCreateServer(w http.ResponseWriter, r *http.Request) {
	var req server.CreateRequest
	if !decodeJSONLimit(w, r, &req, maxBodyBytes, true) {
		return
	}
	view, err := s.servers.Create(r.Context(), req)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusCreated, view)
}

func (s *Server) handleGetServer(w http.ResponseWriter, r *http.Request) {
	s.writeServer(w, r, r.PathValue("id"))
}

func (s *Server) writeServer(w http.ResponseWriter, r *http.Request, id string) {
	view, err := s.servers.Get(id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, view)
}

// handlePublicServerStatus serves the sanitized status of a server without a
// login. Unknown and not public servers get the same 404.
func (s *Server) handlePublicServerStatus(w http.ResponseWriter, r *http.Request) {
	status, err := s.servers.GetPublicStatus(r.PathValue("id"))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusOK, status)
}

func (s *Server) handleDeleteServer(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "true"
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), deleteTimeout)
	defer cancel()
	if err := s.servers.Delete(ctx, r.PathValue("id"), force); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeNoContent(w)
}

// lifecycle runs a state changing operation and answers with the updated server.
func (s *Server) lifecycle(ctx context.Context, w http.ResponseWriter, r *http.Request,
	operation func(context.Context, string) error) {
	id := r.PathValue("id")
	if err := operation(ctx, id); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.writeServer(w, r, id)
}

func (s *Server) handleStartServer(w http.ResponseWriter, r *http.Request) {
	s.lifecycle(r.Context(), w, r, s.servers.Start)
}

func (s *Server) handleStopServer(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), stopTimeout)
	defer cancel()
	s.lifecycle(ctx, w, r, s.servers.Stop)
}

func (s *Server) handleRestartServer(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), restartTimeout)
	defer cancel()
	s.lifecycle(ctx, w, r, s.servers.Restart)
}

func (s *Server) handlePauseServer(w http.ResponseWriter, r *http.Request) {
	if err := s.servers.Pause(r.Context(), r.PathValue("id")); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeNoContent(w)
}

func (s *Server) handleUnpauseServer(w http.ResponseWriter, r *http.Request) {
	if err := s.servers.Unpause(r.Context(), r.PathValue("id")); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeNoContent(w)
}

func (s *Server) handleServerLogs(w http.ResponseWriter, r *http.Request) {
	entries, err := s.servers.Logs(r.PathValue("id"))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if entries == nil {
		entries = []process.LogEntry{}
	}
	WriteJSON(w, http.StatusOK, LogsResponse{Entries: entries})
}

func (s *Server) handleServerCommand(w http.ResponseWriter, r *http.Request) {
	var req CommandRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	output, err := s.servers.RunCommand(r.Context(), r.PathValue("id"), req.Command)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	lines := make([]RconLineDTO, 0, len(output))
	for _, line := range output {
		lines = append(lines, RconLineDTO{Colour: line.Colour, Output: line.Output})
	}
	WriteJSON(w, http.StatusOK, CommandResponse{Command: req.Command, Lines: lines})
}
