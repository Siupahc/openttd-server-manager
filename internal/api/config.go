package api

import (
	"net/http"

	"openttd-server-manager/internal/auth"
	"openttd-server-manager/internal/openttd/settings"
	"openttd-server-manager/internal/server"
)

// maxRawConfigBodyBytes bounds the body replacing a configuration file. It
// leaves room for the largest accepted file once escaped as a JSON string.
const maxRawConfigBodyBytes = 1 << 20

// SettingsCatalogResponse is the body of GET /api/v1/settings/catalog.
type SettingsCatalogResponse struct {
	// Flavor and Version are the release the catalog describes; an empty Version
	// is the newest one of Flavor.
	Flavor     settings.Flavor         `json:"flavor"`
	Version    string                  `json:"version"`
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

// handleGetAdminAccess tells the admin port of a server and its password, to a
// signed in user and only for a server that allows it.
func (s *Server) handleGetAdminAccess(w http.ResponseWriter, r *http.Request) {
	access, err := s.servers.GetAdminAccess(r.PathValue("id"))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, access)
}

func (s *Server) handleRotateAdminPassword(w http.ResponseWriter, r *http.Request) {
	if err := s.servers.RotateAdminPassword(r.Context(), r.PathValue("id")); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeNoContent(w)
}

// settingsLanguage is the language the settings of a request are described in:
// the one ?lang= names, else the one the user chose for the UI. A language the
// catalogs do not exist in gets them in English.
func settingsLanguage(r *http.Request) string {
	if language := r.URL.Query().Get("lang"); language != "" {
		return language
	}
	user, _ := auth.UserFromContext(r.Context())
	return user.Language
}

// handleGetSettingsCatalog serves the settings of the release ?version= names,
// such as 15.3 or jgrpp-0.74.0; see settings.BuildOf for others. Without it, they
// are those of the newest vanilla release, or with ?flavor=jgrpp of the newest
// JGRPP one. See settingsLanguage for their language.
func (s *Server) handleGetSettingsCatalog(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	language := settingsLanguage(r)
	build := settings.BuildOf(query.Get("version"))
	if !query.Has("version") {
		flavor := settings.Flavor(query.Get("flavor"))
		if flavor != "" && flavor != settings.FlavorVanilla && flavor != settings.FlavorJGRPP {
			WriteError(w, http.StatusBadRequest, CodeInvalidInput, "flavor must be vanilla or jgrpp")
			return
		}
		build = settings.Newest(flavor)
	}
	WriteJSON(w, http.StatusOK, SettingsCatalogResponse{
		Flavor:     build.Flavor(),
		Version:    build.Version(),
		Categories: settings.LocalizeCategories(settings.CategoriesFor(build), language),
		Catalog:    settings.LocalizeCatalog(settings.CatalogFor(build), build.Flavor(), language),
	})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	response, err := s.servers.GetSettings(r.PathValue("id"))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, response.Localized(settingsLanguage(r)))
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
	result.Settings = result.Settings.Localized(settingsLanguage(r))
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
