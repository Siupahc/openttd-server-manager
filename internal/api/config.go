package api

import (
	"net/http"

	"openttd-server-manager/internal/openttd/settings"
	"openttd-server-manager/internal/server"
)

// maxRawConfigBodyBytes bounds the body replacing a configuration file. It
// leaves room for the largest accepted file once escaped as a JSON string.
const maxRawConfigBodyBytes = 1 << 20

// SettingsCatalogResponse is the body of GET /api/v1/settings/catalog.
type SettingsCatalogResponse struct {
	// Flavor is the variant of OpenTTD the catalog describes.
	Flavor     settings.Flavor         `json:"flavor"`
	Categories []settings.CategoryInfo `json:"categories"`
	Catalog    []settings.SettingDef   `json:"catalog"`
}

// PatchSettingsRequest is the body of PATCH /api/v1/servers/{id}/settings.
type PatchSettingsRequest struct {
	// Values maps setting IDs to their new value.
	Values map[string]any `json:"values"`
}

// PutRawConfigRequest is the body of PUT /api/v1/servers/{id}/config/{file}.
type PutRawConfigRequest struct {
	// Content is required: leaving it out must not empty the file.
	Content *string `json:"content"`
}

func (s *Server) handleUpdateServer(w http.ResponseWriter, r *http.Request) {
	var req server.UpdateServerRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	view, err := s.servers.UpdateServer(r.Context(), r.PathValue("id"), req)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, view)
}

// handleGetSettingsCatalog serves the catalog of the vanilla settings, or with
// ?flavor=jgrpp that of JGRPP.
func (s *Server) handleGetSettingsCatalog(w http.ResponseWriter, r *http.Request) {
	var flavor settings.Flavor
	switch r.URL.Query().Get("flavor") {
	case "", string(settings.FlavorVanilla):
		flavor = settings.FlavorVanilla
	case string(settings.FlavorJGRPP):
		flavor = settings.FlavorJGRPP
	default:
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, "flavor must be vanilla or jgrpp")
		return
	}
	WriteJSON(w, http.StatusOK, SettingsCatalogResponse{
		Flavor:     flavor,
		Categories: settings.CategoriesFor(flavor),
		Catalog:    settings.CatalogFor(flavor),
	})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	response, err := s.servers.GetSettings(r.PathValue("id"))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, response)
}

func (s *Server) handlePatchSettings(w http.ResponseWriter, r *http.Request) {
	var req PatchSettingsRequest
	if !decodeJSONLimit(w, r, &req, maxBodyBytes, true) {
		return
	}
	if req.Values == nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, "field values is required")
		return
	}
	result, err := s.servers.PatchSettings(r.Context(), r.PathValue("id"), req.Values)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, result)
}

// configFile is the file named by the request. The server service decides which
// ones are accessible.
func configFile(r *http.Request) settings.ConfigFile {
	return settings.ConfigFile(r.PathValue("file"))
}

func (s *Server) handleGetRawConfig(w http.ResponseWriter, r *http.Request) {
	response, err := s.servers.GetRawConfig(r.PathValue("id"), configFile(r))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, response)
}

func (s *Server) handlePutRawConfig(w http.ResponseWriter, r *http.Request) {
	var req PutRawConfigRequest
	if !decodeJSONLimit(w, r, &req, maxRawConfigBodyBytes, false) {
		return
	}
	if req.Content == nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, "field content is required")
		return
	}
	view, err := s.servers.PutRawConfig(r.Context(), r.PathValue("id"), configFile(r), *req.Content)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, view)
}
