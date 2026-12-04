package api

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"openttd-server-manager/internal/updates"
)

// HealthResponse is the body of GET /api/health.
type HealthResponse struct {
	Status  string `json:"status"`
	Version string `json:"version"`
}

// PortRange is the range of game ports assigned to managed servers.
type PortRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// SystemInfo is the body of GET /api/v1/system/info.
type SystemInfo struct {
	Version          string    `json:"version"`
	GoVersion        string    `json:"goVersion"`
	OS               string    `json:"os"`
	Arch             string    `json:"arch"`
	OpenTTDBin       string    `json:"openttdBin"`
	OpenTTDAvailable bool      `json:"openttdAvailable"`
	OpenTTDVersion   string    `json:"openttdVersion"`
	DataDir          string    `json:"dataDir"`
	PortRange        PortRange `json:"portRange"`
	UptimeSeconds    int64     `json:"uptimeSeconds"`
	// Update tells whether a newer release of the manager exists.
	Update updates.Status `json:"update"`
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	WriteJSON(w, http.StatusOK, HealthResponse{Status: "ok", Version: s.version})
}

func (s *Server) handleSystemInfo(w http.ResponseWriter, r *http.Request) {
	available, version := s.openttd.check(r.Context())
	WriteJSON(w, http.StatusOK, SystemInfo{
		Version:          s.version,
		GoVersion:        runtime.Version(),
		OS:               runtime.GOOS,
		Arch:             runtime.GOARCH,
		OpenTTDBin:       s.cfg.OpenTTDBin,
		OpenTTDAvailable: available,
		OpenTTDVersion:   version,
		DataDir:          s.cfg.DataDir,
		PortRange:        PortRange{Start: s.cfg.PortRangeStart, End: s.cfg.PortRangeEnd},
		UptimeSeconds:    int64(time.Since(s.startedAt) / time.Second),
		Update:           s.updateStatus(r.Context()),
	})
}

// updateStatus returns the last known outcome of the update check, checking if
// that is stale.
func (s *Server) updateStatus(ctx context.Context) updates.Status {
	if s.updates == nil {
		return updates.Status{CurrentVersion: s.version}
	}
	return s.updates.Status(ctx)
}

func (s *Server) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	if s.updates == nil {
		WriteJSON(w, http.StatusOK, s.updateStatus(r.Context()))
		return
	}
	WriteJSON(w, http.StatusOK, s.updates.CheckNow(r.Context()))
}

const (
	probeTimeout   = 2 * time.Second
	probeMaxOutput = 64 << 10
)

// openttdProbe detects the OpenTTD binary and its version. The version is
// cached until the binary changes, so requests do not each spawn a process.
type openttdProbe struct {
	bin     string
	logger  *slog.Logger
	timeout time.Duration // defaults to probeTimeout

	mu      sync.Mutex
	key     binaryID
	version string
}

type binaryID struct {
	path    string
	size    int64
	modTime time.Time
}

func newOpenTTDProbe(bin string, logger *slog.Logger) *openttdProbe {
	return &openttdProbe{bin: bin, logger: logger}
}

func (p *openttdProbe) check(ctx context.Context) (available bool, version string) {
	path, err := exec.LookPath(p.bin)
	if err != nil {
		return false, ""
	}
	info, err := os.Stat(path)
	if err != nil {
		p.logger.Warn("inspect openttd binary", "path", path, "error", err)
		return false, ""
	}
	id := binaryID{path: path, size: info.Size(), modTime: info.ModTime()}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.key == id {
		return true, p.version
	}
	// A client that goes away must not leave a truncated result in the cache.
	timeout := p.timeout
	if timeout <= 0 {
		timeout = probeTimeout
	}
	version, err = readVersionWithTimeout(context.WithoutCancel(ctx), path, timeout)
	if err != nil {
		p.logger.Warn("read openttd version", "path", path, "error", err)
	}
	p.key, p.version = id, version
	return true, version
}

// ProbeOpenTTDVersion runs the OpenTTD binary bin and returns its release, such
// as "15.3".
func ProbeOpenTTDVersion(ctx context.Context, bin string) (string, error) {
	path, err := exec.LookPath(bin)
	if err != nil {
		return "", fmt.Errorf("find openttd binary: %w", err)
	}
	line, err := readVersion(ctx, path)
	if err != nil {
		return "", fmt.Errorf("read openttd version: %w", err)
	}
	return strings.TrimPrefix(line, "OpenTTD "), nil
}

// readVersion runs "<path> -h" and extracts the version line. The output is
// used even when the command fails, as long as it contains that line.
func readVersion(ctx context.Context, path string) (string, error) {
	return readVersionWithTimeout(ctx, path, probeTimeout)
}

func readVersionWithTimeout(ctx context.Context, path string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	out := &limitedBuffer{limit: probeMaxOutput}
	cmd := exec.CommandContext(ctx, path, "-h")
	cmd.Stdout = out
	cmd.Stderr = out
	// Do not wait for grandchildren that keep the output pipes open.
	cmd.WaitDelay = 500 * time.Millisecond

	err := cmd.Run()
	if version := parseVersion(out.String()); version != "" {
		return version, nil
	}
	return "", err
}

// parseVersion returns the first line of the form "OpenTTD <revision>".
func parseVersion(output string) string {
	for line := range strings.Lines(output) {
		line = strings.TrimSpace(line)
		rest, ok := strings.CutPrefix(line, "OpenTTD ")
		if ok && strings.ContainsAny(rest, "0123456789") {
			return line
		}
	}
	return ""
}

// limitedBuffer keeps the first limit bytes and discards the rest.
type limitedBuffer struct {
	buf   strings.Builder
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return b.buf.String() }
