package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/backup"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/ini"
)

// errNoBackups is returned if the manager was built without a backup store.
var errNoBackups = errors.New("backup store is not configured")

var (
	_ backup.Runner      = (*Manager)(nil)
	_ backup.RunObserver = (*Manager)(nil)
)

// BackupsChangedData is the payload of "server.backups_changed".
type BackupsChangedData struct {
	Schedule backup.Schedule     `json:"schedule"`
	Backups  []backup.BackupFile `json:"backups"` // never nil, newest first
}

// mapBackupErr adds the matching error of this package to one of package backup.
// Both can be tested for with errors.Is.
func mapBackupErr(err error) error {
	for _, mapping := range []struct{ from, to error }{
		{backup.ErrNotFound, ErrNotFound},
		{backup.ErrInvalidInput, ErrInvalidInput},
		{backup.ErrInvalidName, ErrInvalidInput},
		{backup.ErrInvalidArchive, ErrInvalidInput},
	} {
		if errors.Is(err, mapping.from) {
			return fmt.Errorf("%w: %w", mapping.to, err)
		}
	}
	return err
}

// backupTarget looks up the server of a backup operation.
func (m *Manager) backupTarget(id string) (*instance, error) {
	i, err := m.lookup(id)
	if err != nil {
		return nil, err
	}
	if m.backups == nil {
		return nil, errNoBackups
	}
	return i, nil
}

func (m *Manager) backupState(ctx context.Context, id string) (backup.Schedule, []backup.BackupFile, error) {
	schedule, err := m.backups.GetSchedule(ctx, id)
	if err != nil {
		return backup.Schedule{}, nil, mapBackupErr(err)
	}
	files, err := m.backups.List(id)
	if err != nil {
		return backup.Schedule{}, nil, mapBackupErr(err)
	}
	return schedule, files, nil
}

// publishBackups announces the schedule and the backups of a server. A failure
// is only logged: what changed has happened already.
func (m *Manager) publishBackups(ctx context.Context, i *instance) {
	i.backupMu.Lock() // keeps the events in the order of the listings
	defer i.backupMu.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), activityTimeout)
	defer cancel()
	schedule, files, err := m.backupState(ctx, i.id)
	if err != nil {
		m.logger.Warn("list backups", "serverId", i.id, "error", err)
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if !i.deleted {
		m.publish(i, events.TypeServerBackupsChanged, BackupsChangedData{Schedule: schedule, Backups: files})
	}
}

// ListBackups returns the backup schedule of a server and its backups, newest
// first.
func (m *Manager) ListBackups(ctx context.Context, id string) (backup.Schedule, []backup.BackupFile, error) {
	if _, err := m.backupTarget(id); err != nil {
		return backup.Schedule{}, nil, err
	}
	return m.backupState(ctx, id)
}

// SaveBackupSchedule replaces the backup schedule of a server.
func (m *Manager) SaveBackupSchedule(ctx context.Context, id string, s backup.Schedule) (backup.Schedule, error) {
	i, err := m.backupTarget(id)
	if err != nil {
		return backup.Schedule{}, err
	}
	if m.isClosing() {
		return backup.Schedule{}, errShuttingDown
	}
	s.ServerID = id
	saved, err := m.backups.SaveSchedule(ctx, s)
	if err != nil {
		return backup.Schedule{}, mapBackupErr(err)
	}
	m.publishBackups(ctx, i)
	return saved, nil
}

// archive writes a backup of a server. It holds cfgMu, so that the
// configuration, the savegames and the NewGRFs the manager changes stay put, and
// the server is not deleted meanwhile.
func (m *Manager) archive(ctx context.Context, id string, includeAutosaves bool, keepCount int) (*instance, backup.BackupFile, error) {
	i, release, err := m.lockForChange(ctx, id)
	if err != nil {
		return nil, backup.BackupFile{}, err
	}
	defer release()
	file, err := m.backups.Create(ctx, id, i.record().Name, i.dir, includeAutosaves, keepCount)
	if err != nil {
		return nil, backup.BackupFile{}, mapBackupErr(err)
	}
	return i, file, nil
}

func (m *Manager) createBackup(ctx context.Context, id string, includeAutosaves bool, keepCount int) (backup.BackupFile, error) {
	if _, err := m.backupTarget(id); err != nil {
		return backup.BackupFile{}, err
	}
	i, file, err := m.archive(ctx, id, includeAutosaves, keepCount)
	if err != nil {
		return backup.BackupFile{}, err
	}
	m.record(ctx, id, noteFrom(ctx, activity.ActionBackupCreated, "Created backup "+file.Name))
	m.publishBackups(ctx, i)
	return file, nil
}

// CreateBackup backs a server up now. Manual backups remove no older ones.
func (m *Manager) CreateBackup(ctx context.Context, id string, includeAutosaves bool) (backup.BackupFile, error) {
	return m.createBackup(ctx, id, includeAutosaves, 0)
}

// RunScheduledBackup implements backup.Runner.
func (m *Manager) RunScheduledBackup(ctx context.Context, id string, includeAutosaves bool, keepCount int) error {
	_, err := m.createBackup(WithActor(ctx, activity.ActorSystem), id, includeAutosaves, keepCount)
	return err
}

// ScheduledRunRecorded implements backup.RunObserver: the outcome of a scheduled
// run, successful or not, is part of the schedule.
func (m *Manager) ScheduledRunRecorded(ctx context.Context, id string) {
	// A server deleted meanwhile has nothing to announce.
	if i, err := m.backupTarget(id); err == nil {
		m.publishBackups(ctx, i)
	}
}

// OpenBackup opens a backup for reading. The caller closes the file.
func (m *Manager) OpenBackup(id, name string) (*os.File, backup.BackupFile, error) {
	if _, err := m.backupTarget(id); err != nil {
		return nil, backup.BackupFile{}, err
	}
	f, file, err := m.backups.Open(id, name)
	if err != nil {
		return nil, backup.BackupFile{}, mapBackupErr(err)
	}
	return f, file, nil
}

// DeleteBackup removes a backup.
func (m *Manager) DeleteBackup(ctx context.Context, id, name string) error {
	i, err := m.backupTarget(id)
	if err != nil {
		return err
	}
	if m.isClosing() {
		return errShuttingDown
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("delete backup of server %s: %w", id, err)
	}
	if err := m.backups.Delete(id, name); err != nil {
		return mapBackupErr(err)
	}
	m.record(ctx, id, noteFrom(ctx, activity.ActionBackupDeleted, "Deleted backup "+name))
	m.publishBackups(ctx, i)
	return nil
}

// RestoreBackupResult describes a restored backup.
type RestoreBackupResult struct {
	BackupName    string     `json:"backupName"`
	RestoredFiles []string   `json:"restoredFiles"` // never nil
	Server        ServerView `json:"server"`
}

// RestoreBackup replaces the configuration, savegames, scenarios and NewGRFs of
// an inactive server with those of a backup. secrets.cfg, the ports and the
// other settings owned by the manager are kept.
func (m *Manager) RestoreBackup(ctx context.Context, id, name string) (RestoreBackupResult, error) {
	if _, err := m.backupTarget(id); err != nil {
		return RestoreBackupResult{}, err
	}
	i, result, err := m.restore(ctx, id, name)
	if err != nil {
		return RestoreBackupResult{}, err
	}
	m.record(ctx, id, noteFrom(ctx, activity.ActionBackupRestored, "Restored backup "+name))
	m.publishBackups(ctx, i)
	return result, nil
}

// restore does the work of RestoreBackup that needs the locks of the server.
func (m *Manager) restore(ctx context.Context, id, name string) (*instance, RestoreBackupResult, error) {
	// A restore changes which NewGRFs the server needs.
	m.grfMu.RLock()
	defer m.grfMu.RUnlock()
	// op keeps the server from being started meanwhile.
	i, releaseOp, err := m.acquire(id)
	if err != nil {
		return nil, RestoreBackupResult{}, err
	}
	defer releaseOp()
	_, release, err := m.lockForChange(ctx, id)
	if err != nil {
		return nil, RestoreBackupResult{}, err
	}
	defer release()

	i.mu.Lock()
	active := i.state.active()
	i.mu.Unlock()
	if active {
		return nil, RestoreBackupResult{}, fmt.Errorf("%w: stop the server before restoring a backup", ErrConflict)
	}
	restored, err := m.backups.Restore(ctx, id, name, i.dir)
	if err != nil {
		return nil, RestoreBackupResult{}, mapBackupErr(err)
	}
	m.adoptRestored(ctx, i)
	view := m.publishConfig(i)
	m.publishSaves(i)
	return i, RestoreBackupResult{
		BackupName:    restored.BackupName,
		RestoredFiles: restored.RestoredFiles,
		Server:        view,
	}, nil
}

// adoptRestored reloads what the manager knows from restored configuration
// files. The files are in place already, so failures are only reported. The
// caller holds i.cfgMu.
func (m *Manager) adoptRestored(ctx context.Context, i *instance) {
	configs, err := loadConfigs(i.dir)
	if err != nil {
		m.logger.Error("read restored configuration", "serverId", i.id, "error", err)
		i.mu.Lock()
		defer i.mu.Unlock()
		i.live.pending = nil
		i.lastError = "read configuration: " + err.Error()
		return
	}
	rec := i.record()
	// As with a hand-edited private.cfg, its server name wins.
	if value, _ := configs.Private.Get("network", "server_name"); ini.Unquote(value) != "" {
		rec.Name = ini.Unquote(value)
	}
	rec.UpdatedAt = time.Now().UTC()
	if err := m.commit(ctx, i, nil, nil, &rec); err != nil {
		m.logger.Warn("save restored server", "serverId", i.id, "error", err)
	}
	summary := summarize(configs)
	i.mu.Lock()
	defer i.mu.Unlock()
	i.config = summary
	i.live.pending = nil
	if i.state == StateStopped {
		i.lastError = ""
	}
}
