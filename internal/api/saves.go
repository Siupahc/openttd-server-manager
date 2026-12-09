package api

import (
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	"openttd-server-manager/internal/saves"
)

// uploadFramingBytes is the room an upload body has for its framing, on top of
// the largest savegame.
const uploadFramingBytes = 1 << 20

// uploadBodyLimit bounds the multipart body of an upload: the largest savegame
// plus room for the framing.
func uploadBodyLimit(maxUploadBytes int64) int64 {
	if maxUploadBytes <= 0 {
		maxUploadBytes = saves.DefaultMaxUploadBytes
	}
	return maxUploadBytes + uploadFramingBytes
}

// Form fields of an upload.
const (
	uploadFileField      = "file"
	uploadOverwriteField = "overwrite"
)

// SaveListResponse is the body of GET /api/v1/servers/{id}/saves.
type SaveListResponse struct {
	Saves []saves.SaveFile `json:"saves"`
}

// SaveNowRequest is the body of POST /api/v1/servers/{id}/saves/save-now.
type SaveNowRequest struct {
	Name string `json:"name"`
}

// RenameSaveRequest is the body of POST /api/v1/servers/{id}/saves/rename.
type RenameSaveRequest struct {
	Path    string `json:"path"` // a saves.SaveFile path
	NewName string `json:"newName"`
}

// LoadSaveRequest is the body of POST /api/v1/servers/{id}/saves/load.
type LoadSaveRequest struct {
	Path string `json:"path"` // a saves.SaveFile path
}

func (s *Server) handleListSaves(w http.ResponseWriter, r *http.Request) {
	files, err := s.servers.ListSaves(r.PathValue("id"))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if files == nil {
		files = []saves.SaveFile{}
	}
	WriteJSON(w, http.StatusOK, SaveListResponse{Saves: files})
}

func (s *Server) handleSaveNow(w http.ResponseWriter, r *http.Request) {
	var req SaveNowRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	file, err := s.servers.SaveNow(r.Context(), r.PathValue("id"), req.Name)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusCreated, file)
}

// uploadReader remembers why reading an upload failed, which tells a broken
// request apart from a failure to store it.
type uploadReader struct {
	r   io.Reader
	err error
}

func (u *uploadReader) Read(p []byte) (int, error) {
	n, err := u.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		u.err = err
	}
	return n, err
}

// writeUploadReadError reports why the multipart body of an upload could not be
// read.
func writeUploadReadError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		WriteError(w, http.StatusRequestEntityTooLarge, CodeTooLarge, "request body is too large")
		return
	}
	WriteError(w, http.StatusBadRequest, CodeInvalidInput, "request body is not a valid multipart form")
}

// multipartForm reads the body of r as a multipart/form-data stream of at most
// limit bytes.
func multipartForm(w http.ResponseWriter, r *http.Request, limit int64) (*multipart.Reader, bool) {
	// MultipartReader would accept multipart/mixed as well.
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err == nil && mediaType == "multipart/form-data" {
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		if form, err := r.MultipartReader(); err == nil {
			return form, true
		}
	}
	WriteError(w, http.StatusBadRequest, CodeInvalidInput, "request body must be multipart/form-data")
	return nil, false
}

// uploadStore stores the content of an uploaded file and returns the body of the
// response.
type uploadStore func(filename string, body io.Reader, overwrite bool) (any, error)

// handleUploadSave uploads a savegame or scenario.
func (s *Server) handleUploadSave(w http.ResponseWriter, r *http.Request) {
	s.receiveUpload(w, r, s.uploadBodyLimit, func(filename string, body io.Reader, overwrite bool) (any, error) {
		return s.servers.UploadSave(r.Context(), r.PathValue("id"), filename, body, overwrite)
	})
}

// receiveUpload streams the "file" field of a form of at most limit bytes into
// store, without buffering it. An "overwrite" field only counts if it precedes
// the file.
func (s *Server) receiveUpload(w http.ResponseWriter, r *http.Request, limit int64, store uploadStore) {
	form, ok := multipartForm(w, r, limit)
	if !ok {
		return
	}
	overwrite := r.URL.Query().Get(uploadOverwriteField) == "true"
	for {
		part, err := form.NextPart()
		// Only a bare io.EOF is the regular end of the form: a body cut short
		// yields an error wrapping it.
		if err == io.EOF {
			WriteError(w, http.StatusBadRequest, CodeInvalidInput, "form field file is required")
			return
		}
		if err != nil {
			writeUploadReadError(w, err)
			return
		}
		switch part.FormName() {
		case uploadOverwriteField:
			// Anything longer than "true" is not "true".
			value, err := io.ReadAll(io.LimitReader(part, 8))
			if err != nil {
				writeUploadReadError(w, err)
				return
			}
			overwrite = overwrite || strings.TrimSpace(string(value)) == "true"
		case uploadFileField:
			s.storeUpload(w, r, part, overwrite, store)
			return
		}
	}
}

func (s *Server) storeUpload(w http.ResponseWriter, r *http.Request, part *multipart.Part,
	overwrite bool, store uploadStore) {
	filename := part.FileName()
	if filename == "" {
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, "form field file needs a filename")
		return
	}
	body := &uploadReader{r: part}
	stored, err := store(filename, body, overwrite)
	switch {
	case err != nil && body.err != nil:
		writeUploadReadError(w, body.err)
	case err != nil:
		s.serverError(w, r, err)
	default:
		WriteJSON(w, http.StatusCreated, stored)
	}
}

// savePathQuery returns the savegame named by the "path" query parameter.
func savePathQuery(w http.ResponseWriter, r *http.Request) (string, bool) {
	return requiredQuery(w, r, "path")
}

// requiredQuery returns the query parameter name, which must not be empty.
func requiredQuery(w http.ResponseWriter, r *http.Request, name string) (string, bool) {
	value := r.URL.Query().Get(name)
	if value == "" {
		WriteError(w, http.StatusBadRequest, CodeInvalidInput, "query parameter "+name+" is required")
		return "", false
	}
	return value, true
}

func (s *Server) handleDownloadSave(w http.ResponseWriter, r *http.Request) {
	path, ok := savePathQuery(w, r)
	if !ok {
		return
	}
	f, file, err := s.servers.OpenSave(r.PathValue("id"), path)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	defer f.Close() // read only: a close error cannot lose data

	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": file.Name})
	s.sendDownload(w, r, f, "application/octet-stream", disposition, file.SizeBytes)
}

// sendDownload sends size bytes of content as an attachment.
func (s *Server) sendDownload(w http.ResponseWriter, r *http.Request, content io.Reader,
	contentType, disposition string, size int64) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Content-Disposition", disposition)
	h.Set("Content-Length", strconv.FormatInt(size, 10))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	// Never send more than announced, even if the file is growing. Should it
	// have shrunk, the connection is closed short and the client notices.
	if _, err := io.CopyN(w, content, size); err != nil {
		s.logger.DebugContext(r.Context(), "send download", "path", r.URL.Path, "error", err)
	}
}

func (s *Server) handleRenameSave(w http.ResponseWriter, r *http.Request) {
	var req RenameSaveRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	file, err := s.servers.RenameSave(r.Context(), r.PathValue("id"), req.Path, req.NewName)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	WriteJSON(w, http.StatusOK, file)
}

func (s *Server) handleLoadSave(w http.ResponseWriter, r *http.Request) {
	var req LoadSaveRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	id := r.PathValue("id")
	if err := s.servers.LoadSave(r.Context(), id, req.Path); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.writeServer(w, r, id)
}

func (s *Server) handleDeleteSave(w http.ResponseWriter, r *http.Request) {
	path, ok := savePathQuery(w, r)
	if !ok {
		return
	}
	if err := s.servers.DeleteSave(r.Context(), r.PathValue("id"), path); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeNoContent(w)
}
