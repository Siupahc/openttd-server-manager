package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"openttd-server-manager/internal/server"
)

const (
	versionInstallName = "install"
	versionInstallPath = "/api/v1/versions/" + versionInstallName
	versionPath        = "/api/v1/versions/{version}"
)

// InstallVersionRequest is the body of POST /api/v1/versions/install.
type InstallVersionRequest struct {
	Version string `json:"version"`
}

func (s *Server) handleListVersions(w http.ResponseWriter, r *http.Request) {
	catalog, err := s.servers.ListOpenTTDVersions(r.Context(), r.URL.Query().Get("refresh") == "true")
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	catalog.Installed = nonNil(catalog.Installed)
	catalog.Available = nonNil(catalog.Available)
	if catalog.UsedBy == nil {
		catalog.UsedBy = map[string][]server.ServerRef{}
	}
	WriteJSON(w, http.StatusOK, catalog)
}

func (s *Server) handleInstallVersion(w http.ResponseWriter, r *http.Request) {
	var req InstallVersionRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Version == "" {
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, "field version is required")
		return
	}
	installed, err := s.servers.InstallOpenTTDVersion(r.Context(), req.Version)
	var unreachable *url.Error
	switch {
	case errors.As(err, &unreachable):
		s.logger.WarnContext(r.Context(), "download openttd release", "version", req.Version, "error", err)
		WriteError(w, http.StatusBadGateway, CodeUpstream, "the OpenTTD release server could not be reached")
	case err != nil:
		s.serverError(w, r, err)
	default:
		WriteJSON(w, http.StatusCreated, installed)
	}
}

func (s *Server) handleDeleteVersion(w http.ResponseWriter, r *http.Request) {
	version := r.PathValue("version")
	if version == versionInstallName {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	// A client going away must not leave the removal half done.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), deleteTimeout)
	defer cancel()
	if err := s.servers.DeleteOpenTTDVersion(ctx, version, r.URL.Query().Get("force") == "true"); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeNoContent(w)
}
