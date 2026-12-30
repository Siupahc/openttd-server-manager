package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
	"openttd-server-manager/internal/openttd/ini"
	"openttd-server-manager/internal/openttd/settings"
	"openttd-server-manager/internal/openttd/versions"
	"openttd-server-manager/internal/saves"
)

const settingServerName = "network.server_name"

// rawPendingPrefix marks a hand-edited file in RuntimeState.PendingRestart.
const rawPendingPrefix = "raw:"

// UpdateServerRequest changes the metadata of a server. Nil fields are left as
// they are.
type UpdateServerRequest struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	AutoRestart *bool   `json:"autoRestart,omitempty"`
	AutoStart   *bool   `json:"autoStart,omitempty"`
	// StartupSave is a saves.SaveFile path; empty clears it.
	StartupSave        *string `json:"startupSave,omitempty"`
	LoadLatestAutosave *bool   `json:"loadLatestAutosave,omitempty"`
	// OpenTTDVersion pins an installed release; empty selects the default
	// binary. An active server only changes when restarted.
	OpenTTDVersion *string `json:"openttdVersion,omitempty"`
	// PublicStatus enables the read-only status page that needs no login.
	PublicStatus *bool `json:"publicStatus,omitempty"`
	// PublicHost is a hostname or IP without scheme, port or path; see
	// validatePublicHost. Empty clears it.
	PublicHost *string `json:"publicHost,omitempty"`
	// AdminAccess lets signed in users read the admin port and its password,
	// for other tools to connect with; see Manager.GetAdminAccess.
	AdminAccess *bool `json:"adminAccess,omitempty"`
}

// fields names what the request changes.
func (r UpdateServerRequest) fields() []string {
	var names []string
	for _, f := range []struct {
		name string
		set  bool
	}{
		{"name", r.Name != nil},
		{"description", r.Description != nil},
		{"auto restart", r.AutoRestart != nil},
		{"auto start", r.AutoStart != nil},
		{"startup save", r.StartupSave != nil},
		{"load latest autosave", r.LoadLatestAutosave != nil},
		{"OpenTTD version", r.OpenTTDVersion != nil},
		{"public status", r.PublicStatus != nil},
		{"public host", r.PublicHost != nil},
		{"admin port access", r.AdminAccess != nil},
	} {
		if f.set {
			names = append(names, f.name)
		}
	}
	return names
}

// SettingsResponse is the settings catalog together with the values of a server.
type SettingsResponse struct {
	// Flavor and Version tell whose settings Categories, Catalog and Values are:
	// those of ServerView.Flavor and ServerView.EffectiveVersion, the release the
	// server starts next time. An empty Version, or one that is not a release,
	// stands for the newest release of Flavor.
	Flavor         settings.Flavor         `json:"flavor"`
	Version        string                  `json:"version"`
	Categories     []settings.CategoryInfo `json:"categories"`
	Catalog        []settings.SettingDef   `json:"catalog"`
	Values         map[string]any          `json:"values"`     // without passwords
	SecretsSet     map[string]bool         `json:"secretsSet"` // password ID -> non-empty
	PendingRestart []string                `json:"pendingRestart"`
}

// Localized returns r with its categories and catalog described in a language,
// see settings.LocalizeCatalog. Setting IDs, values and units stay as they are.
func (r SettingsResponse) Localized(language string) SettingsResponse {
	r.Categories = settings.LocalizeCategories(r.Categories, language)
	r.Catalog = settings.LocalizeCatalog(r.Catalog, r.Flavor, language)
	return r
}

// PatchSettingsResult reports what became of a settings patch.
type PatchSettingsResult struct {
	// AppliedLive lists the settings of this patch that took effect on the
	// running server. Never nil.
	AppliedLive []string `json:"appliedLive"`
	// PendingRestart is RuntimeState.PendingRestart after the patch, including
	// what earlier changes left there. Never nil.
	PendingRestart []string `json:"pendingRestart"`
	// LiveErrors explains, by setting ID, why live settings could not be
	// applied. They are saved and pending a restart.
	LiveErrors map[string]string `json:"liveErrors,omitempty"`
	Settings   SettingsResponse  `json:"settings"`
	Server     ServerView        `json:"server"`
}

// RawConfigResponse is the content of a configuration file.
type RawConfigResponse struct {
	File    settings.ConfigFile `json:"file"`
	Content string              `json:"content"`
}

// lockConfig looks a server up and takes its configuration lock; call the
// returned function to release it.
func (m *Manager) lockConfig(id string) (*instance, func(), error) {
	i, err := m.lookup(id)
	if err != nil {
		return nil, nil, err
	}
	i.cfgMu.Lock()
	if i.isDeleted() {
		i.cfgMu.Unlock()
		return nil, nil, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	return i, i.cfgMu.Unlock, nil
}

// lockForChange is lockConfig for operations that modify a server.
func (m *Manager) lockForChange(ctx context.Context, id string) (*instance, func(), error) {
	i, release, err := m.lockConfig(id)
	if err != nil {
		return nil, nil, err
	}
	if m.isClosing() {
		release()
		return nil, nil, errShuttingDown
	}
	if err := ctx.Err(); err != nil {
		release()
		return nil, nil, fmt.Errorf("change server %s: %w", id, err)
	}
	return i, release, nil
}

func settingsError(err error) error {
	switch {
	case errors.Is(err, settings.ErrForbiddenConfig):
		return fmt.Errorf("%w: %w", ErrForbidden, err)
	case errors.Is(err, settings.ErrInvalidSetting):
		return fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	return err
}

// commit writes changed configuration files and a changed record, either of
// which may be nil, and then adopts them. previous holds the files being
// replaced; they are restored if the database refuses the record. The caller
// holds i.cfgMu.
func (m *Manager) commit(ctx context.Context, i *instance, configs, previous *ini.ServerConfigs, rec *record) error {
	if configs != nil {
		if err := ini.WriteServerConfigs(i.dir, configs); err != nil {
			return fmt.Errorf("save configuration of server %s: %w", i.id, err)
		}
	}
	if rec != nil {
		// A cancelled request must not leave the files and the database apart.
		if err := m.store.update(context.WithoutCancel(ctx), *rec); err != nil {
			if configs != nil {
				err = errors.Join(err, ini.WriteServerConfigs(i.dir, previous))
			}
			return err
		}
	}
	var summary ConfigSummary
	if configs != nil {
		summary = summarize(configs)
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if configs != nil {
		i.config = summary
	}
	if rec != nil {
		i.rec = *rec
		if !rec.AutoRestart {
			i.cancelRestartLocked()
		}
	}
	return nil
}

// publishConfig announces the current view of a server and returns it.
func (m *Manager) publishConfig(i *instance) ServerView {
	i.mu.Lock()
	defer i.mu.Unlock()
	view := i.viewLocked()
	m.publish(i, events.TypeServerConfigChanged, view)
	return view
}

// refusalMarkers are found in the messages with which the OpenTTD console turns
// a command down. The commands the manager checks are silent on success.
var refusalMarkers = []string{
	"cannot", "not available", "not a valid", "not a savegame", "not a scenario", "not a directory",
	"no such file", "unknown setting", "not found", "failed", "error",
}

// refusalLine returns the first line of rcon output that reports a failure.
func refusalLine(lines []admin.RconLine) (string, bool) {
	for _, l := range lines {
		lower := strings.ToLower(l.Output)
		for _, marker := range refusalMarkers {
			if strings.Contains(lower, marker) {
				return l.Output, true
			}
		}
	}
	return "", false
}

// applyLive sends one live setting to a running server. Errors about passwords
// carry no detail, which might repeat the value.
func applyLive(ctx context.Context, client AdminClient, c settings.Change) error {
	lines, err := client.Rcon(ctx, c.RconCommand)
	if err != nil {
		if c.Def.Sensitive {
			return errors.New("the new value could not be sent over the admin port")
		}
		return fmt.Errorf("send over the admin port: %w", err)
	}
	if line, refused := refusalLine(lines); refused {
		if c.Def.Sensitive {
			return errors.New("OpenTTD refused the new value")
		}
		return fmt.Errorf("OpenTTD refused it: %s", line)
	}
	return nil
}

// applyChanges brings changes that were saved to disk to an active server: live
// settings are sent to the console, everything else is marked as pending a
// restart. It returns the settings that took effect, never nil, and the reasons
// of those that failed. The caller holds i.cfgMu.
//
// The commands bypass RunCommand, which would record passwords.
func (m *Manager) applyChanges(ctx context.Context, i *instance, changes []settings.Change) (applied []string, failed map[string]string) {
	applied = []string{}
	x, client := i.activeRun()
	if x == nil {
		return applied, nil
	}
	running := settings.BuildOf(i.runningVersion())
	// The files are written already: finish the job even if the caller left.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), m.timing.CommandTimeout)
	defer cancel()
	var waiting []string
	for _, c := range changes {
		id := c.Def.ID
		// The process may still be of another release than the one the change was
		// made for, if the version of the server was changed meanwhile.
		if client == nil || !c.LiveIn(running) {
			waiting = append(waiting, id)
			continue
		}
		if err := applyLive(ctx, client, c); err != nil {
			if failed == nil {
				failed = map[string]string{}
			}
			failed[id] = err.Error()
			waiting = append(waiting, id)
			m.logger.Warn("apply setting live", "serverId", i.id, "change", c, "error", err)
			m.systemLog(i, fmt.Sprintf("Could not apply setting live, it needs a restart: %s: %v", c.String(), err))
			continue
		}
		applied = append(applied, id)
		m.systemLog(i, "Applied live setting: "+c.String())
	}
	i.markPending(x, waiting, applied)
	return applied, failed
}

func serverName(build settings.Build, configs *ini.ServerConfigs) string {
	name, _ := settings.ReadSnapshotFor(build, configs).Values[settingServerName].(string)
	return name
}

// UpdateServer changes the metadata of a server. A new name is also written to
// private.cfg and, if the server runs, applied live.
func (m *Manager) UpdateServer(ctx context.Context, id string, req UpdateServerRequest) (ServerView, error) {
	var note activityNote
	defer func() { m.record(ctx, id, note) }() // after cfgMu is released
	if req.OpenTTDVersion != nil {
		m.versionMu.RLock() // until the pin is saved
		defer m.versionMu.RUnlock()
	}
	i, release, err := m.lockForChange(ctx, id)
	if err != nil {
		return ServerView{}, err
	}
	defer release()

	rec := i.record()
	previousVersion := rec.OpenTTDVersion
	// The settings of the version the server has now; a pin changed by this
	// request only takes effect on the next start.
	build := settings.BuildOf(m.effectiveVersion(rec.OpenTTDVersion))
	var configs, previous *ini.ServerConfigs
	var changes []settings.Change
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			return ServerView{}, fmt.Errorf("%w: server name is required", ErrInvalidInput)
		}
		if previous, err = loadConfigs(i.dir); err != nil {
			return ServerView{}, fmt.Errorf("update server %s: %w", id, err)
		}
		if configs, err = loadConfigs(i.dir); err != nil {
			return ServerView{}, fmt.Errorf("update server %s: %w", id, err)
		}
		if changes, err = settings.ApplyPatchFor(build, configs, map[string]any{settingServerName: name}); err != nil {
			return ServerView{}, settingsError(err)
		}
		rec.Name = serverName(build, configs)
		if len(changes) == 0 {
			configs = nil
		}
	}
	if req.Description != nil {
		description := strings.TrimSpace(*req.Description)
		if len(description) > maxDescriptionBytes || !utf8.ValidString(description) {
			return ServerView{}, fmt.Errorf("%w: description must be valid UTF-8 of at most %d bytes", ErrInvalidInput, maxDescriptionBytes)
		}
		rec.Description = description
	}
	if req.AutoRestart != nil {
		rec.AutoRestart = *req.AutoRestart
	}
	if req.AutoStart != nil {
		rec.AutoStart = *req.AutoStart
	}
	if req.LoadLatestAutosave != nil {
		rec.LoadLatestAutosave = *req.LoadLatestAutosave
	}
	if req.StartupSave != nil {
		if rec.StartupSave = *req.StartupSave; rec.StartupSave != "" {
			// A bad reference in the request is not a missing server.
			file, err := i.saves.Stat(rec.StartupSave)
			switch {
			case errors.Is(err, saves.ErrNotFound):
				return ServerView{}, fmt.Errorf("%w: startup save %q not found", ErrInvalidInput, rec.StartupSave)
			case err != nil:
				return ServerView{}, mapSavesErr(err)
			}
			// The save has to suit the version the server starts with, which this
			// request may change too.
			pin := rec.OpenTTDVersion
			if req.OpenTTDVersion != nil {
				pin = *req.OpenTTDVersion
			}
			if err := checkSaveFlavor(file, versions.FlavorOf(m.effectiveVersion(pin))); err != nil {
				return ServerView{}, err
			}
		}
	}
	if req.PublicStatus != nil {
		rec.PublicStatus = *req.PublicStatus
	}
	if req.AdminAccess != nil {
		rec.AdminAccess = *req.AdminAccess
	}
	if req.PublicHost != nil {
		host, err := validatePublicHost(*req.PublicHost)
		if err != nil {
			return ServerView{}, err
		}
		rec.PublicHost = host
	}
	// An unchanged pin is not checked again: a version that went missing must
	// not block other changes.
	if req.OpenTTDVersion != nil && *req.OpenTTDVersion != previousVersion {
		// Once the default release is installed, every server is pinned: one
		// following the default binary would change release with it.
		if *req.OpenTTDVersion == "" && m.installedDefaultVersion() != "" {
			return ServerView{}, fmt.Errorf("%w: choose an installed OpenTTD version", ErrInvalidInput)
		}
		if err := m.checkVersion(*req.OpenTTDVersion); err != nil {
			return ServerView{}, err
		}
		rec.OpenTTDVersion = *req.OpenTTDVersion
	}
	rec.UpdatedAt = time.Now().UTC()

	if err := m.commit(ctx, i, configs, previous, &rec); err != nil {
		return ServerView{}, fmt.Errorf("update server %s: %w", id, err)
	}
	m.applyChanges(ctx, i, changes)
	if rec.OpenTTDVersion != previousVersion {
		i.markVersionPending()
	}
	if changed := req.fields(); len(changed) > 0 {
		note = noteFrom(ctx, activity.ActionConfigUpdated, "Updated server: "+strings.Join(changed, ", "))
	}
	return m.publishConfig(i), nil
}

func settingsResponse(version string, configs *ini.ServerConfigs, pending []string) SettingsResponse {
	build := settings.BuildOf(version)
	snapshot := settings.ReadSnapshotFor(build, configs)
	return SettingsResponse{
		Flavor:         build.Flavor(),
		Version:        version,
		Categories:     settings.CategoriesFor(build),
		Catalog:        settings.CatalogFor(build),
		Values:         snapshot.Values,
		SecretsSet:     snapshot.SecretsSet,
		PendingRestart: pending,
	}
}

// GetSettings returns the editable settings of a server. Passwords are only
// reported as set or not.
func (m *Manager) GetSettings(id string) (SettingsResponse, error) {
	i, release, err := m.lockConfig(id)
	if err != nil {
		return SettingsResponse{}, err
	}
	defer release()
	configs, err := loadConfigs(i.dir)
	if err != nil {
		return SettingsResponse{}, fmt.Errorf("read settings of server %s: %w", id, err)
	}
	return settingsResponse(i.effectiveVersion(), configs, i.pendingRestart()), nil
}

// PatchSettings changes settings, given as setting ID to new value. They are
// saved to the configuration files and, as far as possible, applied to a running
// server.
func (m *Manager) PatchSettings(ctx context.Context, id string, patch map[string]any) (PatchSettingsResult, error) {
	var note activityNote
	defer func() { m.record(ctx, id, note) }() // after cfgMu is released
	i, release, err := m.lockForChange(ctx, id)
	if err != nil {
		return PatchSettingsResult{}, err
	}
	defer release()

	previous, err := loadConfigs(i.dir)
	if err != nil {
		return PatchSettingsResult{}, fmt.Errorf("patch settings of server %s: %w", id, err)
	}
	configs, err := loadConfigs(i.dir)
	if err != nil {
		return PatchSettingsResult{}, fmt.Errorf("patch settings of server %s: %w", id, err)
	}
	version := i.effectiveVersion()
	build := settings.BuildOf(version)
	changes, err := settings.ApplyPatchFor(build, configs, patch)
	if err != nil {
		return PatchSettingsResult{}, settingsError(err)
	}
	result := func(applied []string, failed map[string]string, view ServerView) PatchSettingsResult {
		pending := view.Runtime.PendingRestart
		return PatchSettingsResult{
			AppliedLive:    applied,
			PendingRestart: pending,
			LiveErrors:     failed,
			Settings:       settingsResponse(version, configs, pending),
			Server:         view,
		}
	}
	if len(changes) == 0 {
		return result([]string{}, nil, i.view()), nil
	}

	var rec *record
	for _, c := range changes {
		if c.Def.ID == settingServerName {
			renamed := i.record()
			renamed.Name, renamed.UpdatedAt = serverName(build, configs), time.Now().UTC()
			rec = &renamed
		}
	}
	if err := m.commit(ctx, i, configs, previous, rec); err != nil {
		return PatchSettingsResult{}, fmt.Errorf("patch settings of server %s: %w", id, err)
	}
	applied, failed := m.applyChanges(ctx, i, changes)
	// Only the names: values may be passwords.
	changed := make([]string, len(changes))
	for n, c := range changes {
		changed[n] = c.Def.ID
	}
	note = noteFrom(ctx, activity.ActionConfigUpdated, "Changed settings: "+strings.Join(changed, ", "))
	return result(applied, failed, m.publishConfig(i)), nil
}

// rawEditable rejects every file but those a user may see and edit.
func rawEditable(file settings.ConfigFile) error {
	if file != settings.FileMain && file != settings.FilePrivate {
		return fmt.Errorf("%w: only %s and %s are accessible", ErrForbidden, settings.FileMain, settings.FilePrivate)
	}
	return nil
}

// GetRawConfig returns the content of openttd.cfg or private.cfg.
func (m *Manager) GetRawConfig(id string, file settings.ConfigFile) (RawConfigResponse, error) {
	i, release, err := m.lockConfig(id)
	if err != nil {
		return RawConfigResponse{}, err
	}
	defer release()
	if err := rawEditable(file); err != nil {
		return RawConfigResponse{}, err
	}
	content, err := os.ReadFile(filepath.Join(i.dir, string(file)))
	if err != nil {
		return RawConfigResponse{}, fmt.Errorf("read %s of server %s: %w", file, id, err)
	}
	return RawConfigResponse{File: file, Content: string(content)}, nil
}

// PutRawConfig replaces openttd.cfg or private.cfg with a hand-edited version.
// An active server only reads it when restarted.
func (m *Manager) PutRawConfig(ctx context.Context, id string, file settings.ConfigFile, content string) (ServerView, error) {
	var note activityNote
	defer func() { m.record(ctx, id, note) }() // after cfgMu is released
	i, release, err := m.lockForChange(ctx, id)
	if err != nil {
		return ServerView{}, err
	}
	defer release()
	if err := rawEditable(file); err != nil {
		return ServerView{}, err
	}

	previous, err := loadConfigs(i.dir)
	if err != nil {
		return ServerView{}, fmt.Errorf("replace %s of server %s: %w", file, id, err)
	}
	parsed, err := settings.ValidateRawINI(file, content, previous)
	if err != nil {
		return ServerView{}, settingsError(err)
	}
	configs := *previous
	if file == settings.FileMain {
		configs.Main = parsed
	} else {
		configs.Private = parsed
	}

	var rec *record
	if file == settings.FilePrivate {
		value, _ := parsed.Get("network", "server_name")
		current := i.record()
		if name := ini.Unquote(value); name != "" && name != current.Name {
			current.Name, current.UpdatedAt = name, time.Now().UTC()
			rec = &current
		}
	}
	if err := m.commit(ctx, i, &configs, previous, rec); err != nil {
		return ServerView{}, fmt.Errorf("replace %s of server %s: %w", file, id, err)
	}
	x, _ := i.activeRun()
	i.markPending(x, []string{rawPendingPrefix + string(file)}, nil)
	note = noteFrom(ctx, activity.ActionConfigUpdated, "Replaced "+string(file))
	return m.publishConfig(i), nil
}
