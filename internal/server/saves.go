package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
	"openttd-server-manager/internal/openttd/versions"
	"openttd-server-manager/internal/saves"
)

const (
	// savedPrefix and savedSuffix surround the filename in the console message of
	// a successful "save". OpenTTD prints nothing for its autosaves.
	savedPrefix = "Map successfully saved to '"
	savedSuffix = "'."

	// saveCheckInterval paces the wait for a savegame being written.
	saveCheckInterval = 50 * time.Millisecond
	// reconnectCheckInterval paces the wait for a new admin session.
	reconnectCheckInterval = 20 * time.Millisecond
	// maxDirectorySteps bounds the way back from wherever the console is.
	maxDirectorySteps = 64
)

// SavesChangedData is the payload of "server.saves_changed".
type SavesChangedData struct {
	Saves []saves.SaveFile `json:"saves"` // never nil, newest first
}

// mapSavesErr adds the matching error of this package to one of package saves.
// Both can be tested for with errors.Is.
func mapSavesErr(err error) error {
	for _, mapping := range []struct{ from, to error }{
		{saves.ErrNotFound, ErrNotFound},
		{saves.ErrInvalidName, ErrInvalidInput},
		{saves.ErrInvalidFile, ErrInvalidInput},
		{saves.ErrAlreadyExists, ErrConflict},
		{saves.ErrTooLarge, ErrTooLarge},
	} {
		if errors.Is(err, mapping.from) {
			return fmt.Errorf("%w: %w", mapping.to, err)
		}
	}
	return err
}

// publishSaves announces the savegames of a server.
func (m *Manager) publishSaves(i *instance) {
	i.listMu.Lock()
	defer i.listMu.Unlock()
	files, err := i.saves.List()
	if err != nil {
		m.logger.Warn("list savegames", "serverId", i.id, "error", err)
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if !i.deleted {
		m.publish(i, events.TypeServerSavesChanged, SavesChangedData{Saves: files})
	}
}

// ListSaves returns the savegames and scenarios of a server, newest first. It is
// never nil.
func (m *Manager) ListSaves(id string) ([]saves.SaveFile, error) {
	i, err := m.lookup(id)
	if err != nil {
		return nil, err
	}
	files, err := i.saves.List()
	if err != nil {
		return nil, mapSavesErr(err)
	}
	return files, nil
}

// xzFooter ends every xz stream, the default compression of savegames.
const xzFooter = "YZ"

// inspectSave opens a savegame and reports whether it is xz compressed and, if
// so, whether its stream is complete. file describes what was inspected. A file
// that turns out to be shorter than it just was, because it is being rewritten,
// counts as an incomplete xz stream.
func inspectSave(store *saves.Store, path string) (file saves.SaveFile, xz, complete bool, err error) {
	f, file, err := store.Open(path)
	if err != nil {
		return file, false, false, err
	}
	defer f.Close() // read only: a close error cannot lose data

	const headerLen = 8
	if file.SizeBytes < headerLen {
		return file, true, false, nil
	}
	magic := make([]byte, 4)
	if _, err := f.ReadAt(magic, 0); errors.Is(err, io.EOF) {
		return file, true, false, nil
	} else if err != nil {
		return file, false, false, fmt.Errorf("read header of %s: %w", path, err)
	}
	if string(magic) != "OTTX" {
		return file, false, false, nil
	}
	tail := make([]byte, len(xzFooter))
	if _, err := f.ReadAt(tail, file.SizeBytes-int64(len(tail))); errors.Is(err, io.EOF) {
		return file, true, false, nil
	} else if err != nil {
		return file, true, false, fmt.Errorf("read end of %s: %w", path, err)
	}
	// xz streams are a multiple of four bytes long.
	return file, true, (file.SizeBytes-headerLen)%4 == 0 && string(tail) == xzFooter, nil
}

// awaitSave waits until OpenTTD, which writes savegames in a background thread,
// has finished the file at path, ignoring one last modified before since. x is
// the writing process, if known.
func (m *Manager) awaitSave(ctx context.Context, i *instance, x *execution, path string, since time.Time) (saves.SaveFile, error) {
	ctx, cancel := context.WithTimeout(ctx, m.timing.SaveTimeout)
	defer cancel()
	ticker := time.NewTicker(saveCheckInterval)
	defer ticker.Stop()
	var exited <-chan struct{}
	if x != nil {
		exited = x.exited
	}

	var last saves.SaveFile
	var unchangedSince time.Time
	for {
		file, err := i.saves.Stat(path)
		switch {
		case errors.Is(err, saves.ErrNotFound):
		case err != nil:
			return saves.SaveFile{}, mapSavesErr(err)
		case file.ModifiedAt.Before(since.Add(-time.Second)) || file.SizeBytes < 8:
		case file.SizeBytes != last.SizeBytes || !file.ModifiedAt.Equal(last.ModifiedAt):
			last, unchangedSince = file, time.Now()
		default:
			inspected, xz, complete, err := inspectSave(i.saves, path)
			if err != nil && !errors.Is(err, saves.ErrNotFound) {
				return saves.SaveFile{}, mapSavesErr(err)
			}
			settled := err == nil && !xz && inspected.SizeBytes == file.SizeBytes &&
				time.Since(unchangedSince) >= m.timing.SaveSettle
			if complete || settled {
				return inspected, nil // it may have grown since the Stat
			}
		}
		select {
		case <-ticker.C:
		case <-exited:
			return saves.SaveFile{}, fmt.Errorf("%w: server %s exited before %s was written", ErrNotRunning, i.id, path)
		case <-ctx.Done():
			return saves.SaveFile{}, fmt.Errorf("wait for savegame %s of server %s: %w", path, i.id, ctx.Err())
		}
	}
}

// reportSaved publishes the savegames once the file announced by a console line
// is written. It does nothing for any other line and never blocks.
func (m *Manager) reportSaved(i *instance, line string) {
	rest, ok := strings.CutPrefix(line, savedPrefix)
	if !ok {
		return
	}
	path, ok := strings.CutSuffix(rest, savedSuffix)
	if !ok {
		return
	}
	m.goBackground(func() {
		i.mu.Lock()
		x := i.run
		i.mu.Unlock()
		// JGRPP only creates the file once it is complete, so it may be missing yet.
		if _, err := m.awaitSave(m.ctx, i, x, path, time.Time{}); err != nil {
			m.logger.Debug("await savegame", "serverId", i.id, "error", err)
		}
		m.publishSaves(i)
	})
}

// SaveNow saves the running game under the given name, replacing a savegame of
// that name, and returns once the file is written.
func (m *Manager) SaveNow(ctx context.Context, id, name string) (saves.SaveFile, error) {
	i, err := m.lookup(id)
	if err != nil {
		return saves.SaveFile{}, err
	}
	if m.isClosing() {
		return saves.SaveFile{}, errShuttingDown
	}
	stem, path, err := saves.ValidateSaveNowName(name)
	if err != nil {
		return saves.SaveFile{}, mapSavesErr(err)
	}

	i.saveMu.Lock()
	defer i.saveMu.Unlock()
	_, x, err := i.adminSession()
	if err != nil {
		return saves.SaveFile{}, err
	}
	since := time.Now()
	lines, err := m.runCommand(ctx, i, "save "+consoleQuote(stem))
	if err != nil {
		return saves.SaveFile{}, err
	}
	if line, failed := saveFailure(lines); failed {
		return saves.SaveFile{}, fmt.Errorf("%w: save %s on server %s: OpenTTD: %s", ErrConflict, path, id, line)
	}
	file, err := m.awaitSave(ctx, i, x, path, since)
	if err != nil {
		return saves.SaveFile{}, err
	}
	m.publishSaves(i)
	m.record(ctx, id, noteFrom(ctx, activity.ActionSaveCreated, "Saved the game as "+file.Path))
	return file, nil
}

// saveFailure looks for a refusal in the output of "save". The success message
// repeats the filename, which may contain anything.
func saveFailure(lines []admin.RconLine) (string, bool) {
	if saveConfirmed(lines) {
		return "", false
	}
	return refusalLine(lines)
}

// saveConfirmed reports whether the output of "save" has the success message.
func saveConfirmed(lines []admin.RconLine) bool {
	return slices.ContainsFunc(lines, func(l admin.RconLine) bool { return strings.HasPrefix(l.Output, savedPrefix) })
}

// UploadSave stores an uploaded savegame (".sav") or scenario (".scn").
func (m *Manager) UploadSave(ctx context.Context, id, filename string, r io.Reader, overwrite bool) (saves.SaveFile, error) {
	i, err := m.lookup(id)
	if err != nil {
		return saves.SaveFile{}, err
	}
	if m.isClosing() {
		return saves.SaveFile{}, errShuttingDown
	}
	if err := ctx.Err(); err != nil {
		return saves.SaveFile{}, fmt.Errorf("upload savegame to server %s: %w", id, err)
	}
	// A slow upload must not hold cfgMu, so the server may be deleted meanwhile.
	file, err := i.saves.Upload(filename, r, overwrite)
	if i.isDeleted() {
		// Do not leave behind what the upload may have created again.
		return saves.SaveFile{}, errors.Join(fmt.Errorf("%w: %q", ErrNotFound, id), os.RemoveAll(i.dir))
	}
	if err != nil {
		return saves.SaveFile{}, mapSavesErr(err)
	}
	m.publishSaves(i)
	m.record(ctx, id, noteFrom(ctx, activity.ActionSaveUploaded, "Uploaded "+file.Path))
	return file, nil
}

// OpenSave opens a savegame for reading. The caller closes the file.
func (m *Manager) OpenSave(id, savePath string) (*os.File, saves.SaveFile, error) {
	i, err := m.lookup(id)
	if err != nil {
		return nil, saves.SaveFile{}, err
	}
	f, file, err := i.saves.Open(savePath)
	if err != nil {
		return nil, saves.SaveFile{}, mapSavesErr(err)
	}
	return f, file, nil
}

// retarget points the startup save of a server at to, if it is from, and
// announces the change. The caller holds i.cfgMu.
func (m *Manager) retarget(ctx context.Context, i *instance, from, to string) error {
	rec := i.record()
	if rec.StartupSave != from {
		return nil
	}
	rec.StartupSave, rec.UpdatedAt = to, time.Now().UTC()
	if err := m.commit(ctx, i, nil, nil, &rec); err != nil {
		return fmt.Errorf("change startup save of server %s: %w", i.id, err)
	}
	m.publishConfig(i)
	return nil
}

// RenameSave renames a savegame within its directory. A startup save keeps
// being the startup save.
func (m *Manager) RenameSave(ctx context.Context, id, savePath, newName string) (saves.SaveFile, error) {
	i, release, err := m.lockForChange(ctx, id)
	if err != nil {
		return saves.SaveFile{}, err
	}
	defer release()
	file, err := i.saves.Rename(savePath, newName)
	if err != nil {
		return saves.SaveFile{}, mapSavesErr(err)
	}
	defer m.publishSaves(i)
	if err := m.retarget(ctx, i, savePath, file.Path); err != nil {
		return saves.SaveFile{}, err
	}
	return file, nil
}

// DeleteSave removes a savegame. If it was the startup save, there is none
// afterwards.
func (m *Manager) DeleteSave(ctx context.Context, id, savePath string) error {
	var note activityNote
	defer func() { m.record(ctx, id, note) }() // after cfgMu is released
	i, release, err := m.lockForChange(ctx, id)
	if err != nil {
		return err
	}
	defer release()
	if err := i.saves.Delete(savePath); err != nil {
		return mapSavesErr(err)
	}
	note = noteFrom(ctx, activity.ActionSaveDeleted, "Deleted "+savePath)
	defer m.publishSaves(i)
	return m.retarget(ctx, i, savePath, "")
}

// LoadSave replaces the running game with a savegame or scenario. It returns
// once OpenTTD accepted the command; the new game is announced by the admin
// port. OpenTTD only finds out later whether the file is intact, and starts a
// new random map if it is not.
func (m *Manager) LoadSave(ctx context.Context, id, savePath string) error {
	var note activityNote
	defer func() { m.record(ctx, id, note) }() // after cfgMu is released
	i, release, err := m.lockForChange(ctx, id)
	if err != nil {
		return err
	}
	defer release()
	file, err := i.saves.Stat(savePath)
	if err != nil {
		return mapSavesErr(err)
	}
	client, x, err := i.adminSession()
	if err != nil {
		return err
	}
	if err := checkSaveFlavor(file, versions.FlavorOf(i.runningVersion())); err != nil {
		return err
	}
	m.systemLog(i, "Loading savegame: "+file.Path)

	if file.Kind == saves.KindScenario {
		err = m.loadScenario(ctx, i, x, client, file)
	} else {
		err = m.loadGame(ctx, i, x, client, file)
	}
	if err != nil {
		err = fmt.Errorf("load %s on server %s: %w", file.Path, id, err)
		m.systemLog(i, "Failed to "+err.Error())
		return err
	}
	note = noteFrom(ctx, activity.ActionSaveLoaded, "Loaded "+file.Path)
	return nil
}

// checkSaveFlavor refuses a savegame written by JGRPP for a vanilla server,
// which cannot read it. The other way round works, and a file whose header
// could not be read is left to OpenTTD.
func checkSaveFlavor(file saves.SaveFile, flavor versions.Flavor) error {
	if file.Flavor == saves.FlavorJGRPP && flavor == versions.FlavorVanilla {
		return fmt.Errorf("%w: savegame %q was created by JGRPP and cannot be loaded by vanilla OpenTTD", ErrInvalidInput, file.Path)
	}
	return nil
}

// loadScenario loads a file of scenario/, which has its own console command.
func (m *Manager) loadScenario(ctx context.Context, i *instance, x *execution, client AdminClient, file saves.SaveFile) error {
	abs, err := i.saves.AbsPathForLaunch(file.Path)
	if err != nil {
		return mapSavesErr(err)
	}
	// The console caches its file lists; only listing refreshes this one.
	if _, err := m.consoleCommand(ctx, i, client, "list_scenarios"); err != nil {
		return err
	}
	// The full path is unambiguous, while OpenTTD also finds scenarios of other
	// directories by their name.
	command := "load_scenario " + consoleQuote(abs)
	if len(command) > admin.MaxRconCommandLength {
		command = "load_scenario " + consoleQuote(file.Name)
	}
	client, err = m.sendLoad(ctx, i, x, client, command)
	var refused *refusedError
	if errors.As(err, &refused) && strings.Contains(refused.line, "cannot be found") {
		_, err = m.sendLoad(ctx, i, x, client, "load_scenario "+consoleQuote(file.Name))
	}
	return err
}

// loadGame loads a manual savegame or autosave. "load" only sees the files of the
// console's working directory, which is moved there and back to save/.
func (m *Manager) loadGame(ctx context.Context, i *instance, x *execution, client AdminClient, file saves.SaveFile) error {
	abs, err := i.saves.AbsPathForLaunch(file.Path)
	if err != nil {
		return mapSavesErr(err)
	}
	home := filepath.Join(i.dir, saveDirName)
	// This also makes the console forget its cached file list, which would not
	// contain files written since.
	if err := m.changeDirectory(ctx, i, client, filepath.Dir(abs)); err != nil {
		return err
	}
	client, loadErr := m.sendLoad(ctx, i, x, client, "load "+consoleQuote(file.Name))

	// Going back is owed to the next user of the console even if ours has left.
	back := context.WithoutCancel(ctx)
	err = m.changeDirectory(back, i, client, home)
	if errors.Is(err, admin.ErrClosed) {
		if client, err = m.awaitReconnect(back, i, x, client); err == nil {
			err = m.changeDirectory(back, i, client, home)
		}
	}
	if err != nil {
		// The next load finds its way from anywhere.
		m.logger.Warn("restore console directory", "serverId", i.id, "error", err)
		m.systemLog(i, "Warning: the console could not return to the save directory")
	}
	return loadErr
}

// refusedError is a console command OpenTTD turned down.
type refusedError struct{ line string }

func (e *refusedError) Error() string { return "conflict: OpenTTD: " + e.line }

func (e *refusedError) Unwrap() error { return ErrConflict }

// consoleCommand runs a command of the manager itself, which is not added to the
// history. A refusal by OpenTTD is a *refusedError.
func (m *Manager) consoleCommand(ctx context.Context, i *instance, client AdminClient, command string) ([]admin.RconLine, error) {
	ctx, cancel := context.WithTimeout(ctx, m.timing.CommandTimeout)
	defer cancel()
	lines, err := client.Rcon(ctx, command)
	if err != nil {
		return nil, rconError(i.id, err)
	}
	// Listings and paths contain user chosen names, so they are not refusals.
	if command != "pwd" && command != "list_scenarios" {
		if line, refused := refusalLine(lines); refused {
			return lines, &refusedError{line}
		}
	}
	return lines, nil
}

// sendLoad sends a load command. It returns the client to continue with, which
// is a new one if the session ended: loading restarts OpenTTD's network, so
// losing the connection instead of getting an answer counts as success once the
// same process accepts us again.
func (m *Manager) sendLoad(ctx context.Context, i *instance, x *execution, client AdminClient, command string) (AdminClient, error) {
	_, err := m.consoleCommand(ctx, i, client, command)
	if !errors.Is(err, admin.ErrClosed) {
		return client, err
	}
	next, err := m.awaitReconnect(ctx, i, x, client)
	if err != nil {
		return client, err
	}
	return next, nil
}

// awaitReconnect waits for a session that replaces old on the same process.
func (m *Manager) awaitReconnect(ctx context.Context, i *instance, x *execution, old AdminClient) (AdminClient, error) {
	ctx, cancel := context.WithTimeout(ctx, m.timing.CommandTimeout)
	defer cancel()
	ticker := time.NewTicker(reconnectCheckInterval)
	defer ticker.Stop()
	for {
		i.mu.Lock()
		gone := i.run != x || x.stopRequested
		client := x.client
		i.mu.Unlock()
		if gone {
			return nil, fmt.Errorf("%w: server %s stopped", ErrNotRunning, i.id)
		}
		if client != nil && client != old {
			return client, nil
		}
		select {
		case <-ticker.C:
		case <-x.exited:
			return nil, fmt.Errorf("%w: server %s exited", ErrNotRunning, i.id)
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: server %s did not reconnect: %w", ErrAdminUnavailable, i.id, ctx.Err())
		}
	}
}

// workingDirectory asks the console where it is.
func (m *Manager) workingDirectory(ctx context.Context, i *instance, client AdminClient) (string, error) {
	lines, err := m.consoleCommand(ctx, i, client, "pwd")
	if err != nil {
		return "", err
	}
	if len(lines) > 0 {
		if dir := lines[len(lines)-1].Output; filepath.IsAbs(dir) {
			return filepath.Clean(dir), nil
		}
	}
	return "", fmt.Errorf("server %s: the console did not tell its working directory", i.id)
}

func sameDirectory(a, b string) bool {
	if a == b {
		return true
	}
	x, errX := os.Stat(a)
	y, errY := os.Stat(b)
	return errX == nil && errY == nil && os.SameFile(x, y)
}

// changeDirectory moves the console to target from wherever it is, one "cd" per
// path element, as the command knows no paths. Users share the console and its
// directory, so it is checked rather than assumed.
func (m *Manager) changeDirectory(ctx context.Context, i *instance, client AdminClient, target string) error {
	current, err := m.workingDirectory(ctx, i, client)
	if err != nil {
		return err
	}
	if sameDirectory(current, target) {
		return nil
	}
	relative, err := filepath.Rel(current, target)
	if err != nil {
		return fmt.Errorf("change console directory from %s to %s: %w", current, target, err)
	}
	steps := strings.Split(filepath.ToSlash(relative), "/")
	if len(steps) > maxDirectorySteps {
		return fmt.Errorf("change console directory from %s to %s: too far", current, target)
	}
	for _, step := range steps {
		if step != ".." {
			step = consoleQuote(step)
		}
		if _, err := m.consoleCommand(ctx, i, client, "cd "+step); err != nil {
			return fmt.Errorf("change console directory to %s: %w", target, err)
		}
	}
	if current, err = m.workingDirectory(ctx, i, client); err != nil {
		return err
	}
	if !sameDirectory(current, target) {
		return fmt.Errorf("change console directory to %s: ended up in %s", target, current)
	}
	return nil
}

// consoleQuote makes s a single argument of a console command. The console knows
// no escape but \" .
func consoleQuote(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}
