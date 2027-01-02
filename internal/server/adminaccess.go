package server

import (
	"context"
	"fmt"
	"time"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/openttd/ini"
)

// adminPasswordBytes makes a password of 32 characters, the longest OpenTTD
// stores.
const adminPasswordBytes = 24

// AdminAccess is what a tool other than the manager needs to connect to the
// admin port of a server, such as a metrics exporter. The port is the one
// inside the container: reaching it from elsewhere takes publishing it, or a
// network shared with the container.
type AdminAccess struct {
	Port     int    `json:"port"`
	Password string `json:"password"`
	// Running tells whether a process is using Password right now. OpenTTD
	// reads it when it starts.
	Running bool `json:"running"`
}

// GetAdminAccess returns the admin port of a server and its password. It
// refuses with ErrForbidden unless the server allows it (ServerView.AdminAccess):
// the admin port gives full control over the game.
func (m *Manager) GetAdminAccess(id string) (AdminAccess, error) {
	i, release, err := m.lockConfig(id)
	if err != nil {
		return AdminAccess{}, err
	}
	defer release()
	rec := i.record()
	if !rec.AdminAccess {
		return AdminAccess{}, fmt.Errorf("%w: admin port access is not enabled for this server", ErrForbidden)
	}
	password, err := readAdminPassword(i.dir)
	if err != nil {
		return AdminAccess{}, fmt.Errorf("admin access of server %s: %w", id, err)
	}
	return AdminAccess{Port: rec.AdminPort, Password: password, Running: i.active()}, nil
}

// RotateAdminPassword replaces the admin password of a server with a new random
// one, which locks out every tool that was given the old one. The server has to
// be stopped: a running OpenTTD keeps the password it started with, and the
// manager's own session with it.
func (m *Manager) RotateAdminPassword(ctx context.Context, id string) (err error) {
	var note activityNote
	defer func() { m.record(ctx, id, note) }() // after cfgMu is released
	i, release, err := m.lockForChange(ctx, id)
	if err != nil {
		return err
	}
	defer release()
	if i.active() {
		return fmt.Errorf("%w: stop the server before changing its admin password", ErrConflict)
	}
	password, err := ini.GenerateSecretPassword(adminPasswordBytes)
	if err != nil {
		return fmt.Errorf("rotate admin password of server %s: %w", id, err)
	}
	previous, err := loadConfigs(i.dir)
	if err != nil {
		return fmt.Errorf("rotate admin password of server %s: %w", id, err)
	}
	configs, err := loadConfigs(i.dir)
	if err != nil {
		return fmt.Errorf("rotate admin password of server %s: %w", id, err)
	}
	if err := configs.Secrets.Set("network", "admin_password", ini.Quote(password)); err != nil {
		return fmt.Errorf("rotate admin password of server %s: %w", id, err)
	}
	rec := i.record()
	rec.UpdatedAt = time.Now().UTC()
	if err := m.commit(ctx, i, configs, previous, &rec); err != nil {
		return fmt.Errorf("rotate admin password of server %s: %w", id, err)
	}
	note = noteFrom(ctx, activity.ActionConfigUpdated, "Changed the admin port password")
	m.publishConfig(i)
	return nil
}

// active reports whether the server has a live process.
func (i *instance) active() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.state.active()
}
