package server

// The test binary doubles as a fake OpenTTD dedicated server, and fakeAdmin
// stands in for its admin port.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"openttd-server-manager/internal/openttd/admin"
)

const (
	fakeEnv      = "OPENTTD_SERVER_TEST_FAKE"
	fakeModeFile = "fake.mode" // in the server directory
	fakeQuitFile = "fake.quit" // makes the fake exit, as if told over rcon
)

func TestMain(m *testing.M) {
	// The manager always passes -D first, the go tool never does.
	if os.Getenv(fakeEnv) == "1" && len(os.Args) > 1 && os.Args[1] == "-D" {
		runFakeOpenTTD()
	}
	if err := os.Setenv(fakeEnv, "1"); err != nil { // inherited by the fakes
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// runFakeOpenTTD runs in the server directory and never returns.
func runFakeOpenTTD() {
	mode, _ := os.ReadFile(fakeModeFile) // absent: behave
	fmt.Println("args:", strings.Join(os.Args[1:], " "))
	fmt.Fprintln(os.Stderr, "[2000-01-01 00:00:00] dbg: [net:3] Starting dedicated server")
	stubborn := false
	switch string(mode) {
	case "crash":
		fmt.Fprintln(os.Stderr, "fake: assertion failed")
		os.Exit(7)
	case "exit0":
		os.Exit(0)
	case "stubborn":
		stubborn = true
		signal.Ignore(os.Interrupt, syscall.SIGTERM)
	}
	go func() {
		for !stubborn {
			// Consumed here rather than cleared at startup, which could come
			// after the request.
			if os.Remove(fakeQuitFile) == nil {
				os.Exit(0)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	fmt.Println("fake ready")
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		verb, rest, _ := strings.Cut(scanner.Text(), " ")
		switch verb {
		case "quit":
			if !stubborn {
				os.Exit(0)
			}
		case "die":
			fmt.Fprintln(os.Stderr, "fake: it died")
			os.Exit(5)
		case "say":
			fmt.Println(rest)
		case "warn":
			fmt.Fprintln(os.Stderr, rest)
		}
	}
	time.Sleep(time.Minute)
	os.Exit(9)
}

type fakeAdmin struct {
	cfg    admin.Config
	events chan admin.Event
	onRcon func(command string) ([]admin.RconLine, error)

	mu       sync.Mutex
	closed   bool
	subs     []admin.UpdateType
	polls    []admin.UpdateType
	commands []string
	chats    []fakeChat
	chatErr  error
}

// fakeChat is a message sent with SendChat.
type fakeChat struct {
	action   admin.NetworkAction
	destType admin.DestType
	dest     uint32
	message  string
}

func (f *fakeAdmin) SendChat(_ context.Context, action admin.NetworkAction, destType admin.DestType, dest uint32, message string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return admin.ErrClosed
	}
	if f.chatErr != nil {
		return f.chatErr
	}
	f.chats = append(f.chats, fakeChat{action, destType, dest, message})
	return nil
}

func (f *fakeAdmin) sentChats() []fakeChat {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.chats)
}

var fakeWelcome = admin.WelcomeInfo{
	ServerName: "fake", Version: "15.3", Dedicated: true,
	Landscape: admin.LandscapeArctic, StartDate: 712223, MapWidth: 128, MapHeight: 256,
}

func (f *fakeAdmin) Welcome() admin.WelcomeInfo { return fakeWelcome }
func (f *fakeAdmin) Events() <-chan admin.Event { return f.events }

func (f *fakeAdmin) Subscribe(_ context.Context, typ admin.UpdateType, _ admin.UpdateFrequency) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.subs = append(f.subs, typ)
	return nil
}

func (f *fakeAdmin) Poll(_ context.Context, typ admin.UpdateType, _ uint32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.polls = append(f.polls, typ)
	return nil
}

func (f *fakeAdmin) Ping(context.Context, uint32) error { return nil }

func (f *fakeAdmin) Rcon(_ context.Context, command string) ([]admin.RconLine, error) {
	f.mu.Lock()
	closed := f.closed
	f.commands = append(f.commands, command)
	f.mu.Unlock()
	if closed {
		return nil, admin.ErrClosed
	}
	return f.onRcon(command)
}

func (f *fakeAdmin) send(events ...admin.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range events {
		if !f.closed {
			f.events <- e
		}
	}
}

func (f *fakeAdmin) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.closed = true
		f.events <- admin.DisconnectEvent{Err: admin.ErrClosed}
		close(f.events)
	}
	return nil
}

func (f *fakeAdmin) history() (subs, polls []admin.UpdateType, commands []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.subs), slices.Clone(f.polls), slices.Clone(f.commands)
}

// adminNet is the AdminDialer of the tests.
type adminNet struct {
	mu       sync.Mutex
	manager  *Manager
	refuse   int // dials to reject before accepting; negative: all
	dials    int
	sessions []*fakeAdmin
	console  *fakeConsole // answers the commands of all sessions, if set
}

func (n *adminNet) dial(_ context.Context, cfg admin.Config) (AdminClient, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.dials++
	if n.refuse < 0 || n.dials <= n.refuse {
		return nil, errors.New("connection refused")
	}
	f := &fakeAdmin{cfg: cfg, events: make(chan admin.Event, 256)}
	f.events <- admin.WelcomeEvent{WelcomeInfo: fakeWelcome}
	f.onRcon = func(command string) ([]admin.RconLine, error) {
		if command == "quit" {
			for _, i := range n.manager.instances() {
				if strings.HasSuffix(cfg.Addr, fmt.Sprintf(":%d", i.adminPort)) {
					return nil, os.WriteFile(filepath.Join(i.dir, fakeQuitFile), nil, 0o600)
				}
			}
		}
		if console := n.currentConsole(); console != nil {
			return console.run(f, command)
		}
		return []admin.RconLine{{Output: "out: " + command}}, nil
	}
	n.sessions = append(n.sessions, f)
	return f, nil
}

func (n *adminNet) currentConsole() *fakeConsole {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.console
}

// session waits for the nth accepted session, counting from 1.
func (n *adminNet) session(t *testing.T, nth int) *fakeAdmin {
	t.Helper()
	var f *fakeAdmin
	eventually(t, fmt.Sprintf("admin session %d", nth), func() bool {
		n.mu.Lock()
		defer n.mu.Unlock()
		if len(n.sessions) < nth {
			return false
		}
		f = n.sessions[nth-1]
		return true
	})
	return f
}
