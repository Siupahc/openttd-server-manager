package server

// fakeConsole imitates the parts of the OpenTTD 15.3 console the manager
// relies on, with the messages observed on the real server.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"openttd-server-manager/internal/openttd/admin"
)

// completeSave and partialSave are a written and a half written xz savegame.
const (
	partialSave  = "OTTX\x01\x00\x00\x00data"
	completeSave = partialSave + "\x00\x00YZ"
)

type fakeConsole struct {
	root string // the server directory

	mu       sync.Mutex
	cwd      string
	commands []string
	loaded   []string // paths
	// answers overrides the output of the commands starting with a key.
	answers map[string]string
	// hangUp makes the next load end the admin session instead of answering.
	hangUp    bool
	slowSaves time.Duration
	pending   sync.WaitGroup
}

// useConsole installs a console for the server on all admin sessions.
func (h *harness) useConsole(t *testing.T, id string) *fakeConsole {
	t.Helper()
	root := h.dir(id)
	c := &fakeConsole{root: root, cwd: filepath.Join(root, "save"), answers: map[string]string{}}
	t.Cleanup(c.pending.Wait)
	h.net.mu.Lock()
	defer h.net.mu.Unlock()
	h.net.console = c
	return c
}

func (c *fakeConsole) answer(prefix, output string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if output == "" {
		delete(c.answers, prefix)
		return
	}
	c.answers[prefix] = output
}

func (c *fakeConsole) history() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.commands)
}

func (c *fakeConsole) state() (cwd string, loaded []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cwd, slices.Clone(c.loaded)
}

func (c *fakeConsole) set(change func(c *fakeConsole)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	change(c)
}

func rconLines(output ...string) []admin.RconLine {
	out := make([]admin.RconLine, len(output))
	for i, line := range output {
		out[i] = admin.RconLine{Output: line}
	}
	return out
}

func (c *fakeConsole) run(session *fakeAdmin, command string) ([]admin.RconLine, error) {
	c.mu.Lock()
	c.commands = append(c.commands, command)
	for prefix, output := range c.answers {
		if strings.HasPrefix(command, prefix) {
			c.mu.Unlock()
			return rconLines(output), nil
		}
	}
	hangUp := c.hangUp && strings.HasPrefix(command, "load")
	if hangUp {
		c.hangUp = false
	}
	out, err := c.runLocked(command)
	c.mu.Unlock()
	if hangUp {
		if err := session.Close(); err != nil {
			return nil, err
		}
		return nil, admin.ErrClosed
	}
	return out, err
}

func (c *fakeConsole) runLocked(command string) ([]admin.RconLine, error) {
	verb, arg, _ := strings.Cut(command, " ")
	if len(arg) >= 2 && strings.HasPrefix(arg, `"`) && strings.HasSuffix(arg, `"`) {
		arg = strings.ReplaceAll(arg[1:len(arg)-1], `\"`, `"`)
	}
	switch verb {
	case "quit":
		return nil, os.WriteFile(filepath.Join(c.root, fakeQuitFile), nil, 0o600)
	case "pwd":
		return rconLines(c.cwd + string(filepath.Separator)), nil
	case "cd":
		next := filepath.Join(c.cwd, arg)
		if info, err := os.Stat(next); err != nil || !info.IsDir() {
			return rconLines(arg + ": No such file or directory."), nil
		}
		c.cwd = next
	case "save":
		// Like OpenTTD, which always saves below save/: "cd" only matters to "load".
		path := filepath.Join(c.root, "save", arg+".sav")
		first, delay := completeSave, c.slowSaves
		if delay > 0 {
			first = partialSave
		}
		if err := os.WriteFile(path, []byte(first), 0o600); err != nil {
			return nil, err
		}
		if delay > 0 {
			c.pending.Go(func() {
				time.Sleep(delay)
				_ = os.WriteFile(path, []byte(completeSave), 0o600) // checked by the test
			})
		}
		return rconLines("Saving map...", "Map successfully saved to '"+arg+".sav'."), nil
	case "list_scenarios":
		return rconLines("0) error cannot.scn"), nil
	case "load", "load_scenario":
		path := arg
		if !filepath.IsAbs(path) {
			dir := c.cwd
			if verb == "load_scenario" {
				dir = filepath.Join(c.root, "scenario")
			}
			path = filepath.Join(dir, arg)
		}
		if _, err := os.Stat(path); err != nil {
			return rconLines("'" + arg + "' cannot be found."), nil
		}
		c.loaded = append(c.loaded, path)
	}
	return nil, nil
}
