package api

import (
	"net/http"

	"openttd-server-manager/internal/backup"
)

// BackupListResponse is the body of GET /api/v1/servers/{id}/backups.
type BackupListResponse struct {
	Schedule backup.Schedule     `json:"schedule"`
	Backups  []backup.BackupFile `json:"backups"` // newest first
}

// BackupScheduleRequest is the body of
// PUT /api/v1/servers/{id}/backups/schedule. It replaces the whole schedule.
type BackupScheduleRequest struct {
	Enabled          bool `json:"enabled"`
	IntervalMinutes  int  `json:"intervalMinutes"`
	KeepCount        int  `json:"keepCount"`
	IncludeAutosaves bool `json:"includeAutosaves"`
}

// CreateBackupRequest is the optional body of POST /api/v1/servers/{id}/backups.
type CreateBackupRequest struct {
	IncludeAutosaves bool `json:"includeAutosaves"`
}

func (s *Server) handleListBackups(w http.ResponseWriter, r *http.Request) {
	schedule, files, err := s.servers.ListBackups(r.Context(), r.PathValue("id"))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, BackupListResponse{Schedule: schedule, Backups: nonNil(files)})
}

func (s *Server) handlePutBackupSchedule(w http.ResponseWriter, r *http.Request) {
	var req BackupScheduleRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	saved, err := s.servers.SaveBackupSchedule(r.Context(), r.PathValue("id"), backup.Schedule{
		Enabled:          req.Enabled,
		IntervalMinutes:  req.IntervalMinutes,
		KeepCount:        req.KeepCount,
		IncludeAutosaves: req.IncludeAutosaves,
	})
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, saved)
}

func (s *Server) handleCreateBackup(w http.ResponseWriter, r *http.Request) {
	var req CreateBackupRequest
	if !decodeOptionalJSON(w, r, &req) {
		return
	}
	file, err := s.servers.CreateBackup(r.Context(), r.PathValue("id"), req.IncludeAutosaves)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusCreated, file)
}

// RestoreBackupRequest is the body of POST /api/v1/servers/{id}/backups/restore.
type RestoreBackupRequest struct {
	Name string `json:"name"`
}

func (s *Server) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	var req RestoreBackupRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Name == "" {
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, "field name is required")
		return
	}
	result, err := s.servers.RestoreBackup(r.Context(), r.PathValue("id"), req.Name)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	result.RestoredFiles = nonNil(result.RestoredFiles)
	WriteJSON(w, http.StatusOK, result)
}

func (s *Server) handleDownloadBackup(w http.ResponseWriter, r *http.Request) {
	name, ok := requiredQuery(w, r, "name")
	if !ok {
		return
	}
	f, file, err := s.servers.OpenBackup(r.PathValue("id"), name)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	defer f.Close() // read only: a close error cannot lose data
	// Backup names consist of letters, digits, '_', '-' and '.', so quoting
	// them needs no escapes.
	s.sendDownload(w, r, f, "application/gzip", `attachment; filename="`+file.Name+`"`, file.SizeBytes)
}

func (s *Server) handleDeleteBackup(w http.ResponseWriter, r *http.Request) {
	name, ok := requiredQuery(w, r, "name")
	if !ok {
		return
	}
	if err := s.servers.DeleteBackup(r.Context(), r.PathValue("id"), name); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeNoContent(w)
}
