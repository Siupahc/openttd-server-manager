package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/backup"
	"openttd-server-manager/internal/config"
	"openttd-server-manager/internal/db"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/newgrf"
	"openttd-server-manager/internal/openttd/admin"
	"openttd-server-manager/internal/openttd/ini"
	"openttd-server-manager/internal/process"
)

// The shape of ws.SnapshotProvider, without depending on that package.
var _ interface {
	GetSnapshot(ctx context.Context) (any, error)
} = (*Manager)(nil)

type harness struct {
	m    *Manager
	opts Options
	net  *adminNet
	rec  *recorder
}

func testTiming() Timing {
	return Timing{
		AdminRetryInterval: 10 * time.Millisecond,
		AdminConnectWindow: time.Minute,
		AdminSlowRetry:     20 * time.Millisecond,
		ReconnectBackoff:   []time.Duration{10 * time.Millisecond},
		RestartBackoff:     []time.Duration{10 * time.Millisecond, 20 * time.Millisecond},
		MaxRestarts:        3,
		QuitTimeout:        3 * time.Second,
		StopGrace:          500 * time.Millisecond,
		DrainTimeout:       20 * time.Millisecond,
		ShutdownTimeout:    20 * time.Second,
		SaveSettle:         40 * time.Millisecond,
	}
}

func openDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	conn, err := db.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := db.Migrate(context.Background(), conn); err != nil {
		t.Fatal(err)
	}
	return conn
}

// tempDir is t.TempDir with patience: on Windows a virus scanner may briefly
// hold freshly written files, which makes removing their directory fail.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ottd-server-test-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		var err error
		for range 100 {
			if err = os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Errorf("remove %s: %v", dir, err)
	})
	return dir
}

func newHarness(t *testing.T, mutate func(*Options)) *harness {
	t.Helper()
	dataDir := tempDir(t)
	logger := slog.New(slog.DiscardHandler)
	bus := events.NewBus(logger)
	t.Cleanup(bus.Close)
	network := &adminNet{}
	opts := Options{
		Config: config.Config{
			ListenAddr: ":0", DataDir: dataDir, OpenTTDBin: os.Args[0],
			PortRangeStart: 3979, PortRangeEnd: 3999, LogLevel: "info",
		},
		DB:          openDB(t, filepath.Join(dataDir, "manager.db")),
		Bus:         bus,
		Logger:      logger,
		Timing:      testTiming(),
		AdminDialer: network.dial,
	}
	if mutate != nil {
		mutate(&opts)
	}
	h := &harness{opts: opts, net: network, rec: newRecorder(t, opts.Bus)}
	h.m = h.newManager(t)
	network.manager = h.m
	return h
}

func (h *harness) newManager(t *testing.T) *Manager {
	t.Helper()
	m, err := NewManager(h.opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := m.Shutdown(ctx); err != nil {
			t.Errorf("cleanup shutdown: %v", err)
		}
	})
	return m
}

// newStoreHarness is a harness with a NewGRF library, backups and an activity
// log.
func newStoreHarness(t *testing.T) *harness {
	t.Helper()
	return newHarness(t, func(o *Options) {
		library, err := newgrf.NewStore(o.Config.NewGRFsDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := library.Close(); err != nil {
				t.Error(err)
			}
		})
		backups, err := backup.NewStore(o.DB, o.Config.BackupsDir(), o.Logger)
		if err != nil {
			t.Fatal(err)
		}
		log, err := activity.NewStore(o.DB, activity.Options{Logger: o.Logger})
		if err != nil {
			t.Fatal(err)
		}
		o.NewGRFs, o.Backups, o.Activity = library, backups, log
	})
}

func (h *harness) awaitEvent(t *testing.T, typ events.EventType, id string, count int) []events.Event {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		got := h.rec.of(typ, id)
		if len(got) >= count {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d %s events, want %d", len(got), typ, count)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (h *harness) actions(t *testing.T, id string) []string {
	t.Helper()
	entries, err := h.m.ListActivity(context.Background(), activity.ListFilter{ServerID: id})
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, e := range entries {
		actions = append(actions, e.Actor+" "+e.Action)
	}
	return actions
}

func TestWithoutOptionalStores(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	v := h.create(t, CreateRequest{}, "")
	if _, err := h.m.ListLibraryNewGRFs(); err == nil {
		t.Error("library without a store")
	}
	if _, err := h.m.GetServerNewGRFs(v.ID); err == nil {
		t.Error("newgrfs without a store")
	}
	if _, err := h.m.CreateBackup(context.Background(), v.ID, false); err == nil {
		t.Error("backup without a store")
	}
	if err := h.m.Delete(context.Background(), v.ID, false); err != nil {
		t.Error(err)
	}
}

func (h *harness) create(t *testing.T, req CreateRequest, mode string) ServerView {
	t.Helper()
	if req.Name == "" {
		req.Name = "Test"
	}
	v, err := h.m.Create(context.Background(), req)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if mode != "" {
		h.setMode(t, v.ID, mode)
	}
	return v
}

func (h *harness) setMode(t *testing.T, id, mode string) {
	t.Helper()
	path := filepath.Join(h.opts.Config.ServersDir(), id, fakeModeFile)
	if err := os.WriteFile(path, []byte(mode), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (h *harness) view(t *testing.T, id string) ServerView {
	t.Helper()
	v, err := h.m.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (h *harness) start(t *testing.T, id string) {
	t.Helper()
	if err := h.m.Start(context.Background(), id); err != nil {
		t.Fatalf("start: %v", err)
	}
}

func (h *harness) stop(t *testing.T, id string) {
	t.Helper()
	if err := h.m.Stop(context.Background(), id); err != nil {
		t.Fatalf("stop: %v", err)
	}
}

func (h *harness) await(t *testing.T, id, what string, cond func(RuntimeState) bool) RuntimeState {
	t.Helper()
	var last RuntimeState
	deadline := time.Now().Add(20 * time.Second)
	for {
		last = h.view(t, id).Runtime
		if cond(last) {
			return last
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s; runtime = %+v", what, last)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (h *harness) awaitState(t *testing.T, id string, state State) RuntimeState {
	t.Helper()
	return h.await(t, id, "state "+string(state), func(r RuntimeState) bool { return r.State == state })
}

func (h *harness) logs(t *testing.T, id string) []process.LogEntry {
	t.Helper()
	entries, err := h.m.Logs(id)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func (h *harness) hasLog(t *testing.T, id, source, substr string) bool {
	t.Helper()
	return slices.ContainsFunc(h.logs(t, id), func(e process.LogEntry) bool {
		return e.Source == source && strings.Contains(e.Line, substr)
	})
}

func (h *harness) awaitLog(t *testing.T, id, source, substr string) {
	t.Helper()
	eventually(t, source+" line "+substr, func() bool { return h.hasLog(t, id, source, substr) })
}

// typeLine writes a line to the standard input of the fake server.
func (h *harness) typeLine(t *testing.T, id, line string) {
	t.Helper()
	i, err := h.m.lookup(id)
	if err != nil {
		t.Fatal(err)
	}
	i.mu.Lock()
	x := i.run
	i.mu.Unlock()
	if x == nil {
		t.Fatal("server has no process")
	}
	if err := x.runner.WriteLine(line); err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// recorder keeps every event published on the bus.
type recorder struct {
	mu     sync.Mutex
	events []events.Event
}

func newRecorder(t *testing.T, bus *events.Bus) *recorder {
	t.Helper()
	ch, unsubscribe := bus.Subscribe(events.Filter{Buffer: 10000})
	r := &recorder{}
	var wg sync.WaitGroup
	wg.Go(func() {
		for e := range ch {
			r.mu.Lock()
			r.events = append(r.events, e)
			r.mu.Unlock()
		}
	})
	t.Cleanup(func() { unsubscribe(); wg.Wait() })
	return r
}

func (r *recorder) of(typ events.EventType, id string) []events.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []events.Event
	for _, e := range r.events {
		if e.Type == typ && e.ServerID == id {
			out = append(out, e)
		}
	}
	return out
}

func (r *recorder) states(id string) []State {
	var states []State
	for _, e := range r.of(events.TypeServerStateChanged, id) {
		s := e.Data.(RuntimeState).State
		if len(states) == 0 || states[len(states)-1] != s {
			states = append(states, s)
		}
	}
	return states
}

func (r *recorder) awaitStates(t *testing.T, id string, want ...State) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !slices.Equal(r.states(id), want) {
		if time.Now().After(deadline) {
			t.Fatalf("states = %v, want %v", r.states(id), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestCreateGetListDelete(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	if list := h.m.List(); list == nil || len(list) != 0 {
		t.Fatalf("empty list = %#v", list)
	}

	v := h.create(t, CreateRequest{
		Name: "  Alpha ", Description: "first", RconPassword: "rcon-secret", ServerPassword: "join-secret",
		MapX: 7, MapY: 8, Landscape: "arctic", StartingYear: 1962, MaxClients: 10, Autosave: "quarterly",
		AutoRestart: true,
	}, "")
	if !idPattern.MatchString(v.ID) || v.Name != "Alpha" || v.GamePort != 3979 || !v.AutoRestart || v.AutoStart {
		t.Errorf("view = %+v", v)
	}
	wantConfig := ConfigSummary{
		ServerGameType: "local", MaxClients: 10, MaxCompanies: 15, MapX: 7, MapY: 8, Landscape: "arctic",
		StartingYear: 1962, TownName: "english", Autosave: "quarterly", HasServerPassword: true, HasRconPassword: true,
	}
	if v.Config != wantConfig {
		t.Errorf("config = %+v, want %+v", v.Config, wantConfig)
	}
	if v.Runtime.State != StateStopped || v.Runtime.Players == nil || v.Runtime.StartedAt != nil || v.Runtime.ExitCode != nil {
		t.Errorf("runtime = %+v", v.Runtime)
	}

	dir := filepath.Join(h.opts.Config.ServersDir(), v.ID)
	for _, name := range []string{"openttd.cfg", "private.cfg", "secrets.cfg", "save", "logs"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if name == "secrets.cfg" && runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Errorf("secrets.cfg mode = %v", info.Mode())
		}
	}
	password, err := readAdminPassword(dir)
	if err != nil || len(password) != 32 {
		t.Fatalf("admin password length %d, %v", len(password), err)
	}
	main, err := ini.LoadFile(filepath.Join(dir, "openttd.cfg"))
	if err != nil {
		t.Fatal(err)
	}
	if port, _ := main.Get("network", "server_admin_port"); port != "14000" {
		t.Errorf("admin port = %s", port)
	}

	snapshot, err := h.m.GetSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{password, "rcon-secret", "join-secret", "14000", "adminPort"} {
		if strings.Contains(string(encoded), secret) {
			t.Errorf("snapshot leaks %q", secret)
		}
	}
	for _, want := range []string{`{"servers":[{"id":"srv_`, `"players":[]`, `"startedAt":null`, `"exitCode":null`, `"hasRconPassword":true`} {
		if !strings.Contains(string(encoded), want) {
			t.Errorf("snapshot lacks %s: %s", want, encoded)
		}
	}

	second := h.create(t, CreateRequest{Name: "Beta"}, "")
	if second.GamePort != 3980 {
		t.Errorf("second game port = %d", second.GamePort)
	}
	if list := h.m.List(); len(list) != 2 || list[0].ID != v.ID {
		t.Errorf("list = %+v", list)
	}
	eventually(t, "created event", func() bool { return len(h.rec.of(events.TypeServerCreated, v.ID)) == 1 })
	if data := h.rec.of(events.TypeServerCreated, v.ID)[0].Data.(ServerView); data.ID != v.ID {
		t.Errorf("created data = %+v", data)
	}

	if err := h.m.Delete(ctx, v.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("server directory still there: %v", err)
	}
	eventually(t, "deleted event", func() bool { return len(h.rec.of(events.TypeServerDeleted, v.ID)) == 1 })
	if data := h.rec.of(events.TypeServerDeleted, v.ID)[0].Data; data != (DeletedData{ID: v.ID}) {
		t.Errorf("deleted data = %+v", data)
	}
	for name, err := range map[string]error{
		"get":     errOf(h.m.Get(v.ID)),
		"logs":    errOf(h.m.Logs(v.ID)),
		"command": errOf(h.m.RunCommand(ctx, v.ID, "x")),
		"start":   h.m.Start(ctx, v.ID),
		"stop":    h.m.Stop(ctx, v.ID),
		"restart": h.m.Restart(ctx, v.ID),
		"delete":  h.m.Delete(ctx, v.ID, true),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s after delete = %v, want ErrNotFound", name, err)
		}
	}
	if again := h.create(t, CreateRequest{}, ""); again.GamePort != 3979 {
		t.Errorf("freed port not reused: %d", again.GamePort)
	}
}

func errOf[T any](_ T, err error) error { return err }

func TestCreateValidationAndPorts(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	for name, req := range map[string]CreateRequest{
		"no name":      {Name: "  "},
		"long name":    {Name: strings.Repeat("x", 80)},
		"newline":      {Name: "a\n[network]"},
		"description":  {Name: "a", Description: strings.Repeat("x", 1001)},
		"port":         {Name: "a", GamePort: 70000},
		"negative":     {Name: "a", GamePort: -1},
		"landscape":    {Name: "a", Landscape: "mars"},
		"password":     {Name: "a", RconPassword: strings.Repeat("p", 33)},
		"autosave":     {Name: "a", Autosave: "sometimes"},
		"max clients":  {Name: "a", MaxClients: 1000},
		"password tab": {Name: "a", ServerPassword: "a\tb"},
	} {
		if _, err := h.m.Create(ctx, req); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: err = %v, want ErrInvalidInput", name, err)
		}
	}

	outside := h.create(t, CreateRequest{GamePort: 5000}, "")
	if outside.GamePort != 5000 {
		t.Errorf("requested port = %d", outside.GamePort)
	}
	for _, taken := range []int{5000, 14000} { // a game and an admin port
		if _, err := h.m.Create(ctx, CreateRequest{Name: "a", GamePort: taken}); !errors.Is(err, ErrConflict) {
			t.Errorf("port %d: err = %v, want ErrConflict", taken, err)
		}
	}
	// A game port inside the admin range is skipped by the admin allocation.
	h.create(t, CreateRequest{GamePort: 14001}, "")
	third := h.create(t, CreateRequest{}, "")
	i, err := h.m.lookup(third.ID)
	if err != nil {
		t.Fatal(err)
	}
	if i.adminPort != 14003 {
		t.Errorf("admin port = %d, want 14003", i.adminPort)
	}
}

func TestPortAllocation(t *testing.T) {
	t.Parallel()
	games, admins := portRange{13999, 14001}, portRange{14000, 14003}
	if got, err := allocateAdminPort(admins, games, map[int]bool{14002: true}, 14003); err == nil {
		t.Errorf("admin port = %d, want exhaustion", got)
	}
	if got, err := allocateAdminPort(admins, games, map[int]bool{}, 14002); got != 14003 {
		t.Errorf("admin port = %d, %v", got, err)
	}
	if _, err := allocateGamePort(0, portRange{1, 2}, map[int]bool{1: true, 2: true}); !errors.Is(err, ErrNoPortsAvailable) {
		t.Errorf("err = %v", err)
	}
}

func TestGamePortExhaustionAndConcurrentCreate(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) { o.Config.PortRangeStart, o.Config.PortRangeEnd = 4000, 4004 })
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Go(func() {
			_, err := h.m.Create(context.Background(), CreateRequest{Name: "c"})
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	exhausted := 0
	for err := range errs {
		if errors.Is(err, ErrNoPortsAvailable) {
			exhausted++
		} else if err != nil {
			t.Error(err)
		}
	}
	ports := map[int]bool{}
	for _, i := range h.m.instances() {
		ports[i.view().GamePort], ports[i.adminPort] = true, true
	}
	if exhausted != 3 || len(ports) != 10 {
		t.Errorf("exhausted = %d, distinct ports = %d", exhausted, len(ports))
	}
}

func TestCreateCleansUpWhenInsertFails(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	if _, err := h.opts.DB.Exec(`CREATE TRIGGER nope BEFORE INSERT ON servers BEGIN SELECT RAISE(ABORT, 'nope'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.Create(context.Background(), CreateRequest{Name: "a"}); err == nil {
		t.Fatal("create succeeded")
	}
	entries, err := os.ReadDir(h.opts.Config.ServersDir())
	if err != nil || len(entries) != 0 {
		t.Errorf("leftovers: %v, %v", entries, err)
	}
	if len(h.m.List()) != 0 {
		t.Error("server registered")
	}
}

func TestServerDirRejectsTraversal(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"", "..", "../x", "srv_../../../..", "srv_0123456789ab/..", "srv_0123456789AB", `srv_0123456789ab\x`} {
		if dir, err := serverDir("/data", id); err == nil {
			t.Errorf("serverDir(%q) = %q", id, dir)
		}
	}
}

func TestLifecycleWithAdminBridge(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.net.refuse = 3
	ctx := context.Background()
	v := h.create(t, CreateRequest{}, "")

	if _, err := h.m.RunCommand(ctx, v.ID, "x"); !errors.Is(err, ErrNotRunning) {
		t.Errorf("command while stopped = %v", err)
	}
	if err := h.m.Stop(ctx, v.ID); !errors.Is(err, ErrNotRunning) {
		t.Errorf("stop while stopped = %v", err)
	}

	h.start(t, v.ID)
	session := h.net.session(t, 1)
	r := h.awaitState(t, v.ID, StateRunning)
	if !r.AdminConnected || r.PID <= 0 || r.StartedAt == nil || r.OpenTTDVersion != "15.3" ||
		r.MapWidth != 128 || r.MapHeight != 256 || r.Landscape != "arctic" || r.GameDate != admin.FormatDate(fakeWelcome.StartDate) {
		t.Errorf("runtime = %+v", r)
	}
	password, err := readAdminPassword(filepath.Join(h.opts.Config.ServersDir(), v.ID))
	if err != nil || session.cfg.Password != password || session.cfg.Addr != "127.0.0.1:14000" {
		t.Errorf("dialled %s with the wrong settings (%v)", session.cfg.Addr, err)
	}
	eventually(t, "polls", func() bool { _, polls, _ := session.history(); return len(polls) == 5 })
	subs, polls, _ := session.history()
	if want := []admin.UpdateType{admin.UpdateClientInfo, admin.UpdateDate, admin.UpdateCompanyInfo, admin.UpdateCompanyEconomy, admin.UpdateCompanyStats}; !slices.Equal(polls, want) {
		t.Errorf("polls = %v", polls)
	}
	if !slices.Equal(subs, []admin.UpdateType{admin.UpdateConsole, admin.UpdateClientInfo, admin.UpdateDate,
		admin.UpdateCompanyInfo, admin.UpdateCompanyEconomy, admin.UpdateCompanyStats, admin.UpdateChat, admin.UpdateCmdLogging}) {
		t.Errorf("subscriptions = %v", subs)
	}
	if err := h.m.Start(ctx, v.ID); !errors.Is(err, ErrConflict) {
		t.Errorf("start while running = %v", err)
	}
	if err := h.m.Delete(ctx, v.ID, false); !errors.Is(err, ErrConflict) {
		t.Errorf("delete while running = %v", err)
	}

	// Process output that the admin console mirrors is dropped.
	h.typeLine(t, v.ID, "say duplicate-stdout")
	h.typeLine(t, v.ID, "warn [2000-01-01 00:00:00] dbg: [net:3] duplicate-debug")
	h.typeLine(t, v.ID, "warn real-stderr-problem")
	h.awaitLog(t, v.ID, process.StreamStderr, "real-stderr-problem")
	if h.hasLog(t, v.ID, process.StreamStdout, "duplicate-stdout") || h.hasLog(t, v.ID, process.StreamStderr, "duplicate-debug") {
		t.Errorf("mirrored output was recorded: %+v", h.logs(t, v.ID))
	}

	session.send(
		admin.ConsoleEvent{Origin: "net", Message: "‎‎console line"},
		admin.DateEvent{Date: 730000},
		admin.ClientInfoEvent{ClientID: admin.ServerClientID, Name: "Server", CompanyID: admin.CompanySpectator},
		admin.ClientInfoEvent{ClientID: 7, Name: "zed", CompanyID: admin.CompanySpectator, JoinDate: 730000},
		admin.ClientInfoEvent{ClientID: 3, Name: "amy", CompanyID: 0, JoinDate: 730000},
		admin.ClientUpdateEvent{ClientID: 7, Name: "zed2", CompanyID: 1},
	)
	r = h.await(t, v.ID, "players", func(r RuntimeState) bool { return r.PlayerCount == 2 && r.Players[1].Name == "zed2" })
	date := admin.FormatDate(730000)
	if want := []Player{{3, "amy", 0, date, ""}, {7, "zed2", 1, date, ""}}; !slices.Equal(r.Players, want) || r.GameDate != date {
		t.Errorf("players = %+v, date = %s", r.Players, r.GameDate)
	}
	h.awaitLog(t, v.ID, SourceConsole, "console line")
	for _, e := range h.logs(t, v.ID) {
		if e.Source == SourceConsole && (e.Line != "console line" || e.Origin != "net") {
			t.Errorf("console entry = %+v", e)
		}
	}
	session.send(admin.ClientQuitEvent{ClientID: 3}, admin.ClientErrorEvent{ClientID: 7})
	h.await(t, v.ID, "no players", func(r RuntimeState) bool { return r.PlayerCount == 0 })
	eventually(t, "events", func() bool {
		return len(h.rec.of(events.TypeServerPlayersUpdated, v.ID)) >= 5 &&
			len(h.rec.of(events.TypeServerDateChanged, v.ID)) == 1 &&
			len(h.rec.of(events.TypeServerConsole, v.ID)) == 1
	})

	// A new game resets the players and polls again.
	session.send(admin.ClientInfoEvent{ClientID: 9, Name: "bob"})
	h.await(t, v.ID, "bob", func(r RuntimeState) bool { return r.PlayerCount == 1 })
	next := fakeWelcome
	next.MapWidth = 512
	session.send(admin.NewGameEvent{}, admin.WelcomeEvent{WelcomeInfo: next})
	h.await(t, v.ID, "new map", func(r RuntimeState) bool { return r.MapWidth == 512 && r.PlayerCount == 0 })
	eventually(t, "second poll", func() bool { _, polls, _ := session.history(); return len(polls) == 10 })

	lines, err := h.m.RunCommand(ctx, v.ID, "server_info")
	if err != nil || len(lines) != 1 || lines[0].Output != "out: server_info" {
		t.Fatalf("lines = %+v, %v", lines, err)
	}
	if !h.hasLog(t, v.ID, SourceCommand, "server_info") || !h.hasLog(t, v.ID, SourceRcon, "out: server_info") {
		t.Errorf("command not recorded: %+v", h.logs(t, v.ID))
	}
	for _, bad := range []string{"", "  ", "a\nquit", "a\x00", strings.Repeat("x", 500)} {
		if _, err := h.m.RunCommand(ctx, v.ID, bad); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("command %q = %v", bad, err)
		}
	}

	// A lost session is re-established while the process lives.
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	second := h.net.session(t, 2)
	h.await(t, v.ID, "reconnect", func(r RuntimeState) bool { return r.AdminConnected })
	if got := h.view(t, v.ID).Runtime.State; got != StateRunning {
		t.Errorf("state = %s", got)
	}

	h.stop(t, v.ID)
	r = h.view(t, v.ID).Runtime
	if r.State != StateStopped || r.PID != 0 || r.AdminConnected || r.StartedAt != nil || r.ExitCode == nil || *r.ExitCode != 0 || r.LastError != "" || r.PlayerCount != 0 {
		t.Errorf("runtime after stop = %+v", r)
	}
	// Stop saves the game before sending quit.
	if _, _, commands := second.history(); !slices.Equal(commands, []string{`save "autosave/exit"`, "quit"}) {
		t.Errorf("commands = %v", commands)
	}
	h.rec.awaitStates(t, v.ID, StateStarting, StateRunning, StateStopping, StateStopped)

	h.start(t, v.ID)
	h.awaitState(t, v.ID, StateRunning)
	before := h.view(t, v.ID).Runtime.PID
	if err := h.m.Restart(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	r = h.awaitState(t, v.ID, StateRunning)
	if r.PID == before {
		t.Error("restart kept the process")
	}
	if err := h.m.Delete(ctx, v.ID, true); err != nil {
		t.Fatal(err)
	}
}

func TestStopFallsBackToStdin(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.net.refuse = -1
	v := h.create(t, CreateRequest{}, "")
	h.start(t, v.ID)
	h.awaitLog(t, v.ID, process.StreamStdout, "fake ready")
	if got := h.view(t, v.ID).Runtime.State; got != StateStarting {
		t.Errorf("state = %s", got)
	}
	if _, err := h.m.RunCommand(context.Background(), v.ID, "x"); !errors.Is(err, ErrNotRunning) {
		t.Errorf("command while starting = %v", err)
	}
	// The launch arguments, and output published while there is no admin port.
	cfg := filepath.Join(h.opts.Config.ServersDir(), v.ID, "openttd.cfg")
	h.awaitLog(t, v.ID, process.StreamStdout, "args: -D -c "+cfg+" -x")
	h.awaitLog(t, v.ID, process.StreamStderr, "dbg: [net:3]")
	h.stop(t, v.ID)
	if r := h.view(t, v.ID).Runtime; r.State != StateStopped || *r.ExitCode != 0 {
		t.Errorf("runtime = %+v", r)
	}
	eventually(t, "log events", func() bool { return len(h.rec.of(events.TypeServerLog, v.ID)) >= 3 })
}

func TestStopKillsStubbornProcess(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) { o.Timing.QuitTimeout = 100 * time.Millisecond })
	v := h.create(t, CreateRequest{}, "stubborn")
	h.start(t, v.ID)
	h.awaitState(t, v.ID, StateRunning)
	h.awaitLog(t, v.ID, SourceSystem, "Starting")
	h.stop(t, v.ID)
	if r := h.view(t, v.ID).Runtime; r.State != StateStopped || r.PID != 0 {
		t.Errorf("runtime = %+v", r)
	}
}

func TestUnexpectedExit(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()

	v := h.create(t, CreateRequest{}, "")
	h.start(t, v.ID)
	h.awaitState(t, v.ID, StateRunning)
	h.typeLine(t, v.ID, "die")
	r := h.awaitState(t, v.ID, StateCrashed)
	if r.ExitCode == nil || *r.ExitCode != 5 || !strings.Contains(r.LastError, "fake: it died") || r.PID != 0 || r.AdminConnected {
		t.Errorf("runtime = %+v", r)
	}

	// Exit code 0 before the server ever came up is a failure too.
	h.net.mu.Lock()
	h.net.refuse = -1
	h.net.mu.Unlock()
	early := h.create(t, CreateRequest{}, "exit0")
	h.start(t, early.ID)
	if r := h.awaitState(t, early.ID, StateCrashed); *r.ExitCode != 0 {
		t.Errorf("runtime = %+v", r)
	}
	h.stop(t, early.ID) // acknowledges the crash
	if r := h.view(t, early.ID).Runtime; r.State != StateStopped || r.LastError != "" {
		t.Errorf("runtime = %+v", r)
	}

	// A quit command is a deliberate exit: no automatic restart.
	h.net.mu.Lock()
	h.net.refuse = 0
	h.net.mu.Unlock()
	quitter := h.create(t, CreateRequest{AutoRestart: true}, "")
	h.start(t, quitter.ID)
	h.awaitState(t, quitter.ID, StateRunning)
	if _, err := h.m.RunCommand(ctx, quitter.ID, "quit"); err != nil {
		t.Fatal(err)
	}
	h.awaitState(t, quitter.ID, StateStopped)
	time.Sleep(100 * time.Millisecond)
	h.rec.awaitStates(t, quitter.ID, StateStarting, StateRunning, StateStopped)
}

func TestCrashLoopGivesUp(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.net.refuse = -1
	v := h.create(t, CreateRequest{AutoRestart: true}, "crash")
	h.start(t, v.ID)
	r := h.await(t, v.ID, "giving up", func(r RuntimeState) bool {
		return r.State == StateCrashed && strings.Contains(r.LastError, "giving up after 3 automatic restarts")
	})
	if *r.ExitCode != 7 || !strings.Contains(r.LastError, "fake: assertion failed") {
		t.Errorf("runtime = %+v", r)
	}
	time.Sleep(200 * time.Millisecond)
	h.rec.awaitStates(t, v.ID,
		StateStarting, StateCrashed, StateStarting, StateCrashed,
		StateStarting, StateCrashed, StateStarting, StateCrashed)

	// A manual start gets new attempts, and one of them may succeed.
	h.net.mu.Lock()
	h.net.refuse = 0
	h.net.mu.Unlock()
	h.setMode(t, v.ID, "")
	h.start(t, v.ID)
	h.awaitState(t, v.ID, StateRunning)
	h.typeLine(t, v.ID, "die")
	h.awaitState(t, v.ID, StateCrashed)
	h.awaitState(t, v.ID, StateRunning) // restarted automatically
}

func TestStopCancelsPendingRestart(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) { o.Timing.RestartBackoff = []time.Duration{time.Hour} })
	h.net.refuse = -1
	v := h.create(t, CreateRequest{AutoRestart: true}, "crash")
	h.start(t, v.ID)
	h.await(t, v.ID, "pending restart", func(r RuntimeState) bool {
		return r.State == StateCrashed && strings.Contains(r.LastError, "restarting in 1h0m0s (attempt 1/3)")
	})
	h.stop(t, v.ID)
	if r := h.view(t, v.ID).Runtime; r.State != StateStopped || r.LastError != "" {
		t.Errorf("runtime = %+v", r)
	}
}

func TestStartFailure(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) { o.Config.OpenTTDBin = filepath.Join(o.Config.DataDir, "missing") })
	v := h.create(t, CreateRequest{AutoRestart: true}, "")
	if err := h.m.Start(context.Background(), v.ID); err == nil {
		t.Fatal("start succeeded")
	}
	r := h.view(t, v.ID).Runtime
	if r.State != StateCrashed || r.LastError == "" || r.PID != 0 {
		t.Errorf("runtime = %+v", r)
	}
	if !h.hasLog(t, v.ID, SourceSystem, "Failed to start") {
		t.Errorf("logs = %+v", h.logs(t, v.ID))
	}

	// A missing configuration must not make OpenTTD invent one.
	if err := os.Remove(filepath.Join(h.opts.Config.ServersDir(), v.ID, "openttd.cfg")); err != nil {
		t.Fatal(err)
	}
	if err := h.m.Start(context.Background(), v.ID); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("start without config = %v", err)
	}
}

func TestUnreachableAdminPortIsReported(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) { o.Timing.AdminConnectWindow = 30 * time.Millisecond })
	h.net.refuse = 20
	v := h.create(t, CreateRequest{}, "")
	h.start(t, v.ID)
	h.awaitLog(t, v.ID, SourceSystem, "admin port not reachable")
	r := h.awaitState(t, v.ID, StateRunning) // it keeps trying
	if r.LastError != "" {
		t.Errorf("lastError = %q", r.LastError)
	}
}

func TestLoadExistingAndAutoStart(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	manual := h.create(t, CreateRequest{Name: "manual", RconPassword: "x"}, "")
	auto := h.create(t, CreateRequest{Name: "auto", AutoStart: true}, "")
	broken := h.create(t, CreateRequest{Name: "broken"}, "")
	if err := os.Remove(filepath.Join(h.opts.Config.ServersDir(), broken.ID, "private.cfg")); err != nil {
		t.Fatal(err)
	}
	if err := h.m.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}

	m := h.newManager(t)
	h.m, h.net.manager = m, m
	if err := m.LoadExisting(ctx); err != nil {
		t.Fatal(err)
	}
	if err := m.LoadExisting(ctx); err != nil || len(m.List()) != 3 {
		t.Fatalf("list = %+v, %v", m.List(), err)
	}
	got := h.view(t, manual.ID)
	if got.Config != manual.Config || got.Name != "manual" || !got.CreatedAt.Equal(manual.CreatedAt) || got.Runtime.State != StateStopped {
		t.Errorf("loaded = %+v, created = %+v", got, manual)
	}
	if r := h.view(t, broken.ID).Runtime; !strings.Contains(r.LastError, "private.cfg") {
		t.Errorf("lastError = %q", r.LastError)
	}
	if err := m.StartAutoStartServers(ctx); err != nil {
		t.Fatal(err)
	}
	h.awaitState(t, auto.ID, StateRunning)
	if got := h.view(t, manual.ID).Runtime.State; got != StateStopped {
		t.Errorf("manual server is %s", got)
	}
}

func TestLoadExistingUpgradesBindAddresses(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{Name: "old"}, "")
	path := filepath.Join(h.opts.Config.ServersDir(), v.ID, ini.PrivateConfigName)
	// A server created by a manager that only listened on IPv4.
	private, err := ini.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := private.SetRawLines("server_bind_addresses", []string{"0.0.0.0"}); err != nil {
		t.Fatal(err)
	}
	if err := private.WriteFile(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := h.m.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}

	m := h.newManager(t)
	h.m, h.net.manager = m, m
	if err := m.LoadExisting(ctx); err != nil {
		t.Fatal(err)
	}
	if r := h.view(t, v.ID).Runtime; r.LastError != "" {
		t.Errorf("lastError = %q", r.LastError)
	}
	upgraded, err := ini.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := upgraded.RawLines("server_bind_addresses"); !slices.Equal(got, ini.BindAddresses()) {
		t.Errorf("bind addresses = %q", got)
	}
	if name, _ := upgraded.Get("network", "server_name"); ini.Unquote(name) != "old" {
		t.Errorf("server_name = %q", name)
	}
}

func TestShutdown(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) { o.Timing.RestartBackoff = []time.Duration{time.Hour} })
	ctx := context.Background()
	first := h.create(t, CreateRequest{}, "")
	second := h.create(t, CreateRequest{}, "")
	crashed := h.create(t, CreateRequest{AutoRestart: true}, "")
	idle := h.create(t, CreateRequest{}, "")
	for _, id := range []string{first.ID, second.ID, crashed.ID} {
		h.start(t, id)
		h.awaitState(t, id, StateRunning)
	}
	h.typeLine(t, crashed.ID, "die")
	h.awaitState(t, crashed.ID, StateCrashed)

	if err := h.m.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first.ID, second.ID, idle.ID} {
		if got := h.view(t, id).Runtime.State; got != StateStopped {
			t.Errorf("%s is %s", id, got)
		}
	}
	if err := h.m.Start(ctx, idle.ID); !errors.Is(err, ErrConflict) {
		t.Errorf("start after shutdown = %v", err)
	}
	if err := h.m.Restart(ctx, idle.ID); !errors.Is(err, ErrConflict) {
		t.Errorf("restart after shutdown = %v", err)
	}
	if _, err := h.m.Create(ctx, CreateRequest{Name: "late"}); !errors.Is(err, ErrConflict) {
		t.Errorf("create after shutdown = %v", err)
	}
	if err := h.m.Shutdown(ctx); err != nil {
		t.Errorf("second shutdown = %v", err)
	}
}

func TestShutdownKillsWhenTimeRunsOut(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) {
		o.Timing.QuitTimeout, o.Timing.StopGrace = time.Minute, time.Minute
	})
	v := h.create(t, CreateRequest{}, "stubborn")
	h.start(t, v.ID)
	h.awaitState(t, v.ID, StateRunning)

	// A slow Stop is under way when the shutdown arrives.
	stopped := make(chan error, 1)
	go func() { stopped <- h.m.Stop(context.Background(), v.ID) }()
	h.awaitState(t, v.ID, StateStopping)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := h.m.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("shutdown = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 15*time.Second {
		t.Errorf("shutdown took %s", elapsed)
	}
	if got := h.view(t, v.ID).Runtime.State; got != StateStopped {
		t.Errorf("state = %s", got)
	}
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Error("the concurrent stop did not return")
	}
}

func TestConcurrentOperations(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{}, "")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for _, op := range []func() error{
				func() error { return h.m.Start(ctx, v.ID) },
				func() error { return h.m.Restart(ctx, v.ID) },
				func() error { return errOf(h.m.RunCommand(ctx, v.ID, "x")) },
				func() error { h.m.List(); return nil },
				func() error { return h.m.Stop(ctx, v.ID) },
			} {
				err := op()
				if err != nil && !errors.Is(err, ErrConflict) && !errors.Is(err, ErrNotRunning) && !errors.Is(err, ErrAdminUnavailable) {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if err := h.m.Delete(ctx, v.ID, true); err != nil {
		t.Fatal(err)
	}
}
