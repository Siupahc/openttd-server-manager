package server

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"openttd-server-manager/internal/openttd/ini"
)

const (
	idPrefix = "srv_"
	idBytes  = 6

	serverDirPerm = 0o750
	saveDirName   = "save"
	logsDirName   = "logs"
)

var idPattern = regexp.MustCompile(`^srv_[0-9a-f]{12}$`)

func newID() (string, error) {
	b := make([]byte, idBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate server id: %w", err)
	}
	return idPrefix + hex.EncodeToString(b), nil
}

// record is a row of the servers table.
type record struct {
	ID          string
	Name        string
	Description string
	GamePort    int
	AdminPort   int
	AutoRestart bool
	AutoStart   bool
	// StartupSave is a canonical savegame path, empty for none.
	StartupSave        string
	LoadLatestAutosave bool
	// OpenTTDVersion is the pinned release, empty for the default binary.
	OpenTTDVersion string
	// PublicStatus enables the unauthenticated status page of the server.
	PublicStatus bool
	// PublicHost is the hostname or IP shown in invites, without port; empty
	// falls back to the host the panel is reached on.
	PublicHost string
	// AdminAccess tells the admin port and its password to signed in users, for
	// other tools to connect with.
	AdminAccess bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// store accesses the servers table. The database has a single connection, so
// no method may issue a query while it holds open rows.
type store struct{ db *sql.DB }

func (s store) insert(ctx context.Context, r record) error {
	const query = `INSERT INTO servers
		(id, name, description, game_port, admin_port, auto_restart, auto_start,
		startup_save, load_latest_autosave, openttd_version, public_status, public_host,
		admin_access, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	if _, err := s.db.ExecContext(ctx, query,
		r.ID, r.Name, r.Description, r.GamePort, r.AdminPort, r.AutoRestart, r.AutoStart,
		r.StartupSave, r.LoadLatestAutosave, r.OpenTTDVersion, r.PublicStatus, r.PublicHost,
		r.AdminAccess, r.CreatedAt.Format(time.RFC3339Nano), r.UpdatedAt.Format(time.RFC3339Nano),
	); err != nil {
		return fmt.Errorf("insert server %s: %w", r.ID, err)
	}
	return nil
}

// update persists the editable columns of a server. Ports and creation time
// never change.
func (s store) update(ctx context.Context, r record) error {
	const query = `UPDATE servers SET name = ?, description = ?, auto_restart = ?, auto_start = ?,
		startup_save = ?, load_latest_autosave = ?, openttd_version = ?, public_status = ?,
		public_host = ?, admin_access = ?, updated_at = ? WHERE id = ?`
	result, err := s.db.ExecContext(ctx, query,
		r.Name, r.Description, r.AutoRestart, r.AutoStart, r.StartupSave, r.LoadLatestAutosave,
		r.OpenTTDVersion, r.PublicStatus, r.PublicHost, r.AdminAccess,
		r.UpdatedAt.Format(time.RFC3339Nano), r.ID)
	if err != nil {
		return fmt.Errorf("update server %s: %w", r.ID, err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("update server %s: %w", r.ID, err)
	}
	if n != 1 {
		return fmt.Errorf("update server %s: %w", r.ID, ErrNotFound)
	}
	return nil
}

func (s store) list(ctx context.Context) (records []record, err error) {
	const query = `SELECT id, name, description, game_port, admin_port, auto_restart, auto_start,
		startup_save, load_latest_autosave, openttd_version, public_status, public_host,
		admin_access, created_at, updated_at FROM servers ORDER BY created_at, id`
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("list servers: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("list servers: close rows: %w", cerr))
		}
	}()
	for rows.Next() {
		var r record
		var created, updated string
		if err := rows.Scan(&r.ID, &r.Name, &r.Description, &r.GamePort, &r.AdminPort,
			&r.AutoRestart, &r.AutoStart, &r.StartupSave, &r.LoadLatestAutosave,
			&r.OpenTTDVersion, &r.PublicStatus, &r.PublicHost, &r.AdminAccess, &created, &updated); err != nil {
			return nil, fmt.Errorf("list servers: scan: %w", err)
		}
		if r.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
			return nil, fmt.Errorf("server %s: parse created_at: %w", r.ID, err)
		}
		if r.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated); err != nil {
			return nil, fmt.Errorf("server %s: parse updated_at: %w", r.ID, err)
		}
		records = append(records, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list servers: %w", err)
	}
	return records, nil
}

// usedPorts returns every game and admin port assigned to a server.
func (s store) usedPorts(ctx context.Context) (map[int]bool, error) {
	records, err := s.list(ctx)
	if err != nil {
		return nil, err
	}
	used := make(map[int]bool, 2*len(records))
	for _, r := range records {
		used[r.GamePort], used[r.AdminPort] = true, true
	}
	return used, nil
}

func (s store) delete(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM servers WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete server %s: %w", id, err)
	}
	return nil
}

// serverDir returns the directory of a server. Rejecting every ID we could not
// have generated rules out path traversal.
func serverDir(root, id string) (string, error) {
	if !idPattern.MatchString(id) {
		return "", fmt.Errorf("%w: malformed server id %q", ErrInvalidInput, id)
	}
	return filepath.Join(root, id), nil
}

// writeServerDir creates the directory layout and configuration of a new
// server. It fails if the directory already exists.
func writeServerDir(dir string, configs *ini.ServerConfigs) (err error) {
	if err := os.MkdirAll(filepath.Dir(dir), serverDirPerm); err != nil {
		return fmt.Errorf("create servers directory: %w", err)
	}
	if err := os.Mkdir(dir, serverDirPerm); err != nil {
		return fmt.Errorf("create server directory: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(dir))
		}
	}()
	for _, sub := range []string{saveDirName, logsDirName} {
		if err := os.Mkdir(filepath.Join(dir, sub), serverDirPerm); err != nil {
			return fmt.Errorf("create %s directory: %w", sub, err)
		}
	}
	return ini.WriteServerConfigs(dir, configs)
}

// loadConfigs reads the three configuration files of a server.
func loadConfigs(dir string) (*ini.ServerConfigs, error) {
	var configs ini.ServerConfigs
	for _, f := range []struct {
		name string
		into **ini.File
	}{
		{ini.MainConfigName, &configs.Main},
		{ini.PrivateConfigName, &configs.Private},
		{ini.SecretsConfigName, &configs.Secrets},
	} {
		file, err := ini.LoadFile(filepath.Join(dir, f.name))
		if err != nil {
			return nil, fmt.Errorf("load %s: %w", f.name, err)
		}
		*f.into = file
	}
	return &configs, nil
}

// upgradeBindAddresses brings the bind addresses of a server created by an
// older manager (IPv4 only) up to date. It runs before any server starts.
func upgradeBindAddresses(dir string, configs *ini.ServerConfigs) error {
	changed, err := ini.ApplyBindAddresses(configs.Private)
	if err != nil || !changed {
		return err
	}
	if err := ini.WriteServerConfigs(dir, configs); err != nil {
		return fmt.Errorf("write bind addresses: %w", err)
	}
	return nil
}

// summarize extracts the non-secret settings. Absent keys are left zero.
func summarize(c *ini.ServerConfigs) ConfigSummary {
	text := func(f *ini.File, section, key string) string {
		v, _ := f.Get(section, key)
		return ini.Unquote(v)
	}
	number := func(section, key string) int {
		n, err := strconv.Atoi(text(c.Main, section, key))
		if err != nil {
			return 0
		}
		return n
	}
	summary := ConfigSummary{
		ServerGameType:    text(c.Main, "network", "server_game_type"),
		MaxClients:        number("network", "max_clients"),
		MaxCompanies:      number("network", "max_companies"),
		MinActiveClients:  number("network", "min_active_clients"),
		MapX:              number("game_creation", "map_x"),
		MapY:              number("game_creation", "map_y"),
		Landscape:         text(c.Main, "game_creation", "landscape"),
		StartingYear:      number("game_creation", "starting_year"),
		TownName:          text(c.Main, "game_creation", "town_name"),
		Autosave:          autosaveName(text(c.Main, "gui", "autosave_interval")),
		HasServerPassword: text(c.Secrets, "network", "server_password") != "",
		HasRconPassword:   text(c.Secrets, "network", "rcon_password") != "",
		Wallclock:         text(c.Main, "economy", "timekeeping_units") == "1",
	}
	if summary.Wallclock {
		summary.CalendarYearMinutes = defaultCalendarYearMinutes
		if text(c.Main, "economy", "minutes_per_calendar_year") != "" {
			summary.CalendarYearMinutes = number("economy", "minutes_per_calendar_year")
		}
	}
	return summary
}

// autosaveName turns gui.autosave_interval (minutes) back into the preset names
// accepted by CreateRequest.Autosave.
func autosaveName(minutes string) string {
	switch minutes {
	case "0":
		return "off"
	case "10":
		return "monthly"
	case "30":
		return "quarterly"
	case "60":
		return "half year"
	case "120":
		return "yearly"
	default:
		return minutes
	}
}
