package api

import (
	"io"
	"net/http"

	"openttd-server-manager/internal/newgrf"
	"openttd-server-manager/internal/server"
)

const (
	// maxNewGRFBodyBytes bounds the multipart body of an upload: the largest
	// NewGRF file plus room for the framing.
	maxNewGRFBodyBytes = newgrf.DefaultMaxUploadBytes + (1 << 20)
	// maxNewGRFListBodyBytes bounds the NewGRFs of a server: 255 entries with
	// 128 parameters each fit.
	maxNewGRFListBodyBytes = 1 << 20
)

// NewGRFLibraryResponse is the body of GET /api/v1/newgrfs.
type NewGRFLibraryResponse struct {
	Items []server.LibraryNewGRF `json:"items"`
}

// NewGRFUploadResponse answers POST /api/v1/newgrfs/upload.
type NewGRFUploadResponse struct {
	Items []newgrf.Item `json:"items"`
}

// ServerNewGRFsRequest is the body of PUT /api/v1/servers/{id}/newgrfs.
type ServerNewGRFsRequest struct {
	// Entries is required: leaving it out must not remove every NewGRF.
	Entries []server.ServerNewGRFInput `json:"entries"`
}

// ServerNewGRFsResponse lists the NewGRFs of a server in load order.
type ServerNewGRFsResponse struct {
	Entries []server.ServerNewGRFEntry `json:"entries"`
}

// SetServerNewGRFsResponse answers PUT /api/v1/servers/{id}/newgrfs.
type SetServerNewGRFsResponse struct {
	Entries []server.ServerNewGRFEntry `json:"entries"`
	Server  server.ServerView          `json:"server"`
}

func (s *Server) handleListNewGRFs(w http.ResponseWriter, r *http.Request) {
	items, err := s.servers.ListLibraryNewGRFs()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, NewGRFLibraryResponse{Items: nonNil(items)})
}

func (s *Server) handleUploadNewGRF(w http.ResponseWriter, r *http.Request) {
	s.receiveUpload(w, r, maxNewGRFBodyBytes, func(filename string, body io.Reader, overwrite bool) (any, error) {
		items, err := s.servers.UploadNewGRF(r.Context(), filename, body, overwrite)
		return NewGRFUploadResponse{Items: nonNil(items)}, err
	})
}

func (s *Server) handleDeleteNewGRF(w http.ResponseWriter, r *http.Request) {
	filename, ok := requiredQuery(w, r, "filename")
	if !ok {
		return
	}
	force := r.URL.Query().Get("force") == "true"
	if err := s.servers.DeleteNewGRF(r.Context(), filename, force); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeNoContent(w)
}

func (s *Server) handleGetServerNewGRFs(w http.ResponseWriter, r *http.Request) {
	entries, err := s.servers.GetServerNewGRFs(r.PathValue("id"))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, ServerNewGRFsResponse{Entries: nonNil(entries)})
}

func (s *Server) handlePutServerNewGRFs(w http.ResponseWriter, r *http.Request) {
	var req ServerNewGRFsRequest
	if !decodeJSONLimit(w, r, &req, maxNewGRFListBodyBytes, false) {
		return
	}
	if req.Entries == nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, "field entries is required")
		return
	}
	entries, view, err := s.servers.SetServerNewGRFs(r.Context(), r.PathValue("id"), req.Entries)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, SetServerNewGRFsResponse{Entries: nonNil(entries), Server: view})
}
