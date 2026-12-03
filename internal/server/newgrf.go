package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/newgrf"
	"openttd-server-manager/internal/openttd/ini"
)

// newgrfSection is the section of openttd.cfg listing the active NewGRFs; it is
// also their name in RuntimeState.PendingRestart.
const newgrfSection = "newgrf"

// errNoNewGRFs is returned if the manager was built without a NewGRF library.
var errNoNewGRFs = errors.New("newgrf library is not configured")

// ServerRef names a server.
type ServerRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// LibraryNewGRF is a NewGRF of the library together with the servers using it.
type LibraryNewGRF struct {
	newgrf.Item
	UsedBy []ServerRef `json:"usedBy"` // never nil
}

// ServerNewGRFEntry is a NewGRF active on a server.
type ServerNewGRFEntry struct {
	newgrf.ActiveEntry
	Name      string `json:"name"`
	InLibrary bool   `json:"inLibrary"`
}

// MarshalJSON keeps all fields: the method promoted from newgrf.ActiveEntry
// would drop those of this type.
func (e ServerNewGRFEntry) MarshalJSON() ([]byte, error) {
	type plain newgrf.ActiveEntry // without that method
	if e.Params == nil {
		e.Params = []uint32{}
	}
	return json.Marshal(struct {
		plain
		Name      string `json:"name"`
		InLibrary bool   `json:"inLibrary"`
	}{plain(e.ActiveEntry), e.Name, e.InLibrary})
}

// ServerNewGRFInput selects a NewGRF of the library for a server.
type ServerNewGRFInput struct {
	GRFID  string   `json:"grfid"`
	MD5    string   `json:"md5"`
	Params []uint32 `json:"params"`
}

// NewGRFsChangedData is the payload of "newgrfs.changed".
type NewGRFsChangedData struct {
	Filename string `json:"filename"` // the library file added or removed
}

// mapNewGRFErr adds the matching error of this package to one of package newgrf.
// Both can be tested for with errors.Is.
func mapNewGRFErr(err error) error {
	for _, mapping := range []struct{ from, to error }{
		{newgrf.ErrNotFound, ErrNotFound},
		{newgrf.ErrInvalidName, ErrInvalidInput},
		{newgrf.ErrInvalidFile, ErrInvalidInput},
		{newgrf.ErrAlreadyExists, ErrConflict},
		{newgrf.ErrTooLarge, ErrTooLarge},
	} {
		if errors.Is(err, mapping.from) {
			return fmt.Errorf("%w: %w", mapping.to, err)
		}
	}
	return err
}

// activeNewGRFs reads the [newgrf] section of a server. The caller holds
// i.cfgMu.
func (m *Manager) activeNewGRFs(i *instance) ([]newgrf.ActiveEntry, error) {
	main, err := ini.LoadFile(filepath.Join(i.dir, ini.MainConfigName))
	if err != nil {
		return nil, fmt.Errorf("read newgrfs of server %s: %w", i.id, err)
	}
	return m.newgrfs.ParseConfigLines(main.RawLines(newgrfSection)), nil
}

// lockedNewGRFs is activeNewGRFs for a caller not holding i.cfgMu. A server
// deleted meanwhile has none.
func (m *Manager) lockedNewGRFs(i *instance) ([]newgrf.ActiveEntry, error) {
	i.cfgMu.Lock()
	defer i.cfgMu.Unlock()
	if i.isDeleted() {
		return nil, nil
	}
	return m.activeNewGRFs(i)
}

// uses reports whether a configured entry refers to the library item.
func uses(e newgrf.ActiveEntry, item newgrf.Item) bool {
	// OpenTTD accepts a line without checksum, which any version satisfies.
	return strings.EqualFold(e.GRFID, item.GRFID) && (e.MD5 == "" || strings.EqualFold(e.MD5, item.MD5))
}

// ListLibraryNewGRFs returns the NewGRFs of the library and who uses them. It is
// never nil unless there is an error.
func (m *Manager) ListLibraryNewGRFs() ([]LibraryNewGRF, error) {
	if m.newgrfs == nil {
		return nil, errNoNewGRFs
	}
	items, err := m.newgrfs.List()
	if err != nil {
		return nil, mapNewGRFErr(err)
	}
	library := make([]LibraryNewGRF, len(items))
	for n, item := range items {
		library[n] = LibraryNewGRF{Item: item, UsedBy: []ServerRef{}}
	}
	if len(library) == 0 {
		return library, nil
	}
	for _, view := range m.List() {
		i, err := m.lookup(view.ID)
		if err != nil {
			continue // deleted meanwhile
		}
		entries, err := m.lockedNewGRFs(i)
		if err != nil {
			// One broken server must not hide the library.
			m.logger.Warn("list newgrf users", "serverId", i.id, "error", err)
			continue
		}
		for n := range library {
			item := library[n].Item
			if slices.ContainsFunc(entries, func(e newgrf.ActiveEntry) bool { return uses(e, item) }) {
				library[n].UsedBy = append(library[n].UsedBy, ServerRef{ID: view.ID, Name: view.Name})
			}
		}
	}
	return library, nil
}

// publishNewGRFs records and announces a change of the library.
func (m *Manager) publishNewGRFs(ctx context.Context, filename, action, summary string) {
	m.record(ctx, "", noteFrom(ctx, action, summary))
	m.bus.Publish(events.Event{Type: events.TypeNewGRFsChanged, Data: NewGRFsChangedData{Filename: filename}})
}

// checkLibraryChange rejects changes of the library that must not begin.
func (m *Manager) checkLibraryChange(ctx context.Context) error {
	if m.newgrfs == nil {
		return errNoNewGRFs
	}
	if m.isClosing() {
		return errShuttingDown
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("change newgrf library: %w", err)
	}
	return nil
}

// UploadNewGRF adds a ".grf" file or ".tar" archive to the library.
func (m *Manager) UploadNewGRF(ctx context.Context, filename string, r io.Reader, overwrite bool) ([]newgrf.Item, error) {
	if err := m.checkLibraryChange(ctx); err != nil {
		return nil, err
	}
	items, err := m.newgrfs.Upload(filename, r, overwrite)
	if err != nil {
		return nil, mapNewGRFErr(err)
	}
	if len(items) > 0 {
		filename = items[0].Filename // with its normalised extension
	}
	m.publishNewGRFs(ctx, filename, activity.ActionNewGRFUploaded, "Uploaded NewGRF "+filename)
	return items, nil
}

// checkUnused returns ErrConflict if the configuration of a server needs the
// library file.
func (m *Manager) checkUnused(filename string) error {
	items, err := m.newgrfs.List()
	if err != nil {
		return mapNewGRFErr(err)
	}
	// A NewGRF stored twice is only listed once, so the configured file name
	// counts too: "<file>" or "<archive>/<path>".
	needs := func(e newgrf.ActiveEntry) bool {
		file, _, _ := strings.Cut(e.Filename, "/")
		return strings.EqualFold(file, filename) || slices.ContainsFunc(items, func(item newgrf.Item) bool {
			return item.Filename == filename && uses(e, item)
		})
	}
	for _, view := range m.List() {
		i, err := m.lookup(view.ID)
		if err != nil {
			continue // deleted meanwhile
		}
		entries, err := m.lockedNewGRFs(i)
		if errors.Is(err, fs.ErrNotExist) {
			continue // no configuration, no NewGRFs
		}
		if err != nil {
			m.logger.Warn("check newgrf users", "serverId", i.id, "error", err)
			return fmt.Errorf("%w: cannot tell whether server %q uses %s", ErrConflict, view.Name, filename)
		}
		if slices.ContainsFunc(entries, needs) {
			return fmt.Errorf("%w: %s is used by server %q", ErrConflict, filename, view.Name)
		}
	}
	return nil
}

// DeleteNewGRF removes a library file. One that a server uses is only removed
// with force; the copy of the server stays until its NewGRFs are next saved.
func (m *Manager) DeleteNewGRF(ctx context.Context, filename string, force bool) error {
	if err := m.checkLibraryChange(ctx); err != nil {
		return err
	}
	if err := m.deleteNewGRF(filename, force); err != nil {
		return err
	}
	m.publishNewGRFs(ctx, filename, activity.ActionNewGRFDeleted, "Deleted NewGRF "+filename)
	return nil
}

func (m *Manager) deleteNewGRF(filename string, force bool) error {
	// No server may take up the file between the check and its removal.
	m.grfMu.Lock()
	defer m.grfMu.Unlock()
	if !force {
		if err := m.checkUnused(filename); err != nil {
			return err
		}
	}
	if err := m.newgrfs.DeleteFile(filename); err != nil {
		return mapNewGRFErr(err)
	}
	return nil
}

// describeNewGRFs adds what the library knows to configured entries. The result
// is never nil unless there is an error.
func (m *Manager) describeNewGRFs(entries []newgrf.ActiveEntry) ([]ServerNewGRFEntry, error) {
	items, err := m.newgrfs.List()
	if err != nil {
		return nil, mapNewGRFErr(err)
	}
	described := make([]ServerNewGRFEntry, 0, len(entries))
	for _, e := range entries {
		d := ServerNewGRFEntry{ActiveEntry: e}
		switch n := slices.IndexFunc(items, func(item newgrf.Item) bool { return uses(e, item) }); {
		case n >= 0:
			d.Name, d.InLibrary = items[n].Name, true
		case e.Filename != "":
			d.Name = path.Base(e.Filename)
		default:
			d.Name = e.GRFID
		}
		described = append(described, d)
	}
	return described, nil
}

// GetServerNewGRFs returns the NewGRFs of a server in load order. It is never nil
// unless there is an error.
func (m *Manager) GetServerNewGRFs(id string) ([]ServerNewGRFEntry, error) {
	i, release, err := m.lockConfig(id)
	if err != nil {
		return nil, err
	}
	defer release()
	if m.newgrfs == nil {
		return nil, errNoNewGRFs
	}
	entries, err := m.activeNewGRFs(i)
	if err != nil {
		return nil, err
	}
	return m.describeNewGRFs(entries)
}

// SetServerNewGRFs replaces the NewGRFs of a server, in load order, with ones of
// the library. An active server only loads them when restarted.
func (m *Manager) SetServerNewGRFs(ctx context.Context, id string, inputs []ServerNewGRFInput) ([]ServerNewGRFEntry, ServerView, error) {
	var note activityNote
	defer func() { m.record(ctx, id, note) }() // after the locks are released
	if m.newgrfs == nil {
		return nil, ServerView{}, errNoNewGRFs
	}
	m.grfMu.RLock()
	defer m.grfMu.RUnlock()
	i, release, err := m.lockForChange(ctx, id)
	if err != nil {
		return nil, ServerView{}, err
	}
	defer release()
	fail := func(err error) ([]ServerNewGRFEntry, ServerView, error) {
		return nil, ServerView{}, fmt.Errorf("set newgrfs of server %s: %w", id, err)
	}

	// Read the configuration first: nothing must change if that fails.
	previous, err := loadConfigs(i.dir)
	if err != nil {
		return fail(err)
	}
	configs, err := loadConfigs(i.dir)
	if err != nil {
		return fail(err)
	}
	wanted := make([]newgrf.ActiveEntry, len(inputs))
	for n, in := range inputs {
		wanted[n] = newgrf.ActiveEntry{GRFID: in.GRFID, MD5: in.MD5, Params: in.Params}
	}
	lines, err := m.newgrfs.SyncToServer(i.dir, wanted)
	if err != nil {
		return fail(mapNewGRFErr(err))
	}
	if err := configs.Main.SetRawLines(newgrfSection, lines); err != nil {
		return fail(err)
	}
	if err := m.commit(ctx, i, configs, previous, nil); err != nil {
		return fail(err)
	}
	x, _ := i.activeRun()
	i.markPending(x, []string{newgrfSection}, nil)
	note = noteFrom(ctx, activity.ActionConfigUpdated, fmt.Sprintf("Changed NewGRFs (%d active)", len(lines)))
	view := m.publishConfig(i)
	entries, err := m.describeNewGRFs(m.newgrfs.ParseConfigLines(lines))
	if err != nil {
		return fail(err)
	}
	return entries, view, nil
}
