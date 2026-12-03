package api

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"openttd-server-manager/internal/bananas"
	"openttd-server-manager/internal/newgrf"
	"openttd-server-manager/internal/saves"
)

const (
	defaultBananasLimit = 50
	// maxScenarioBytes bounds the scenarios extracted from one download.
	maxScenarioBytes = 64 << 20
)

// BananasItem is a piece of content of the online catalog.
type BananasItem struct {
	bananas.Entry
	// Installed tells whether the NewGRF library holds this very NewGRF. It is
	// false for other content.
	Installed bool `json:"installed"`
}

// BananasSearchResponse answers GET /api/v1/bananas.
type BananasSearchResponse struct {
	Items     []BananasItem `json:"items"`
	Total     int           `json:"total"` // matches over all pages
	UpdatedAt time.Time     `json:"updatedAt"`
}

// BananasInstallRequest is the body of POST /api/v1/bananas/install.
type BananasInstallRequest struct {
	ContentID uint32 `json:"contentId"`
	Type      string `json:"type"` // "newgrf" (default) or "scenario"
	// IncludeDependencies also installs the NewGRFs a NewGRF needs. Default
	// true.
	IncludeDependencies *bool  `json:"includeDependencies"`
	ServerID            string `json:"serverId"` // receives a scenario
}

// BananasNewGRFInstallResponse answers the installation of a NewGRF.
type BananasNewGRFInstallResponse struct {
	Installed []newgrf.Item `json:"installed"`
	Skipped   int           `json:"skipped"` // already in the library
}

// BananasScenarioInstallResponse answers the installation of a scenario.
type BananasScenarioInstallResponse struct {
	InstalledSaves []saves.SaveFile `json:"installedSaves"`
	Skipped        int              `json:"skipped"`
}

// bananasAvailable answers 503 and returns false without a content client.
func (s *Server) bananasAvailable(w http.ResponseWriter) bool {
	if s.bananas == nil {
		WriteError(w, http.StatusServiceUnavailable, CodeUnavailable, "the BaNaNaS content service is not configured")
		return false
	}
	return true
}

// bananasError reports a failure of the content client.
func (s *Server) bananasError(w http.ResponseWriter, r *http.Request, err error) {
	var network net.Error
	switch {
	case errors.Is(err, bananas.ErrNotFound):
		WriteError(w, http.StatusNotFound, CodeNotFound, bananas.ErrNotFound.Error())
	case errors.Is(err, bananas.ErrInvalidInput):
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, err.Error())
	case errors.Is(err, bananas.ErrTooLarge):
		WriteError(w, http.StatusRequestEntityTooLarge, CodeTooLarge, bananas.ErrTooLarge.Error())
	case errors.Is(err, bananas.ErrUpstream), errors.As(err, &network),
		errors.Is(err, io.ErrUnexpectedEOF):
		s.logger.WarnContext(r.Context(), "bananas content service", "path", r.URL.Path, "error", err)
		WriteError(w, http.StatusBadGateway, CodeUpstream, "the BaNaNaS content service failed or could not be reached")
	default:
		s.internalError(w, r, err)
	}
}

// intQuery returns the integer query parameter name, def if it is absent.
func intQuery(w http.ResponseWriter, r *http.Request, name string, def int) (int, bool) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return def, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, "query parameter "+name+" must be a non-negative integer")
		return 0, false
	}
	return n, true
}

// libraryKeys identifies the NewGRFs of the library by GRF ID and checksum.
func (s *Server) libraryKeys() (map[string]bool, error) {
	library, err := s.servers.ListLibraryNewGRFs()
	if err != nil {
		return nil, err
	}
	keys := make(map[string]bool, len(library))
	for _, item := range library {
		keys[grfKey(item.GRFID, item.MD5)] = true
	}
	return keys, nil
}

func grfKey(grfid, md5 string) string {
	return strings.ToUpper(grfid + "-" + md5)
}

func (s *Server) handleSearchBananas(w http.ResponseWriter, r *http.Request) {
	if !s.bananasAvailable(w) {
		return
	}
	query := r.URL.Query()
	contentType := query.Get("type")
	if contentType == "" {
		contentType = bananas.TypeNewGRF.String()
	}
	limit, ok := intQuery(w, r, "limit", defaultBananasLimit)
	if !ok {
		return
	}
	offset, ok := intQuery(w, r, "offset", 0)
	if !ok {
		return
	}
	found, err := s.bananas.Search(r.Context(), contentType, query.Get("q"), limit, offset, query.Get("refresh") == "true")
	if err != nil {
		s.bananasError(w, r, err)
		return
	}
	var library map[string]bool
	if strings.EqualFold(contentType, bananas.TypeNewGRF.String()) {
		if library, err = s.libraryKeys(); err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	items := make([]BananasItem, len(found.Items))
	for n, e := range found.Items {
		items[n] = BananasItem{Entry: e, Installed: library[grfKey(e.UniqueID, e.MD5)]}
	}
	WriteJSON(w, http.StatusOK, BananasSearchResponse{Items: items, Total: found.Total, UpdatedAt: found.UpdatedAt})
}

func (s *Server) handleInstallBananas(w http.ResponseWriter, r *http.Request) {
	if !s.bananasAvailable(w) {
		return
	}
	var req BananasInstallRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.ContentID == 0 {
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, "field contentId is required")
		return
	}
	switch req.Type {
	case "", bananas.TypeNewGRF.String():
		s.installNewGRF(w, r, req)
	case bananas.TypeScenario.String():
		s.installScenario(w, r, req)
	default:
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, "field type must be newgrf or scenario")
	}
}

// catalogEntry returns the content of a type with the given ID.
func (s *Server) catalogEntry(ctx context.Context, contentType bananas.ContentType, id uint32) (bananas.Entry, error) {
	entries, _, err := s.bananas.List(ctx, contentType.String(), false)
	if err != nil {
		return bananas.Entry{}, err
	}
	n := slices.IndexFunc(entries, func(e bananas.Entry) bool { return e.ContentID == id })
	if n < 0 {
		return bananas.Entry{}, fmt.Errorf("%w: no %s with content ID %d", bananas.ErrNotFound, contentType, id)
	}
	return entries[n], nil
}

// installNewGRF downloads a NewGRF, and what it depends on, into the library.
func (s *Server) installNewGRF(w http.ResponseWriter, r *http.Request, req BananasInstallRequest) {
	ctx := r.Context()
	var wanted []bananas.Entry
	var err error
	if req.IncludeDependencies == nil || *req.IncludeDependencies {
		wanted, err = s.bananas.ResolveWithDependencies(ctx, bananas.TypeNewGRF.String(), req.ContentID)
	} else {
		var entry bananas.Entry
		entry, err = s.catalogEntry(ctx, bananas.TypeNewGRF, req.ContentID)
		wanted = []bananas.Entry{entry}
	}
	if err != nil {
		s.bananasError(w, r, err)
		return
	}
	library, err := s.libraryKeys()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	result := BananasNewGRFInstallResponse{Installed: []newgrf.Item{}}
	// Dependencies first: a failure then leaves nothing that misses one.
	for _, entry := range slices.Backward(wanted) {
		if entry.Type != bananas.TypeNewGRF.String() {
			continue // the library only holds NewGRFs
		}
		if library[grfKey(entry.UniqueID, entry.MD5)] {
			result.Skipped++
			continue
		}
		download, err := s.bananas.Download(ctx, entry.ContentID)
		if err != nil {
			s.bananasError(w, r, err)
			return
		}
		items, err := s.servers.UploadNewGRF(ctx, download.Filename, bytes.NewReader(download.TarData), true)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		result.Installed = append(result.Installed, items...)
	}
	WriteJSON(w, http.StatusCreated, result)
}

// scenarioFile is a scenario found in a download.
type scenarioFile struct {
	name    string
	content []byte
}

// extractScenarios returns the ".scn" files of a tar archive, which together
// must not exceed limit bytes.
func extractScenarios(archive []byte, limit int64) ([]scenarioFile, error) {
	reader := tar.NewReader(bytes.NewReader(archive))
	var found []scenarioFile
	remaining := limit
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: read archive: %w", bananas.ErrUpstream, err)
		}
		// Only the base name is used, so no entry can choose where it ends up.
		name := path.Base(header.Name)
		if header.Typeflag != tar.TypeReg || strings.HasPrefix(name, ".") ||
			!strings.EqualFold(path.Ext(name), ".scn") {
			continue
		}
		content, err := io.ReadAll(io.LimitReader(reader, remaining+1))
		if err != nil {
			return nil, fmt.Errorf("%w: read %q from archive: %w", bananas.ErrUpstream, name, err)
		}
		if int64(len(content)) > remaining {
			return nil, fmt.Errorf("%w: scenarios exceed %d bytes", bananas.ErrTooLarge, limit)
		}
		remaining -= int64(len(content))
		found = append(found, scenarioFile{name: name, content: content})
	}
	if len(found) == 0 {
		return nil, fmt.Errorf("%w: the download holds no scenario", bananas.ErrUpstream)
	}
	return found, nil
}

// installScenario downloads a scenario into the savegames of a server.
func (s *Server) installScenario(w http.ResponseWriter, r *http.Request, req BananasInstallRequest) {
	ctx := r.Context()
	if req.ServerID == "" {
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, "field serverId is required for a scenario")
		return
	}
	// Before anything is downloaded.
	view, err := s.servers.Get(req.ServerID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if _, err := s.catalogEntry(ctx, bananas.TypeScenario, req.ContentID); err != nil {
		s.bananasError(w, r, err)
		return
	}
	download, err := s.bananas.Download(ctx, req.ContentID)
	if err != nil {
		s.bananasError(w, r, err)
		return
	}
	files, err := extractScenarios(download.TarData, maxScenarioBytes)
	if err != nil {
		s.bananasError(w, r, err)
		return
	}
	result := BananasScenarioInstallResponse{InstalledSaves: []saves.SaveFile{}}
	for _, f := range files {
		stored, err := s.servers.UploadSave(ctx, view.ID, f.name, bytes.NewReader(f.content), true)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		result.InstalledSaves = append(result.InstalledSaves, stored)
	}
	WriteJSON(w, http.StatusCreated, result)
}
