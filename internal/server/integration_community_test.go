//go:build integration

package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/openttd/admin"
	"openttd-server-manager/internal/process"
	"openttd-server-manager/internal/stats"
)

func newCommunityHarness(t *testing.T, binary string, log *lockedBuffer) *harness {
	t.Helper()
	logged := withActivity(t)
	return newHarness(t, func(o *Options) {
		o.Config.OpenTTDBin = binary
		o.AdminDialer = nil
		o.Timing = Timing{}
		o.Logger = slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug}))
		logged(o)
	})
}

func assertQuietLog(t *testing.T, log *lockedBuffer) {
	t.Helper()
	for _, line := range strings.Split(log.String(), "\n") {
		if strings.Contains(line, "level=WARN") || strings.Contains(line, "level=ERROR") {
			t.Errorf("manager log: %s", line)
		}
	}
}

func connected(r RuntimeState) bool { return r.State == StateRunning && r.AdminConnected }

func (h *harness) console(t *testing.T, id, command string) string {
	t.Helper()
	lines, err := h.m.RunCommand(context.Background(), id, command)
	if err != nil {
		t.Fatalf("%s: %v", command, err)
	}
	var out []string
	for _, l := range lines {
		out = append(out, l.Output)
	}
	t.Logf("rcon %q: %q", command, out)
	return strings.Join(out, "\n")
}

func (h *harness) bans(t *testing.T, id string) []string {
	t.Helper()
	bans, err := h.m.ListBans(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return bans
}

func TestIntegrationBansAndChat(t *testing.T) {
	binary, native := itBinary(t)
	if !native {
		return
	}
	log := &lockedBuffer{}
	h := newCommunityHarness(t, binary, log)
	ctx := WithActor(context.Background(), "it-admin")
	v := h.create(t, CreateRequest{Name: "Community", MapX: 7, MapY: 7}, "")
	id := v.ID
	dumpLogsOnFailure(t, h, id)

	// Saved while stopped, loaded by OpenTTD at the start.
	if bans, err := h.m.BanIP(ctx, id, "203.0.113.9", ""); err != nil || !slices.Equal(bans, []string{"203.0.113.9"}) {
		t.Fatalf("offline ban = %v, %v", bans, err)
	}
	h.start(t, id)
	h.await(t, id, "running", connected)
	if out := h.console(t, id, "banlist"); !strings.Contains(out, "1) 203.0.113.9") {
		t.Fatalf("OpenTTD did not load the saved ban: %q", out)
	}

	// All subscriptions and polls are accepted: a bad one ends the session.
	time.Sleep(2 * time.Second)
	h.console(t, id, "server_info")
	assertQuietLog(t, log)
	if h.hasLog(t, id, SourceSystem, "Admin connection lost") || !connected(h.view(t, id).Runtime) {
		t.Fatalf("runtime = %+v", h.view(t, id).Runtime)
	}

	// Banned online, with a range and a reason.
	want := []string{"203.0.113.9", "192.0.2.55", "198.51.100.0/24"}
	for _, ip := range want[1:] {
		if _, err := h.m.BanIP(ctx, id, ip, `being "rude" there`); err != nil {
			t.Fatalf("ban %s: %v", ip, err)
		}
	}
	// One typed on the console is listed, though not saved.
	if out := h.console(t, id, "ban 192.0.2.99"); !strings.Contains(out, "Client not online, address added to banlist.") {
		t.Errorf("ban output: %q", out)
	}
	if got := h.bans(t, id); !slices.Equal(got, append(slices.Clone(want), "192.0.2.99")) {
		t.Errorf("bans = %v", got)
	}
	if got := h.bansFile(t, id); !slices.Equal(got, want) {
		t.Errorf("private.cfg = %v", got)
	}

	// The ban list survives a restart, although OpenTTD runs with -x.
	if err := h.m.Restart(ctx, id); err != nil {
		t.Fatal(err)
	}
	h.await(t, id, "restarted", connected)
	out := h.console(t, id, "banlist")
	for _, ip := range want {
		if !strings.Contains(out, ip) {
			t.Errorf("%s is gone after the restart: %q", ip, out)
		}
	}
	if got := h.bans(t, id); !slices.Equal(got, want) {
		t.Errorf("bans after restart = %v", got)
	}

	if _, err := h.m.Unban(ctx, id, "192.0.2.200"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unban unknown = %v", err)
	}
	bans, err := h.m.Unban(ctx, id, "192.0.2.55")
	if err != nil || !slices.Equal(bans, []string{"203.0.113.9", "198.51.100.0/24"}) {
		t.Fatalf("unban = %v, %v", bans, err)
	}
	if out := h.console(t, id, "banlist"); strings.Contains(out, "192.0.2.55") {
		t.Errorf("still banned: %q", out)
	}
	if out := h.console(t, id, "unban 192.0.2.55"); !strings.HasPrefix(out, notBannedPrefix) {
		t.Errorf("unban output changed: %q", out)
	}
	if _, err := h.m.Unban(ctx, id, "198.51.100.0/24"); err != nil {
		t.Errorf("unban range: %v", err)
	}

	// Why loopback may not be banned: the list applies to the admin port.
	h.console(t, id, "ban 127.0.0.0/8")
	i, err := h.m.lookup(id)
	if err != nil {
		t.Fatal(err)
	}
	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	probe, err := admin.Connect(dialCtx, admin.Config{
		Addr:     net.JoinHostPort(adminHost, strconv.Itoa(i.adminPort)),
		Password: adminPassword(t, i.dir),
	})
	t.Logf("connecting while loopback is banned: %v", err)
	if err == nil {
		_ = probe.Close()
		t.Error("the ban list does not apply to the admin port after all")
	}
	h.console(t, id, "unban 127.0.0.0/8")

	// Chat: ours is not echoed, a "say" on the console is.
	sent, err := h.m.SendChat(ctx, id, SendChatRequest{Message: "hello from the manager ✓"})
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	h.awaitLog(t, id, SourceConsole, "hello from the manager ✓")
	for _, req := range []SendChatRequest{
		{Scope: ChatScopeCompany, TargetID: 3, Message: "to an empty company"},
		{Scope: ChatScopeClient, TargetID: 999, Message: "to nobody"},
	} {
		if _, err := h.m.SendChat(ctx, id, req); err != nil {
			t.Errorf("chat %+v: %v", req, err)
		}
	}
	h.console(t, id, `say "said on the console"`)
	eventually(t, "console chat", func() bool {
		return slices.ContainsFunc(h.chat(t, id), func(m ChatMessage) bool { return m.Message == "said on the console" })
	})
	time.Sleep(time.Second)
	history := h.chat(t, id)
	for _, m := range history {
		t.Logf("chat %d: %s", m.ID, describe(m))
	}
	if len(history) != 4 || history[0].Message != sent.Message || history[3].SenderType != ChatSenderAdmin ||
		history[3].ClientID != admin.ServerClientID || history[3].Scope != ChatScopeBroadcast {
		t.Errorf("history = %+v", history)
	}

	h.stop(t, id)
	if bans, err := h.m.Unban(ctx, id, "203.0.113.9"); err != nil || len(bans) != 0 {
		t.Errorf("offline unban = %v, %v", bans, err)
	}
	if got := h.bansFile(t, id); len(got) != 0 {
		t.Errorf("private.cfg = %v", got)
	}
}

// ownAddress is an address of this machine other than loopback, which players
// can be banned by.
func ownAddress(t *testing.T) string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		if ip, ok := a.(*net.IPNet); ok && ip.IP.To4() != nil && !ip.IP.IsLoopback() {
			return ip.IP.String()
		}
	}
	t.Skip("no network address besides loopback")
	return ""
}

// startPlayer runs a second OpenTTD with null drivers as a headless client.
func startPlayer(t *testing.T, binary, host string, port int, name string) *process.Runner {
	t.Helper()
	dir := tempDir(t)
	for file, content := range map[string]string{
		"openttd.cfg": "[version]\nini_version = 7\n",
		"private.cfg": "[network]\nclient_name = " + name + "\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runner, err := process.Start(context.Background(), process.RunConfig{
		Binary: binary,
		Args: []string{"-v", "null:ticks=1000000000", "-s", "null", "-m", "null", "-x",
			"-c", filepath.Join(dir, "openttd.cfg"), "-n", fmt.Sprintf("%s:%d", host, port)},
		Dir: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runner.Stop(context.Background(), 0) })
	return runner
}

// logCommands returns what players do on a running server, as OpenTTD logs it.
func (h *harness) logCommands(t *testing.T, id string) <-chan admin.CommandEvent {
	t.Helper()
	i, err := h.m.lookup(id)
	if err != nil {
		t.Fatal(err)
	}
	client, err := admin.Connect(context.Background(), admin.Config{
		Addr:     net.JoinHostPort(adminHost, strconv.Itoa(i.adminPort)),
		Password: adminPassword(t, i.dir),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if err := client.Subscribe(context.Background(), admin.UpdateCmdLogging, admin.FrequencyAutomatic); err != nil {
		t.Fatal(err)
	}
	commands := make(chan admin.CommandEvent, 1000)
	go func() {
		for event := range client.Events() {
			if e, ok := event.(admin.CommandEvent); ok {
				commands <- e
			}
		}
	}()
	return commands
}

func TestIntegrationPlayersAndCompanies(t *testing.T) {
	binary, native := itBinary(t)
	if !native {
		return
	}
	address := ownAddress(t)
	log := &lockedBuffer{}
	h := newCommunityHarness(t, binary, log)
	ctx := WithActor(context.Background(), "it-admin")
	v := h.create(t, CreateRequest{Name: "Companies", MapX: 7, MapY: 7, StartingYear: 1970}, "")
	id := v.ID
	dumpLogsOnFailure(t, h, id)
	h.start(t, id)
	h.await(t, id, "running", connected)

	join := func(name string) (*process.Runner, Player) {
		t.Helper()
		runner := startPlayer(t, binary, address, v.GamePort, name)
		r := h.await(t, id, name+" in a company", func(r RuntimeState) bool {
			return slices.ContainsFunc(r.Players, func(p Player) bool { return p.Name == name && p.CompanyID < 15 }) &&
				slices.ContainsFunc(r.Companies, func(c Company) bool { return c.PlayerCount == 1 })
		})
		at := slices.IndexFunc(r.Players, func(p Player) bool { return p.Name == name })
		h.awaitActivity(t, id, name+" player.joined "+name+" joined the game", "system company.founded Company #")
		time.Sleep(2 * time.Second) // let the client settle in
		return runner, r.Players[at]
	}
	gone := func(name string) {
		t.Helper()
		h.await(t, id, name+" gone", func(r RuntimeState) bool { return r.PlayerCount == 0 })
		h.awaitActivity(t, id, name+" player.left "+name)
	}
	playerIn := func(company uint8) {
		t.Helper()
		h.await(t, id, fmt.Sprintf("player in %d", company), func(r RuntimeState) bool {
			return len(r.Players) == 1 && r.Players[0].CompanyID == company
		})
	}
	refused := func(err, want error) {
		t.Helper()
		t.Logf("refusal: %v", err)
		if !errors.Is(err, want) {
			t.Errorf("err = %v, want %v", err, want)
		}
	}

	commands := h.logCommands(t, id)
	runner, p := join("m3-mover")
	t.Logf("player %+v, companies %+v", p, h.view(t, id).Runtime.Companies)
	if p.Hostname != address {
		t.Errorf("hostname = %q, want %q", p.Hostname, address)
	}
	company := p.CompanyID
	eventually(t, "economy", func() bool {
		e := h.economy(t, id)
		return len(e.History) > 0 && len(e.Companies) == 1 && e.Companies[0].Loan > 0
	})
	c := h.economy(t, id).Companies[0]
	t.Logf("company %+v", c)
	if c.ID != company || c.IsAI || c.Name == "" || c.InauguratedYear != 1970 || c.PlayerCount != 1 ||
		c.CompanyValue != max(0, c.Money-c.Loan) {
		t.Errorf("company = %+v", c)
	}

	// Its commands are logged. The only one a player without a screen gives is
	// that for its company, which does not count as building.
	select {
	case e := <-commands:
		t.Logf("command %+v", e)
		if e.ClientID != p.ClientID || e.Name != "CmdCompanyCtrl" {
			t.Errorf("command = %+v", e)
		}
	case <-time.After(10 * time.Second):
		t.Error("no command of the player was logged")
	}
	if a, err := h.m.GetBuildActivity(ctx, id, stats.RangeHour); err != nil || len(a.Players) != 0 {
		t.Errorf("activity = %+v, %v", a, err)
	}

	// Console company IDs count from one, spectators stay 255.
	refused(h.m.ResetCompany(ctx, id, company, false), ErrConflict)
	refused(h.m.MovePlayer(ctx, id, p.ClientID, company), ErrConflict)
	refused(h.m.MovePlayer(ctx, id, p.ClientID, 9), ErrNotFound)
	refused(h.m.MovePlayer(ctx, id, 999, 0), ErrNotFound)
	refused(h.m.ResetCompany(ctx, id, 9, false), ErrNotFound)
	refused(h.m.KickPlayer(ctx, id, 999, ""), ErrNotFound)
	_, err := h.m.BanPlayer(ctx, id, 999, "")
	refused(err, ErrNotFound)
	if err := h.m.MovePlayer(ctx, id, p.ClientID, admin.CompanySpectator); err != nil {
		t.Fatalf("to spectators: %v", err)
	}
	playerIn(admin.CompanySpectator)
	h.await(t, id, "empty company", func(r RuntimeState) bool { return len(r.Companies) == 1 && r.Companies[0].PlayerCount == 0 })
	if err := h.m.MovePlayer(ctx, id, p.ClientID, company); err != nil {
		t.Fatalf("back: %v", err)
	}
	playerIn(company)
	time.Sleep(time.Second)
	if err := h.m.MovePlayer(ctx, id, p.ClientID, admin.CompanySpectator); err != nil {
		t.Fatalf("to spectators again: %v", err)
	}
	playerIn(admin.CompanySpectator)
	if err := h.m.ResetCompany(ctx, id, company, false); err != nil {
		t.Fatalf("reset: %v", err)
	}
	h.await(t, id, "company removed", func(r RuntimeState) bool { return len(r.Companies) == 0 })
	h.awaitActivity(t, id, "system company.removed Company #", "it-admin company.reset Reset Company #", "it-admin player.moved Moved m3-mover")

	if err := h.m.KickPlayer(ctx, id, p.ClientID, `bye "friend" \o/ now`); err != nil {
		t.Fatalf("kick: %v", err)
	}
	gone("m3-mover")
	if got := h.bans(t, id); len(got) != 0 {
		t.Errorf("a kick banned: %v", got)
	}
	if err := runner.Stop(ctx, 0); err != nil {
		t.Fatal(err)
	}

	runner, p = join("m3-banned")
	banned, err := h.m.BanPlayer(ctx, id, p.ClientID, "cheating")
	if err != nil || banned != address {
		t.Fatalf("ban = %q, %v", banned, err)
	}
	gone("m3-banned")
	if got := h.bans(t, id); !slices.Equal(got, []string{address}) || !slices.Equal(h.bansFile(t, id), []string{address}) {
		t.Errorf("bans = %v, file %v", got, h.bansFile(t, id))
	}
	if err := runner.Stop(ctx, 0); err != nil {
		t.Fatal(err)
	}
	runner = startPlayer(t, binary, address, v.GamePort, "m3-again")
	time.Sleep(5 * time.Second)
	if r := h.view(t, id).Runtime; r.PlayerCount != 0 {
		t.Errorf("a banned address joined: %+v", r.Players)
	}
	if err := runner.Stop(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if bans, err := h.m.Unban(ctx, id, address); err != nil || len(bans) != 0 {
		t.Errorf("unban = %v, %v", bans, err)
	}

	// An AI company cannot be reset. The monthly subscriptions push its economy.
	for len(commands) > 0 {
		<-commands
	}
	h.console(t, id, "start_ai")
	r := h.await(t, id, "AI company", func(r RuntimeState) bool {
		return slices.ContainsFunc(r.Companies, func(c Company) bool { return c.IsAI })
	})
	ai := r.Companies[slices.IndexFunc(r.Companies, func(c Company) bool { return c.IsAI })]
	refused(h.m.ResetCompany(ctx, id, ai.ID, false), ErrConflict)
	_, err = h.m.EvictCompanyPlayers(ctx, id, ai.ID)
	refused(err, ErrConflict)
	before := len(h.economy(t, id).History)
	deadline := time.Now().Add(150 * time.Second)
	for len(h.economy(t, id).History) < before+2 {
		if time.Now().After(deadline) {
			t.Fatalf("no monthly economy: %+v", h.economy(t, id))
		}
		time.Sleep(time.Second)
	}
	e := h.economy(t, id)
	for _, s := range e.History {
		t.Logf("snapshot %s: %+v", s.GameDate, s.Companies)
	}
	for n := 1; n < len(e.History); n++ {
		if e.History[n].GameDate <= e.History[n-1].GameDate {
			t.Errorf("snapshots out of order: %s after %s", e.History[n].GameDate, e.History[n-1].GameDate)
		}
	}

	// Nor do AIs count as players.
	for len(commands) > 0 {
		t.Errorf("logged for an AI: %+v", <-commands)
	}
	recorded := h.economy(t, id).GameID
	h.console(t, id, "newgame")
	h.await(t, id, "new game", func(r RuntimeState) bool { return connected(r) && len(r.Companies) == 0 })
	eventually(t, "history of the new game", func() bool { return h.economy(t, id).GameID != recorded })
	if e, err := h.m.GetEconomy(ctx, id, recorded); err != nil || len(e.History) < 3 {
		t.Errorf("history of the previous game = %+v, %v", e, err)
	}

	entries, err := h.m.ListActivity(ctx, activity.ListFilter{ServerID: id})
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range slices.Backward(entries) {
		t.Logf("activity: %s %s %s", entry.Actor, entry.Action, entry.Summary)
	}
	assertQuietLog(t, log)
	h.stop(t, id)
}
