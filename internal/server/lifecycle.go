package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/ini"
	"openttd-server-manager/internal/process"
	"openttd-server-manager/internal/saves"
)

const (
	// quitCommand ends a dedicated server cleanly, on the rcon and on stdin.
	quitCommand = "quit"
	// exitSaveStem and exitSavePath name the automatic save written before a
	// clean stop or container shutdown, matching OpenTTD's own exit.sav naming.
	// "save" takes a path relative to save/, wherever "cd" has moved the console.
	exitSaveStem = "autosave/exit"
	exitSavePath = exitSaveStem + ".sav"
	// statsCloseTimeout bounds the last write of the statistics.
	statsCloseTimeout = 5 * time.Second
)

// debugLine matches OpenTTD's debug output, "[date] dbg: [net:3] ...", which it
// writes to stderr and mirrors to the admin console.
var debugLine = regexp.MustCompile(`^(\[[^\]]*\] )?dbg: \[`)

// Start launches a stopped or crashed server. It returns once the process runs;
// the server turns "running" when its admin port accepts us.
func (m *Manager) Start(ctx context.Context, id string) error {
	i, release, err := m.acquire(id)
	if err != nil {
		return err
	}
	defer release()
	if m.isClosing() {
		return errShuttingDown
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("start server %s: %w", id, err)
	}

	i.mu.Lock()
	if i.state.active() {
		state := i.state
		i.mu.Unlock()
		return fmt.Errorf("%w: server %s is already %s", ErrConflict, id, state)
	}
	i.cancelRestartLocked()
	i.crashes = nil // a manual start gets a fresh set of automatic restarts
	i.mu.Unlock()
	return m.launch(context.WithoutCancel(ctx), i, noteFrom(ctx, activity.ActionServerStarted, "Server started"))
}

// Stop ends a running server, politely if possible, and returns once the
// process is gone. When ctx is done the process is killed. Stopping a crashed
// server cancels its pending automatic restart.
func (m *Manager) Stop(ctx context.Context, id string) error {
	i, release, err := m.acquire(id)
	if err != nil {
		return err
	}
	defer release()
	if err := m.stopLocked(ctx, i, true); err != nil {
		return err
	}
	m.record(ctx, id, noteFrom(ctx, activity.ActionServerStopped, "Server stopped"))
	return nil
}

// Restart stops the server if it is active and starts it again.
func (m *Manager) Restart(ctx context.Context, id string) error {
	i, release, err := m.acquire(id)
	if err != nil {
		return err
	}
	defer release()
	if m.isClosing() {
		return errShuttingDown
	}
	if err := m.stopLocked(ctx, i, true); err != nil && !errors.Is(err, ErrNotRunning) {
		return fmt.Errorf("restart server %s: %w", id, err)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("restart server %s: %w", id, err)
	}
	i.mu.Lock()
	i.crashes = nil
	i.mu.Unlock()
	return m.launch(context.WithoutCancel(ctx), i, noteFrom(ctx, activity.ActionServerRestarted, "Server restarted"))
}

// launch starts the process of an inactive server, recording note once it
// runs. The caller holds i.op.
func (m *Manager) launch(ctx context.Context, i *instance, note activityNote) error {
	x := newExecution(m.ctx)
	i.mu.Lock()
	i.run = x
	i.state = StateStarting
	i.exitCode, i.lastError, i.live = nil, "", liveState{}
	m.publishStateLocked(i)
	i.mu.Unlock()
	m.systemLog(i, "Starting server")

	runner, password, err := m.spawn(ctx, i, x)
	if err != nil {
		err = fmt.Errorf("start server %s: %w", i.id, err)
		x.cancel()
		m.logger.Error("start server", "serverId", i.id, "error", err)
		m.systemLog(i, "Failed to start: "+err.Error())
		i.mu.Lock()
		i.run = nil
		i.state = StateCrashed
		i.lastError = err.Error()
		m.publishStateLocked(i)
		i.mu.Unlock()
		close(x.handled)
		m.record(ctx, i.id, systemNote(activity.ActionServerCrashed, "Server failed to start: "+err.Error()))
		return err
	}

	x.runner = runner
	i.mu.Lock()
	started := runner.StartedAt()
	i.live.pid, i.live.startedAt = runner.PID(), &started
	m.publishStateLocked(i)
	i.mu.Unlock()
	m.logger.Info("server process started", "serverId", i.id, "pid", runner.PID())
	// Before anything that happens to the process can be recorded.
	m.record(ctx, i.id, note)
	m.wg.Go(func() { m.bridge(i, x, password) })
	close(x.ready)
	return nil
}

func (m *Manager) spawn(ctx context.Context, i *instance, x *execution) (*process.Runner, string, error) {
	// The files OpenTTD is about to read, and the savegame it is told to load,
	// must not change under us.
	i.cfgMu.Lock()
	defer i.cfgMu.Unlock()
	password, err := readAdminPassword(i.dir)
	if err != nil {
		return nil, "", err
	}
	// OpenTTD would silently create a default configuration in its place.
	mainConfig := filepath.Join(i.dir, ini.MainConfigName)
	if _, err := os.Stat(mainConfig); err != nil {
		return nil, "", fmt.Errorf("check %s: %w", ini.MainConfigName, err)
	}
	binary, err := m.launchBinary(i, x)
	if err != nil {
		return nil, "", err
	}
	load, err := m.startupArgs(i)
	if err != nil {
		return nil, "", err
	}
	runner, err := process.Start(ctx, process.RunConfig{
		Binary: binary,
		// -D without an address: [server_bind_addresses] and server_port are
		// taken from the configuration. -x: never write the configuration back.
		Args:            append([]string{"-D", "-c", mainConfig, "-x"}, load...),
		Dir:             i.dir,
		Logger:          m.logger.With("serverId", i.id),
		MetricsInterval: m.timing.MetricsInterval,
		OnOutput:        func(stream, line string) { m.onOutput(i, x, stream, line) },
		OnMetrics:       func(sample process.Metrics) { m.onMetrics(i, x, sample) },
		OnExit:          func(code int, err error) { m.onExit(i, x, code, err) },
	})
	if err != nil {
		return nil, "", err
	}
	return runner, password, nil
}

// startupArgs returns the arguments that make OpenTTD load the configured
// savegame, none for a new map. A configured savegame that is gone is an error:
// starting a new map instead would look like the world was lost. The caller
// holds i.cfgMu.
func (m *Manager) startupArgs(i *instance) ([]string, error) {
	rec := i.record()
	load := func(path, note string) ([]string, error) {
		abs, err := i.saves.AbsPathForLaunch(path)
		if err != nil {
			return nil, err
		}
		m.systemLog(i, note+path)
		return []string{"-g", abs}, nil
	}
	if rec.LoadLatestAutosave {
		latest, found, err := i.saves.LatestAutosave()
		if err != nil {
			return nil, err
		}
		if found {
			return load(latest.Path, "Loading latest autosave: ")
		}
	}
	if rec.StartupSave != "" {
		args, err := load(rec.StartupSave, "Loading startup save: ")
		if errors.Is(err, saves.ErrNotFound) {
			return nil, fmt.Errorf("%w: startup save %q not found", ErrConflict, rec.StartupSave)
		}
		if err != nil {
			return nil, mapSavesErr(err)
		}
		return args, nil
	}
	if rec.LoadLatestAutosave {
		m.systemLog(i, "No autosave found yet; generating a new map")
	}
	return nil, nil
}

func readAdminPassword(dir string) (string, error) {
	secrets, err := ini.LoadFile(filepath.Join(dir, ini.SecretsConfigName))
	if err != nil {
		return "", fmt.Errorf("read admin password: %w", err)
	}
	value, _ := secrets.Get("network", "admin_password")
	password := ini.Unquote(value)
	if password == "" {
		return "", fmt.Errorf("read admin password: %s has no network.admin_password", ini.SecretsConfigName)
	}
	return password, nil
}

func (m *Manager) onOutput(i *instance, x *execution, stream, line string) {
	debug := stream == process.StreamStderr && debugLine.MatchString(line)
	if stream == process.StreamStderr && !debug && line != "" {
		x.lastStderr = line
	}
	// Everything on stdout, and the debug lines on stderr, also arrive on the
	// admin console. Other stderr output (crashes, assertions) does not.
	if x.mirrored.Load() && (stream == process.StreamStdout || debug) {
		return
	}
	m.appendLog(i, events.TypeServerLog, stream, originProcess, line)
}

func (m *Manager) onMetrics(i *instance, x *execution, sample process.Metrics) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.run != x {
		return
	}
	i.live.metrics = sample
	m.publish(i, events.TypeServerMetrics, sample)
}

func (m *Manager) onExit(i *instance, x *execution, code int, exitErr error) {
	<-x.ready
	close(x.exited)
	// Let the bridge deliver the last console lines before the final state.
	select {
	case <-x.bridgeDone:
	case <-time.After(m.timing.DrainTimeout):
	}
	x.cancel()
	<-x.bridgeDone
	defer close(x.handled)

	m.systemLog(i, fmt.Sprintf("Server process exited with code %d", code))
	// Recorded before x.handled is closed, and after mu is released.
	m.record(m.ctx, i.id, m.settleExit(i, x, code, exitErr))
}

// settleExit updates the state of a server whose process has exited and returns
// what to record about it. A requested stop is recorded by whoever asked for it.
func (m *Manager) settleExit(i *instance, x *execution, code int, exitErr error) activityNote {
	i.mu.Lock()
	defer i.mu.Unlock()
	// Exiting with code 0 is a deliberate quit (e.g. the "quit" command), but
	// not before the server ever came up.
	expected := x.stopRequested || (code == 0 && i.state == StateRunning)
	i.run = nil
	i.live = liveState{}
	i.exitCode = &code
	if expected {
		i.state, i.lastError = StateStopped, ""
		m.logger.Info("server stopped", "serverId", i.id, "exitCode", code)
		m.publishStateLocked(i)
		if x.stopRequested {
			return activityNote{}
		}
		return systemNote(activity.ActionServerStopped, "Server quit")
	}

	reason := fmt.Sprintf("process exited unexpectedly with code %d", code)
	if code == -1 && exitErr != nil {
		reason = "process ended unexpectedly: " + exitErr.Error()
	}
	if x.lastStderr != "" {
		reason += ": " + x.lastStderr
	}
	m.logger.Warn("server crashed", "serverId", i.id, "exitCode", code, "reason", reason)
	i.state, i.lastError = StateCrashed, reason
	if i.rec.AutoRestart {
		m.scheduleRestartLocked(i, reason)
	}
	m.publishStateLocked(i)
	return systemNote(activity.ActionServerCrashed, "Server crashed: "+i.lastError)
}

// scheduleRestartLocked counts a crash and arms the next automatic restart,
// unless there were too many recently. It updates lastError accordingly.
func (m *Manager) scheduleRestartLocked(i *instance, reason string) {
	now := time.Now()
	i.crashes = slices.DeleteFunc(i.crashes, func(t time.Time) bool { return now.Sub(t) > m.timing.CrashWindow })
	i.crashes = append(i.crashes, now)
	attempt := len(i.crashes)
	if attempt > m.timing.MaxRestarts {
		i.lastError = fmt.Sprintf("%s; giving up after %d automatic restarts within %s, start the server manually",
			reason, m.timing.MaxRestarts, m.timing.CrashWindow)
		m.logger.Error("server keeps crashing, not restarting it", "serverId", i.id)
		return
	}
	delay := m.timing.RestartBackoff[min(attempt, len(m.timing.RestartBackoff))-1]
	i.lastError = fmt.Sprintf("%s; restarting in %s (attempt %d/%d)", reason, delay, attempt, m.timing.MaxRestarts)
	i.cancelRestartLocked()
	generation := i.restartGen
	i.restartTimer = time.AfterFunc(delay, func() { m.autoRestart(i, generation) })
}

func (i *instance) cancelRestartLocked() {
	i.restartGen++
	if i.restartTimer != nil {
		i.restartTimer.Stop()
		i.restartTimer = nil
	}
}

func (m *Manager) autoRestart(i *instance, generation uint64) {
	i.op.Lock()
	defer i.op.Unlock()
	// Shutdown sets closing before it takes op, so it either stops what we
	// start here or we see the flag.
	if m.isClosing() {
		return
	}
	i.mu.Lock()
	due := i.restartGen == generation && i.state == StateCrashed && !i.deleted && i.rec.AutoRestart
	i.mu.Unlock()
	if !due {
		return
	}
	m.logger.Info("restarting crashed server", "serverId", i.id)
	restarted := systemNote(activity.ActionServerRestarted, "Server restarted automatically after a crash")
	if err := m.launch(m.ctx, i, restarted); err != nil {
		i.mu.Lock()
		defer i.mu.Unlock()
		m.scheduleRestartLocked(i, err.Error())
		m.publishStateLocked(i)
	}
}

// stopLocked stops an active server. When saveBeforeStop is true and the server
// is running with an admin session, it saves the game to autosave/exit.sav
// before sending quit. The caller holds i.op.
func (m *Manager) stopLocked(ctx context.Context, i *instance, saveBeforeStop bool) error {
	i.mu.Lock()
	i.cancelRestartLocked()
	x := i.run
	if x == nil {
		defer i.mu.Unlock()
		if i.state != StateCrashed {
			return fmt.Errorf("%w: server %s is %s", ErrNotRunning, i.id, i.state)
		}
		i.state, i.lastError = StateStopped, ""
		m.publishStateLocked(i)
		return nil
	}
	x.stopRequested = true
	wasRunning := i.state == StateRunning
	client := x.client
	i.state = StateStopping
	m.publishStateLocked(i)
	i.mu.Unlock()
	m.systemLog(i, "Stopping server")

	if saveBeforeStop && wasRunning && client != nil && ctx.Err() == nil {
		m.saveBeforeQuit(ctx, i, x, client)
	}

	if err := m.endProcess(ctx, i, x, client); err != nil {
		return fmt.Errorf("stop server %s: %w", i.id, err)
	}
	<-x.handled
	return nil
}

// saveBeforeQuit saves the running game into save/autosave/exit.sav so that a
// subsequent start with LoadLatestAutosave resumes from the exact state at stop
// or container shutdown. Failures are logged and never prevent the stop.
func (m *Manager) saveBeforeQuit(ctx context.Context, i *instance, x *execution, client AdminClient) {
	autosaveDir := filepath.Join(i.dir, saveDirName, "autosave")
	if err := os.MkdirAll(autosaveDir, serverDirPerm); err != nil {
		m.logger.Warn("save before stopping: prepare autosave directory", "serverId", i.id, "error", err)
		return
	}

	i.saveMu.Lock()
	defer i.saveMu.Unlock()

	saveCtx, cancel := context.WithTimeout(ctx, m.timing.SaveOnStopTimeout)
	defer cancel()

	since := time.Now()
	lines, err := m.consoleCommand(saveCtx, i, client, "save "+consoleQuote(exitSaveStem))
	if err != nil {
		m.logger.Warn("save before stopping", "serverId", i.id, "error", err)
		m.systemLog(i, "Warning: could not save game before stopping: "+err.Error())
		return
	}
	if !saveConfirmed(lines) {
		// Nothing is being written, so waiting would only delay the stop.
		m.logger.Warn("save before stopping not confirmed", "serverId", i.id)
		m.systemLog(i, "Warning: could not save game before stopping: OpenTTD did not confirm it")
		return
	}
	if _, err := m.awaitSave(saveCtx, i, x, exitSavePath, since); err != nil {
		m.logger.Warn("wait for save before stopping", "serverId", i.id, "error", err)
		m.systemLog(i, "Warning: save before stopping did not finish in time: "+err.Error())
		return
	}
	m.logger.Info("saved game before stopping", "serverId", i.id, "path", exitSavePath)
	m.systemLog(i, "Saved game to "+exitSavePath+" before stopping")
	if !m.isClosing() {
		m.publishSaves(i)
	}
}

// endProcess tries the rcon, then stdin, then signals.
func (m *Manager) endProcess(ctx context.Context, i *instance, x *execution, client AdminClient) error {
	exitedWithin := func(d time.Duration) bool {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-x.exited:
			return true
		case <-timer.C:
		case <-ctx.Done():
		}
		return false
	}
	if client != nil {
		rconCtx, cancel := context.WithTimeout(ctx, m.timing.QuitTimeout)
		_, err := client.Rcon(rconCtx, quitCommand)
		cancel()
		if err != nil {
			// Expected if the server hangs up before answering.
			m.logger.Debug("quit over rcon", "serverId", i.id, "error", err)
		}
		if exitedWithin(m.timing.QuitTimeout) {
			return x.runner.Stop(ctx, m.timing.StopGrace)
		}
		if err := client.Close(); err != nil {
			m.logger.Debug("close admin client", "serverId", i.id, "error", err)
		}
	}
	if ctx.Err() == nil {
		// Writing can block if the process no longer reads its input, so it
		// must not hold up the escalation. The kill releases it.
		m.wg.Go(func() {
			if err := x.runner.WriteLine(quitCommand); err != nil {
				m.logger.Debug("quit over stdin", "serverId", i.id, "error", err)
			}
		})
		exitedWithin(m.timing.QuitTimeout)
	}
	return x.runner.Stop(ctx, m.timing.StopGrace)
}

// Shutdown stops all servers in parallel, killing those still alive when ctx is
// done, and waits for all background work. The manager cannot be used to start
// servers afterwards.
func (m *Manager) Shutdown(ctx context.Context) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, m.timing.ShutdownTimeout)
		defer cancel()
	}
	m.mu.Lock()
	m.closing = true
	m.mu.Unlock()

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	for _, i := range m.instances() {
		wg.Go(func() {
			// An operation under way may be slower than we can afford.
			stopWatching := context.AfterFunc(ctx, func() { m.killNow(ctx, i) })
			defer stopWatching()
			i.op.Lock()
			defer i.op.Unlock()
			i.mu.Lock()
			i.cancelRestartLocked()
			active := i.run != nil
			i.mu.Unlock()
			if !active {
				return
			}
			switch err := m.stopLocked(ctx, i, true); {
			case err == nil:
				m.record(ctx, i.id, systemNote(activity.ActionServerStopped, "Server stopped as the manager shut down"))
			case !errors.Is(err, ErrNotRunning):
				mu.Lock()
				defer mu.Unlock()
				errs = append(errs, err)
			}
		})
	}
	wg.Wait()
	m.cancel()
	m.wg.Wait()
	// The time ctx had may be used up by now.
	closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), statsCloseTimeout)
	defer cancel()
	if err := m.stats.Close(closeCtx); err != nil {
		errs = append(errs, err)
	}
	if err := ctx.Err(); err != nil {
		errs = append(errs, fmt.Errorf("servers had to be killed: %w", err))
	}
	if len(errs) > 0 {
		return fmt.Errorf("shut down server manager: %w", errors.Join(errs...))
	}
	return nil
}

// killNow kills the process of a server, if any, without taking i.op.
func (m *Manager) killNow(ctx context.Context, i *instance) {
	i.mu.Lock()
	x := i.run
	if x != nil {
		x.stopRequested = true
	}
	i.mu.Unlock()
	if x == nil {
		return
	}
	select {
	case <-x.ready:
	case <-x.handled: // the launch failed, or the process is already gone
		return
	}
	if err := x.runner.Stop(ctx, 0); err != nil {
		m.logger.Error("kill server process", "serverId", i.id, "error", err)
	}
}
