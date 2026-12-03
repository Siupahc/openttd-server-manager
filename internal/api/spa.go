package api

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"
)

const indexFile = "index.html"

const notBuiltHint = `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>Frontend not built</title></head>
<body>
<h1>The web interface has not been built yet</h1>
<p>Run <code>npm run build</code> in <code>web/</code> and rebuild the server,
or use the Vite dev server (<code>npm run dev</code>, http://localhost:5173) during development.</p>
</body>
</html>
`

// spaHandler serves the single page application: existing files as they are and
// index.html for every other path, so that client-side routing works.
type spaHandler struct {
	files  fs.FS
	logger *slog.Logger
}

func newSPAHandler(files fs.FS, logger *slog.Logger) *spaHandler {
	return &spaHandler{files: files, logger: logger}
}

func (h *spaHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET, HEAD")
		return
	}

	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if isPublicFile(name) {
		content, err := h.read(name)
		if err == nil {
			serve(w, r, name, content)
			return
		}
		if !errors.Is(err, fs.ErrNotExist) {
			h.fail(w, err)
			return
		}
	}

	content, err := h.read(indexFile)
	switch {
	case err == nil:
		serve(w, r, indexFile, content)
	case errors.Is(err, fs.ErrNotExist):
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusServiceUnavailable)
		if _, err := w.Write([]byte(notBuiltHint)); err != nil {
			h.logger.Debug("write response", "error", err)
		}
	default:
		h.fail(w, err)
	}
}

// isPublicFile rejects invalid paths and dotfiles such as .gitkeep.
func isPublicFile(name string) bool {
	if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00") {
		return false
	}
	for segment := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(segment, ".") {
			return false
		}
	}
	return true
}

// read returns the content of a regular file. Directories count as missing.
func (h *spaHandler) read(name string) ([]byte, error) {
	info, err := fs.Stat(h.files, name)
	if err != nil {
		return nil, fmt.Errorf("stat %q: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%q is not a file: %w", name, fs.ErrNotExist)
	}
	content, err := fs.ReadFile(h.files, name)
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", name, err)
	}
	return content, nil
}

func (h *spaHandler) fail(w http.ResponseWriter, err error) {
	h.logger.Error("serve web asset", "error", err)
	WriteError(w, http.StatusInternalServerError, CodeInternal, "internal server error")
}

func serve(w http.ResponseWriter, r *http.Request, name string, content []byte) {
	header := w.Header()
	// Set the common types explicitly: the system MIME table is unreliable,
	// notably on Windows. ServeContent detects all others.
	if ct := contentType(path.Ext(name)); ct != "" {
		header.Set("Content-Type", ct)
	}
	// Vite puts content hashes into the names of everything under assets/.
	if strings.HasPrefix(name, "assets/") {
		header.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		header.Set("Cache-Control", "no-cache")
	}
	header.Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(content))
}

func contentType(ext string) string {
	switch strings.ToLower(ext) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json", ".map":
		return contentTypeJSON
	case ".svg":
		return "image/svg+xml"
	case ".wasm":
		return "application/wasm"
	case ".woff2":
		return "font/woff2"
	default:
		return ""
	}
}
