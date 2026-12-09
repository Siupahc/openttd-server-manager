package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/settings"
	"openttd-server-manager/internal/openttd/versions"
)

const (
	// versionPending is how a changed version appears in
	// RuntimeState.PendingRestart.
	versionPending = "openttd_version"
	// installTimeout bounds the installation of a release.
	installTimeout = 10 * time.Minute
)

// errNoVersions is returned if the manager was built without a version manager.
var errNoVersions = errors.New("openttd version manager is not configured")

// VersionCatalog is the catalog of OpenTTD releases together with the servers
// pinned to them.
type VersionCatalog struct {
	versions.Catalog
	UsedBy map[string][]ServerRef `json:"usedBy"` // by version, never nil
}

// VersionsChangedData is the payload of "versions.changed".
type VersionsChangedData struct {
	Version string `json:"version"` // the release installed or removed
}

// mapVersionErr adds the matching error of this package to one of package
// versions. Both can be tested for with errors.Is.
func mapVersionErr(err error) error {
	for _, mapping := range []struct{ from, to error }{
		{versions.ErrNotFound, ErrNotFound},
		{versions.ErrInvalidVersion, ErrInvalidInput},
		{versions.ErrUnsupportedPlatform, ErrInvalidInput},
		{versions.ErrAlreadyInstalling, ErrConflict},
		{versions.ErrRateLimited, ErrUpstream},
	} {
		if errors.Is(err, mapping.from) {
			return fmt.Errorf("%w: %w", mapping.to, err)
		}
	}
	return err
}

// checkVersion reports whether a server can be pinned to version; empty, the
// default binary, always is fine. The caller holds m.versionMu.
func (m *Manager) checkVersion(version string) error {
	if version == "" {
		return nil
	}
	if err := versions.ValidateVersion(version); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	if m.versions == nil {
		return fmt.Errorf("%w: OpenTTD %s must be installed first, but version management is not available",
			ErrInvalidInput, version)
	}
	// The cause is not wrapped: a bad reference in a request is not a missing
	// resource.
	switch _, err := m.versions.BinaryPath(version); {
	case errors.Is(err, versions.ErrNotFound):
		return fmt.Errorf("%w: OpenTTD %s must be installed first", ErrInvalidInput, version)
	case err != nil:
		return fmt.Errorf("check OpenTTD %s: %w", version, err)
	}
	return nil
}

// launchBinary returns the executable to start a server with, and remembers
// the release on x. The caller holds i.cfgMu.
func (m *Manager) launchBinary(i *instance, x *execution) (string, error) {
	version := i.record().OpenTTDVersion
	if version == "" || m.versions == nil {
		return m.binary, nil
	}
	binary, err := m.versions.BinaryPath(version)
	if err != nil {
		return "", fmt.Errorf("%w: OpenTTD %s, which this server is pinned to, is not available; "+
			"install it or choose another version: %v", ErrConflict, version, err)
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	x.release = version
	return binary, nil
}

// markVersionPending notes that an active process runs another version than the
// one now configured, or no longer does.
func (i *instance) markVersionPending() {
	i.mu.Lock()
	x, same := i.run, i.run != nil && i.run.release == i.rec.OpenTTDVersion
	i.mu.Unlock()
	if same {
		i.markPending(x, nil, []string{versionPending})
		return
	}
	i.markPending(x, []string{versionPending}, nil)
}

// ListOpenTTDVersions returns the installed and available releases.
func (m *Manager) ListOpenTTDVersions(ctx context.Context, forceRefresh bool) (VersionCatalog, error) {
	if m.versions == nil {
		return VersionCatalog{}, errNoVersions
	}
	catalog, err := m.versions.Catalog(ctx, forceRefresh)
	if err != nil {
		return VersionCatalog{}, mapVersionErr(err)
	}
	usedBy := map[string][]ServerRef{}
	for _, view := range m.List() {
		if v := view.OpenTTDVersion; v != "" {
			usedBy[v] = append(usedBy[v], ServerRef{ID: view.ID, Name: view.Name})
		}
	}
	return VersionCatalog{Catalog: catalog, UsedBy: usedBy}, nil
}

// publishVersions records and announces a change of the installed releases.
func (m *Manager) publishVersions(ctx context.Context, version, action, summary string) {
	m.record(ctx, "", noteFrom(ctx, action, summary))
	m.bus.Publish(events.Event{Type: events.TypeVersionsChanged, Data: VersionsChangedData{Version: version}})
}

// InstallOpenTTDVersion downloads and installs a release. Once begun it is not
// interrupted by ctx, so that a client going away does not waste the download;
// it ends after 10 minutes or when the manager shuts down.
func (m *Manager) InstallOpenTTDVersion(ctx context.Context, version string) (versions.InstalledVersion, error) {
	if m.versions == nil {
		return versions.InstalledVersion{}, errNoVersions
	}
	if m.isClosing() {
		return versions.InstalledVersion{}, errShuttingDown
	}
	if err := ctx.Err(); err != nil {
		return versions.InstalledVersion{}, fmt.Errorf("install OpenTTD %s: %w", version, err)
	}
	install, cancel := context.WithTimeout(context.WithoutCancel(ctx), installTimeout)
	defer cancel()
	defer context.AfterFunc(m.ctx, cancel)()
	installed, err := m.versions.Install(install, version)
	if err != nil {
		return versions.InstalledVersion{}, mapVersionErr(err)
	}
	m.publishVersions(ctx, version, activity.ActionVersionInstalled, "Installed OpenTTD "+version)
	return installed, nil
}

// DeleteOpenTTDVersion removes an installed release. One that an active server
// runs or is pinned to cannot be removed. One that only inactive servers are
// pinned to is only removed with force, which resets them to the default
// binary.
func (m *Manager) DeleteOpenTTDVersion(ctx context.Context, version string, force bool) error {
	if m.versions == nil {
		return errNoVersions
	}
	if m.isClosing() {
		return errShuttingDown
	}
	if err := versions.ValidateVersion(version); err != nil {
		return mapVersionErr(err)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("delete OpenTTD %s: %w", version, err)
	}
	reset, err := m.removeVersion(ctx, version, force)
	for _, id := range reset {
		m.record(ctx, id, noteFrom(ctx, activity.ActionConfigUpdated,
			"Reset to the default OpenTTD version: "+version+" was removed"))
	}
	if err != nil {
		return err
	}
	m.publishVersions(ctx, version, activity.ActionVersionDeleted, "Removed OpenTTD "+version)
	return nil
}

// versionUse reports whether a server is pinned to version, and whether it is
// active while pinned to or running it.
func (i *instance) versionUse(version string) (pinned, busy bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	pinned = i.rec.OpenTTDVersion == version
	running := i.run != nil && i.run.release == version
	return pinned, i.state.active() && (pinned || running)
}

// removeVersion checks the users of a release, removes it and unpins them. It
// returns the servers it reset, even if it fails for others.
func (m *Manager) removeVersion(ctx context.Context, version string, force bool) (reset []string, err error) {
	m.versionMu.Lock() // no server gets pinned meanwhile
	defer m.versionMu.Unlock()

	inUse := func(i *instance) error {
		return fmt.Errorf("%w: OpenTTD %s is used by active server %q", ErrConflict, version, i.record().Name)
	}
	var pinned []*instance
	for _, view := range m.List() {
		i, err := m.lookup(view.ID)
		if err != nil {
			continue // deleted meanwhile
		}
		isPinned, busy := i.versionUse(version)
		if busy {
			return nil, inUse(i)
		}
		if isPinned {
			if !force {
				return nil, fmt.Errorf("%w: OpenTTD %s is used by server %q", ErrConflict, version, view.Name)
			}
			pinned = append(pinned, i)
		}
	}
	// Holding op keeps them from being started until the release is gone.
	for _, i := range pinned {
		i.op.Lock()
		defer i.op.Unlock()
	}
	if i := slices.IndexFunc(pinned, func(i *instance) bool { _, busy := i.versionUse(version); return busy }); i >= 0 {
		return nil, inUse(pinned[i])
	}
	// First, so that a failure leaves the servers as they are.
	if err := m.versions.Delete(version); err != nil {
		return nil, mapVersionErr(err)
	}
	var errs []error
	for _, i := range pinned {
		changed, err := m.unpin(ctx, i)
		if err != nil {
			errs = append(errs, err)
		} else if changed {
			reset = append(reset, i.id)
		}
	}
	return reset, errors.Join(errs...)
}

// unpin resets a server to the default binary. A server deleted meanwhile needs
// nothing.
func (m *Manager) unpin(ctx context.Context, i *instance) (bool, error) {
	i.cfgMu.Lock()
	defer i.cfgMu.Unlock()
	if i.isDeleted() {
		return false, nil
	}
	rec := i.record()
	rec.OpenTTDVersion, rec.UpdatedAt = "", time.Now().UTC()
	if err := m.commit(ctx, i, nil, nil, &rec); err != nil {
		return false, fmt.Errorf("reset OpenTTD version of server %s: %w", i.id, err)
	}
	m.publishConfig(i)
	return true, nil
}

// flavorOrDefault returns the flavor of version, or def if there is none.
func flavorOrDefault(version string, def versions.Flavor) versions.Flavor {
	switch {
	case version != "":
		return versions.FlavorOf(version)
	case def == "":
		return versions.FlavorVanilla
	}
	return def
}

// flavorForVersion returns the flavor of the OpenTTD a server pinned to version
// runs; empty selects the default binary.
func (m *Manager) flavorForVersion(version string) versions.Flavor {
	return flavorOrDefault(version, m.defaultFlavor)
}

// toSettingsFlavor selects the settings catalog of a flavor.
func toSettingsFlavor(f versions.Flavor) settings.Flavor {
	if f == versions.FlavorJGRPP {
		return settings.FlavorJGRPP
	}
	return settings.FlavorVanilla
}
