package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
	"openttd-server-manager/internal/openttd/ini"
)

// fakeModeration imitates the moderation commands of the OpenTTD 15.3 console,
// with its messages.
type fakeModeration struct {
	mu       sync.Mutex
	bans     []string
	clients  map[int]string // client ID to address
	commands []string
	// answers replaces the output of the commands starting with a key.
	answers map[string][]string
	fail    map[string]error
}

func useModeration(session *fakeAdmin) *fakeModeration {
	f := &fakeModeration{clients: map[int]string{}, answers: map[string][]string{}, fail: map[string]error{}}
	next := session.onRcon
	session.onRcon = func(command string) ([]admin.RconLine, error) {
		if command == "quit" {
			return next(command)
		}
		return f.run(command)
	}
	return f
}

func (f *fakeModeration) set(change func(f *fakeModeration)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

func (f *fakeModeration) history() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.commands)
}

// take returns the commands since the last call, without the reading ones.
func (f *fakeModeration) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	commands := slices.DeleteFunc(f.commands, func(c string) bool { return c == "banlist" })
	f.commands = nil
	return commands
}

func (f *fakeModeration) banned() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.bans)
}

func (f *fakeModeration) run(command string) ([]admin.RconLine, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, command)
	for prefix, err := range f.fail {
		if strings.HasPrefix(command, prefix) {
			return nil, err
		}
	}
	for prefix, output := range f.answers {
		if strings.HasPrefix(command, prefix) {
			return rconLines(output...), nil
		}
	}
	verb, rest, _ := strings.Cut(command, " ")
	arg, _, _ := strings.Cut(rest, " ")
	ban := func(address string) {
		if !slices.Contains(f.bans, address) {
			f.bans = append(f.bans, address)
		}
	}
	switch verb {
	case "banlist":
		out := []string{"Banlist:"}
		for n, address := range f.bans {
			out = append(out, fmt.Sprintf("  %d) %s", n+1, address))
		}
		return rconLines(out...), nil
	case "ban", "kick":
		if strings.ContainsAny(arg, ".:") {
			ban(arg)
			return rconLines("Client not online, address added to banlist."), nil
		}
		id, err := strconv.Atoi(arg)
		if err != nil {
			return rconLines("The given client-id is not a valid number."), nil
		}
		address, ok := f.clients[id]
		if !ok {
			return rconLines("Invalid client-id."), nil
		}
		delete(f.clients, id)
		if verb == "kick" {
			return nil, nil // silent
		}
		ban(address)
		return rconLines("Banned 1 client(s)."), nil
	case "unban":
		if at := slices.Index(f.bans, arg); at >= 0 {
			f.bans = slices.Delete(f.bans, at, at+1)
			return rconLines("Unbanned " + arg + "."), nil
		}
		return rconLines("Invalid list index or IP not in ban-list.", "For a list of banned IP's, see the command 'banlist'."), nil
	case "move":
		// The chat notices of a move name players and companies.
		return rconLines("‎*** cannot error not found has joined company #1"), nil
	case "reset_company":
		return rconLines("Company deleted."), nil
	}
	return rconLines("Command '" + verb + "' not found."), nil
}

// bansFile returns the [bans] of private.cfg and checks that the rest of the
// file survived.
func (h *harness) bansFile(t *testing.T, id string) []string {
	t.Helper()
	private, err := ini.LoadFile(filepath.Join(h.dir(id), ini.PrivateConfigName))
	if err != nil {
		t.Fatal(err)
	}
	if name, _ := private.Get("network", "server_name"); name == "" || !slices.Equal(private.RawLines("server_bind_addresses"), ini.BindAddresses()) {
		t.Errorf("private.cfg was damaged:\n%s", private)
	}
	return private.RawLines("bans")
}

func (h *harness) awaitBansEvent(t *testing.T, id string, want ...string) {
	t.Helper()
	eventually(t, fmt.Sprint("bans event ", want), func() bool {
		all := h.rec.of(events.TypeServerBansChanged, id)
		if len(all) == 0 {
			return false
		}
		data := all[len(all)-1].Data.(BansChangedData)
		return data.Bans != nil && slices.Equal(data.Bans, want)
	})
}

func TestBansOffline(t *testing.T) {
	t.Parallel()
	h := newHarness(t, withActivity(t))
	ctx := WithActor(context.Background(), "root")
	v := h.create(t, CreateRequest{}, "")
	bans, err := h.m.ListBans(ctx, v.ID)
	if err != nil || bans == nil || len(bans) != 0 {
		t.Fatalf("bans = %#v, %v", bans, err)
	}

	for _, bad := range []string{"", "  ", "host.example", "1.2.3", "1.2.3.4/33", "1.2.3.4 5", `1.2.3.4"`,
		"fe80::1%eth0", "fe80::1%\" quit", "01.2.3.4",
		// These would shut the manager out of the admin port.
		"127.0.0.1", "127.0.0.0/8", "127.9.9.9/8", "64.0.0.0/2", "::ffff:127.0.0.1"} {
		if _, err := h.m.BanIP(ctx, v.ID, bad, ""); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("ban %q = %v", bad, err)
		}
	}
	for _, bad := range []string{`back\`, "a\nb", strings.Repeat("x", 121), "a\xff"} {
		if _, err := h.m.BanIP(ctx, v.ID, "192.0.2.1", bad); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("reason %q = %v", bad, err)
		}
	}
	if got := h.bansFile(t, v.ID); len(got) != 0 {
		t.Fatalf("bans after invalid input = %v", got)
	}

	// A range of zero bits is a single host to OpenTTD, so it shuts nobody out.
	want := []string{"192.0.2.55", "198.51.100.0/24", "2001:db8::1", "0.0.0.0/0"}
	for n, ip := range want {
		bans, err = h.m.BanIP(ctx, v.ID, " "+ip+" ", "griefing")
		if err != nil || !slices.Equal(bans, want[:n+1]) {
			t.Fatalf("ban %s = %v, %v", ip, bans, err)
		}
	}
	if bans, err = h.m.BanIP(ctx, v.ID, want[0], ""); err != nil || !slices.Equal(bans, want) {
		t.Errorf("banning twice = %v, %v", bans, err)
	}
	if got := h.bansFile(t, v.ID); !slices.Equal(got, want) {
		t.Errorf("file = %v", got)
	}
	if bans, err = h.m.ListBans(ctx, v.ID); err != nil || !slices.Equal(bans, want) {
		t.Errorf("list = %v, %v", bans, err)
	}
	h.awaitBansEvent(t, v.ID, want...)

	for _, bad := range []string{"", "a b", `a"b`, "a'b", "a;b", "a\x00", strings.Repeat("1", 65)} {
		if _, err := h.m.Unban(ctx, v.ID, bad); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("unban %q = %v", bad, err)
		}
	}
	for _, unknown := range []string{"192.0.2.56", "1"} {
		if _, err := h.m.Unban(ctx, v.ID, unknown); !errors.Is(err, ErrNotFound) {
			t.Errorf("unban %q = %v", unknown, err)
		}
	}
	bans, err = h.m.Unban(ctx, v.ID, " 198.51.100.0/24 ")
	if err != nil || !slices.Equal(bans, []string{"192.0.2.55", "2001:db8::1", "0.0.0.0/0"}) {
		t.Errorf("unban = %v, %v", bans, err)
	}
	for _, ip := range bans {
		if bans, err = h.m.Unban(ctx, v.ID, ip); err != nil {
			t.Fatal(err)
		}
	}
	if bans == nil || len(bans) != 0 || len(h.bansFile(t, v.ID)) != 0 {
		t.Errorf("bans = %#v, file %v", bans, h.bansFile(t, v.ID))
	}
	h.awaitActivity(t, v.ID, "root player.banned Banned 192.0.2.55: griefing", "root player.unbanned Unbanned 198.51.100.0/24")

	for _, err := range []error{
		errOf(h.m.ListBans(ctx, "srv_000000000000")),
		errOf(h.m.BanIP(ctx, "srv_000000000000", "192.0.2.1", "")),
		errOf(h.m.Unban(ctx, "srv_000000000000", "192.0.2.1")),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("unknown server = %v", err)
		}
	}
	if _, err := h.m.BanPlayer(ctx, v.ID, 5, ""); !errors.Is(err, ErrNotRunning) {
		t.Errorf("ban player while stopped = %v", err)
	}
}

func TestBansOnline(t *testing.T) {
	t.Parallel()
	h := newHarness(t, withActivity(t))
	ctx := WithActor(context.Background(), "root")
	v := h.create(t, CreateRequest{}, "")
	id := v.ID
	// Saved while stopped; the fake "loads" it at its start.
	if _, err := h.m.BanIP(ctx, id, "203.0.113.1", ""); err != nil {
		t.Fatal(err)
	}
	h.start(t, id)
	session := h.net.session(t, 1)
	f := useModeration(session)
	f.set(func(f *fakeModeration) {
		f.bans = []string{"203.0.113.1", "203.0.113.2"} // the second typed on the console
		f.clients = map[int]string{5: "192.0.2.5", 6: "192.0.2.6", 7: "192.0.2.7"}
	})
	h.awaitState(t, id, StateRunning)
	session.send(
		admin.ClientInfoEvent{ClientID: 5, Name: "amy", Hostname: "192.0.2.5"},
		admin.ClientInfoEvent{ClientID: 6, Name: "bob"},
		admin.ClientInfoEvent{ClientID: 8, Name: "local", Hostname: "127.0.0.1"},
	)
	h.await(t, id, "players", func(r RuntimeState) bool { return r.PlayerCount == 3 })

	bans, err := h.m.ListBans(ctx, id)
	if err != nil || !slices.Equal(bans, []string{"203.0.113.1", "203.0.113.2"}) {
		t.Errorf("list = %v, %v", bans, err)
	}
	f.take()

	address, err := h.m.BanPlayer(ctx, id, 5, `  say "bye" `)
	if err != nil || address != "192.0.2.5" {
		t.Fatalf("ban = %q, %v", address, err)
	}
	if got := f.take(); !slices.Equal(got, []string{`ban 5 "say \"bye\""`}) {
		t.Errorf("commands = %q", got)
	}
	want := []string{"203.0.113.1", "203.0.113.2", "192.0.2.5"}
	if got := h.bansFile(t, id); !slices.Equal(got, want) {
		t.Errorf("file = %v", got)
	}
	h.awaitBansEvent(t, id, want...)
	// Without a known address, it is the entry the ban added.
	if address, err = h.m.BanPlayer(ctx, id, 6, ""); err != nil || address != "192.0.2.6" {
		t.Errorf("ban = %q, %v", address, err)
	}
	if got := f.take(); !slices.Equal(got, []string{"ban 6"}) {
		t.Errorf("commands = %q", got)
	}

	for _, clientID := range []uint32{0, admin.ServerClientID} {
		if _, err := h.m.BanPlayer(ctx, id, clientID, ""); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("ban %d = %v", clientID, err)
		}
	}
	if _, err := h.m.BanPlayer(ctx, id, 99, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("ban unknown = %v", err)
	}
	if _, err := h.m.BanPlayer(ctx, id, 8, ""); !errors.Is(err, ErrConflict) {
		t.Errorf("ban the address of the manager = %v", err)
	}
	if _, err := h.m.BanPlayer(ctx, id, 7, `x\`); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("reason = %v", err)
	}
	f.take()

	// A ban of the manager typed on the console is listed, but not made
	// permanent.
	f.set(func(f *fakeModeration) { f.bans = append(f.bans, "127.0.0.1") })
	bans, err = h.m.BanIP(ctx, id, "198.51.100.7", "spam")
	want = []string{"203.0.113.1", "203.0.113.2", "192.0.2.5", "192.0.2.6", "198.51.100.7"}
	if err != nil || !slices.Contains(bans, "127.0.0.1") || !slices.Equal(h.bansFile(t, id), want) {
		t.Errorf("ban ip = %v, %v", bans, err)
	}
	if bans, err = h.m.Unban(ctx, id, "127.0.0.1"); err != nil || !slices.Equal(bans, want) {
		t.Errorf("unban loopback = %v, %v", bans, err)
	}
	if got := f.take(); !slices.Equal(got, []string{`ban 198.51.100.7 "spam"`, "unban 127.0.0.1"}) {
		t.Errorf("commands = %q", got)
	}

	// Lifted on the server and in the file.
	bans, err = h.m.Unban(ctx, id, "192.0.2.5")
	want = []string{"203.0.113.1", "203.0.113.2", "192.0.2.6", "198.51.100.7"}
	if err != nil || !slices.Equal(bans, want) || !slices.Equal(h.bansFile(t, id), want) || !slices.Equal(f.banned(), want) {
		t.Errorf("unban = %v, %v; server %v", bans, err, f.banned())
	}
	h.awaitBansEvent(t, id, want...)
	if _, err := h.m.Unban(ctx, id, "192.0.2.5"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unban twice = %v", err)
	}
	f.take()

	// An entry only the file has is unknown to the server, and a number would
	// be taken as a position in its list.
	f.set(func(f *fakeModeration) {
		f.bans = slices.DeleteFunc(f.bans, func(b string) bool { return b == "192.0.2.6" })
	})
	if _, err := h.m.Unban(ctx, id, "192.0.2.6"); err != nil {
		t.Errorf("unban file entry = %v", err)
	}
	if got := f.take(); !slices.Equal(got, []string{"unban 192.0.2.6"}) {
		t.Errorf("commands = %q", got)
	}
	private := filepath.Join(h.dir(id), ini.PrivateConfigName)
	file, err := ini.LoadFile(private)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.SetRawLines("bans", append(file.RawLines("bans"), "1")); err != nil {
		t.Fatal(err)
	}
	if err := file.WriteFile(private, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.Unban(ctx, id, "1"); err != nil {
		t.Errorf("unban number = %v", err)
	}
	if got := f.take(); len(got) != 0 {
		t.Errorf("a number was sent to the server: %q", got)
	}

	// An entry listed twice by the server is removed completely.
	f.set(func(f *fakeModeration) { f.bans = []string{"203.0.113.1", "203.0.113.1"} })
	if _, err := h.m.Unban(ctx, id, "203.0.113.1"); err != nil || len(f.banned()) != 0 {
		t.Errorf("unban duplicate = %v, %v", err, f.banned())
	}

	// A refused unban changes nothing.
	f.set(func(f *fakeModeration) {
		f.bans = []string{"203.0.113.2"}
		f.answers["unban"] = []string{"Invalid list index or IP not in ban-list."}
	})
	before := h.bansFile(t, id)
	if _, err := h.m.Unban(ctx, id, "203.0.113.2"); !errors.Is(err, ErrNotFound) || !slices.Equal(h.bansFile(t, id), before) {
		t.Errorf("refused unban = %v, %v", err, h.bansFile(t, id))
	}
	f.set(func(f *fakeModeration) { f.fail["ban"] = admin.ErrClosed })
	if _, err := h.m.BanIP(ctx, id, "198.51.100.9", ""); !errors.Is(err, ErrAdminUnavailable) || slices.Contains(h.bansFile(t, id), "198.51.100.9") {
		t.Errorf("ban without a session = %v", err)
	}
	h.awaitActivity(t, id,
		`root player.banned Banned amy (client #5): say "bye"`,
		"root player.banned Banned bob (client #6)",
		"root player.banned Banned 198.51.100.7: spam",
		"root player.unbanned Unbanned 192.0.2.5",
	)
}

func TestBansNeedTheAdminPortOfALiveProcess(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	h.net.refuse = -1
	ctx := context.Background()
	v := h.create(t, CreateRequest{}, "")
	h.start(t, v.ID)
	for _, err := range []error{
		errOf(h.m.BanIP(ctx, v.ID, "192.0.2.1", "")),
		errOf(h.m.Unban(ctx, v.ID, "192.0.2.1")),
		errOf(h.m.BanPlayer(ctx, v.ID, 5, "")),
		h.m.KickPlayer(ctx, v.ID, 5, ""),
		h.m.MovePlayer(ctx, v.ID, 5, 0),
		h.m.ResetCompany(ctx, v.ID, 0, false),
		h.m.ResetCompany(ctx, v.ID, 0, true),
		errOf(h.m.EvictCompanyPlayers(ctx, v.ID, 0)),
	} {
		if !errors.Is(err, ErrAdminUnavailable) && !errors.Is(err, ErrNotRunning) {
			t.Errorf("while starting = %v", err)
		}
	}
	if _, err := h.m.ListBans(ctx, v.ID); err != nil {
		t.Errorf("list while starting = %v", err)
	}
}

// companyGame starts a server with a company of two players (amy #5 and zed
// #9), one of cat #6, an empty one, an AI one, and bob #7 as a spectator.
func companyGame(t *testing.T) (h *harness, ctx context.Context, id string, f *fakeModeration) {
	t.Helper()
	h = newHarness(t, withActivity(t))
	ctx = WithActor(context.Background(), "root")
	id, session := h.startConnected(t)
	f = useModeration(session)
	session.send(
		admin.CompanyInfoEvent{CompanyID: 0, Name: "Acme"},
		admin.CompanyInfoEvent{CompanyID: 1, Name: "Beta"},
		admin.CompanyInfoEvent{CompanyID: 2, Name: "Robots", IsAI: true},
		admin.CompanyInfoEvent{CompanyID: 3, Name: "Empty"},
		admin.ClientInfoEvent{ClientID: admin.ServerClientID, Name: "Server", CompanyID: admin.CompanySpectator},
		admin.ClientInfoEvent{ClientID: 9, Name: "zed", CompanyID: 0},
		admin.ClientInfoEvent{ClientID: 5, Name: "amy", CompanyID: 0},
		admin.ClientInfoEvent{ClientID: 6, Name: "cat", CompanyID: 1},
		admin.ClientInfoEvent{ClientID: 7, Name: "bob", CompanyID: admin.CompanySpectator},
	)
	h.await(t, id, "players and companies", func(r RuntimeState) bool {
		return len(r.Companies) == 4 && slices.ContainsFunc(r.Players, func(p Player) bool { return p.Name == "bob" }) &&
			slices.ContainsFunc(r.Players, func(p Player) bool { return p.Name == "zed" })
	})
	return h, ctx, id, f
}

func TestEvictCompanyPlayers(t *testing.T) {
	t.Parallel()
	h, ctx, id, f := companyGame(t)
	commands := func(want ...string) {
		t.Helper()
		if got := f.take(); !slices.Equal(got, want) {
			t.Errorf("commands = %q, want %q", got, want)
		}
	}

	// Everybody of the company goes, by client ID, and nobody else.
	if moved, err := h.m.EvictCompanyPlayers(ctx, id, 0); err != nil || moved != 2 {
		t.Fatalf("evict = %d, %v", moved, err)
	}
	commands("move 5 255", "move 9 255")
	h.awaitActivity(t, id,
		"root player.moved Moved amy (client #5) to the spectators",
		"root player.moved Moved zed (client #9) to the spectators",
	)

	// Other companies are left alone.
	if moved, err := h.m.EvictCompanyPlayers(ctx, id, 1); err != nil || moved != 1 {
		t.Errorf("evict other = %d, %v", moved, err)
	}
	commands("move 6 255")

	// Nothing to do: no command at all.
	if moved, err := h.m.EvictCompanyPlayers(ctx, id, 3); err != nil || moved != 0 {
		t.Errorf("evict empty = %d, %v", moved, err)
	}
	commands()

	// An AI company is refused, an unknown or invalid one too.
	for company, want := range map[uint8]error{
		2: ErrConflict, 8: ErrNotFound, 14: ErrNotFound, 15: ErrInvalidInput, admin.CompanySpectator: ErrInvalidInput,
	} {
		if moved, err := h.m.EvictCompanyPlayers(ctx, id, company); !errors.Is(err, want) || moved != 0 {
			t.Errorf("evict %d = %d, %v, want %v", company, moved, err, want)
		}
	}
	commands()

	// Somebody who disconnected on the way does not stop the others.
	f.set(func(f *fakeModeration) {
		f.answers = map[string][]string{"move 5 ": {"Invalid client-id, check the command 'clients' for valid client-id's."}}
	})
	if moved, err := h.m.EvictCompanyPlayers(ctx, id, 0); err != nil || moved != 1 {
		t.Errorf("evict with a client gone = %d, %v", moved, err)
	}
	commands("move 5 255", "move 9 255")
	f.set(func(f *fakeModeration) {
		f.answers = map[string][]string{"move 5 ": {"Client not found."}}
	})
	if moved, err := h.m.EvictCompanyPlayers(ctx, id, 0); err != nil || moved != 1 {
		t.Errorf("evict with a client not found = %d, %v", moved, err)
	}
	f.set(func(f *fakeModeration) {
		f.answers = map[string][]string{"move 5 ": {"You cannot move someone to where they already are!"}}
	})
	if moved, err := h.m.EvictCompanyPlayers(ctx, id, 0); err != nil || moved != 1 {
		t.Errorf("evict with a client already moved = %d, %v", moved, err)
	}
	f.take()

	// Any other refusal stops it, telling how far it got.
	f.set(func(f *fakeModeration) {
		f.answers = map[string][]string{"move 9 ": {"You cannot move clients to AI companies."}}
	})
	if moved, err := h.m.EvictCompanyPlayers(ctx, id, 0); !errors.Is(err, ErrConflict) || moved != 1 {
		t.Errorf("evict refused = %d, %v", moved, err)
	}
	f.set(func(f *fakeModeration) { f.answers = nil; f.fail["move 5 "] = admin.ErrClosed })
	if moved, err := h.m.EvictCompanyPlayers(ctx, id, 0); !errors.Is(err, ErrAdminUnavailable) || moved != 0 {
		t.Errorf("evict without a session = %d, %v", moved, err)
	}
	f.take()

	// Only the moves that happened are in the log: amy, zed and cat at first, then
	// zed (amy had gone), zed (amy not found), zed (amy already moved) and amy
	// (zed refused).
	eventually(t, "7 moves in the log", func() bool {
		var moves int
		for _, line := range h.activity(t, id) {
			if strings.Contains(line, "player.moved") {
				moves++
			}
		}
		return moves == 7
	})
}

func TestResetCompanyForce(t *testing.T) {
	t.Parallel()
	h, ctx, id, f := companyGame(t)
	reset := func(company uint8, force bool, want ...string) {
		t.Helper()
		f.take()
		if err := h.m.ResetCompany(ctx, id, company, force); err != nil {
			t.Fatalf("reset %d force=%v: %v", company, force, err)
		}
		if got := f.take(); !slices.Equal(got, want) {
			t.Errorf("reset %d force=%v sent %q, want %q", company, force, got, want)
		}
	}

	// Without force, nothing changes: OpenTTD gets only the reset.
	reset(0, false, "reset_company 1")
	// With force the players leave first.
	reset(0, true, "move 5 255", "move 9 255", "reset_company 1")
	reset(1, true, "move 6 255", "reset_company 2")
	// Nobody to move, an AI company or an unknown one: the reset alone.
	reset(3, true, "reset_company 4")
	reset(2, true, "reset_company 3")
	reset(9, true, "reset_company 10")
	h.awaitActivity(t, id,
		"root player.moved Moved amy (client #5) to the spectators",
		"root player.moved Moved zed (client #9) to the spectators",
		"root player.moved Moved cat (client #6) to the spectators",
		"root company.reset Reset Company #1 (Acme)",
		"root company.reset Reset Company #2 (Beta)",
	)

	// A player who left meanwhile does not stop the reset.
	f.set(func(f *fakeModeration) {
		f.answers = map[string][]string{"move 5 ": {"Invalid client-id, check the command 'clients' for valid client-id's."}}
	})
	reset(0, true, "move 5 255", "move 9 255", "reset_company 1")

	// But a move that fails does: the company is left alone.
	f.set(func(f *fakeModeration) {
		f.answers = map[string][]string{"move 5 ": {"You cannot move clients to AI companies."}}
	})
	f.take()
	if err := h.m.ResetCompany(ctx, id, 0, true); !errors.Is(err, ErrConflict) {
		t.Errorf("reset with a refused move = %v", err)
	}
	if got := f.take(); !slices.Equal(got, []string{"move 5 255"}) {
		t.Errorf("commands = %q", got)
	}

	// OpenTTD still has the last word without force, and with it.
	f.set(func(f *fakeModeration) {
		f.answers = map[string][]string{"reset_company": {"Cannot remove company: a client is connected to that company."}}
	})
	for _, force := range []bool{false, true} {
		if err := h.m.ResetCompany(ctx, id, 1, force); !errors.Is(err, ErrConflict) {
			t.Errorf("reset force=%v = %v", force, err)
		}
	}
}

func TestKickMoveAndReset(t *testing.T) {
	t.Parallel()
	h := newHarness(t, withActivity(t))
	ctx := WithActor(context.Background(), "root")
	id, session := h.startConnected(t)
	f := useModeration(session)
	f.set(func(f *fakeModeration) { f.clients = map[int]string{5: "192.0.2.5", 6: "192.0.2.6"} })
	session.send(
		admin.CompanyInfoEvent{CompanyID: 0, Name: "Acme"},
		admin.ClientInfoEvent{ClientID: 5, Name: "amy", CompanyID: 0},
	)
	h.await(t, id, "player", func(r RuntimeState) bool { return r.PlayerCount == 1 })

	if err := h.m.KickPlayer(ctx, id, 5, ""); err != nil {
		t.Fatal(err)
	}
	if err := h.m.KickPlayer(ctx, id, 6, ` be "nice" \o/ `); err != nil {
		t.Fatal(err)
	}
	if got, want := f.take(), []string{"kick 5", `kick 6 "be \"nice\" \o/"`}; !slices.Equal(got, want) {
		t.Errorf("commands = %q", got)
	}
	if err := h.m.KickPlayer(ctx, id, 5, ""); !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "Invalid client-id.") {
		t.Errorf("kick unknown = %v", err)
	}

	// The admin port counts companies from zero, the console from one; only the
	// spectators are 255 on both.
	for company, want := range map[uint8]string{0: "move 5 1", 14: "move 5 15", 255: "move 5 255"} {
		f.take()
		if err := h.m.MovePlayer(ctx, id, 5, company); err != nil {
			t.Fatalf("move to %d: %v", company, err)
		}
		if got := f.take(); !slices.Equal(got, []string{want}) {
			t.Errorf("move to %d sent %q", company, got)
		}
	}
	for company, want := range map[uint8]string{0: "reset_company 1", 14: "reset_company 15"} {
		f.take()
		if err := h.m.ResetCompany(ctx, id, company, false); err != nil {
			t.Fatalf("reset %d: %v", company, err)
		}
		if got := f.take(); !slices.Equal(got, []string{want}) {
			t.Errorf("reset %d sent %q", company, got)
		}
	}

	f.take()
	for _, err := range []error{
		h.m.KickPlayer(ctx, id, 0, ""),
		h.m.KickPlayer(ctx, id, admin.ServerClientID, ""),
		h.m.KickPlayer(ctx, id, 5, `\`),
		h.m.MovePlayer(ctx, id, 0, 0),
		h.m.MovePlayer(ctx, id, admin.ServerClientID, 0),
		h.m.MovePlayer(ctx, id, 5, 15),
		h.m.MovePlayer(ctx, id, 5, admin.CompanyJoining),
		h.m.ResetCompany(ctx, id, 15, false),
		h.m.ResetCompany(ctx, id, 15, true),
		h.m.ResetCompany(ctx, id, admin.CompanySpectator, false),
		errOf(h.m.EvictCompanyPlayers(ctx, id, 15)),
		errOf(h.m.EvictCompanyPlayers(ctx, id, admin.CompanySpectator)),
	} {
		if !errors.Is(err, ErrInvalidInput) {
			t.Errorf("err = %v, want ErrInvalidInput", err)
		}
	}
	if got := f.history(); len(got) != 0 {
		t.Errorf("invalid requests were sent: %q", got)
	}

	for _, refusal := range []struct {
		command, output string
		want            error
		run             func() error
	}{
		{"kick", "Invalid client ID.", ErrNotFound, func() error { return h.m.KickPlayer(ctx, id, 5, "") }},
		{"ban", "Invalid client ID.", ErrNotFound, func() error { _, err := h.m.BanPlayer(ctx, id, 5, ""); return err }},
		{"kick", "You can not kick yourself!", ErrConflict, func() error { return h.m.KickPlayer(ctx, id, 5, "") }},
		{"move", "Invalid client-id, check the command 'clients' for valid client-id's.", ErrNotFound, func() error { return h.m.MovePlayer(ctx, id, 5, 0) }},
		{"move", "Company does not exist. Company-id must be between 1 and 15.", ErrNotFound, func() error { return h.m.MovePlayer(ctx, id, 5, 3) }},
		{"move", "You cannot move someone to where they already are!", ErrConflict, func() error { return h.m.MovePlayer(ctx, id, 5, 0) }},
		{"move", "You cannot move clients to AI companies.", ErrConflict, func() error { return h.m.MovePlayer(ctx, id, 5, 0) }},
		{"reset_company", "Cannot remove company: a client is connected to that company.", ErrConflict, func() error { return h.m.ResetCompany(ctx, id, 0, false) }},
		{"reset_company", "Company is owned by an AI.", ErrConflict, func() error { return h.m.ResetCompany(ctx, id, 0, false) }},
		{"reset_company", "Company does not exist. company-id must be between 1 and 15.", ErrNotFound, func() error { return h.m.ResetCompany(ctx, id, 9, false) }},
		{"reset_company", "Company does not exist. company-id must be between 1 and 15.", ErrNotFound, func() error { return h.m.ResetCompany(ctx, id, 9, true) }},
	} {
		f.set(func(f *fakeModeration) { f.answers = map[string][]string{refusal.command: {refusal.output}} })
		if err := refusal.run(); !errors.Is(err, refusal.want) || !strings.Contains(err.Error(), refusal.output) {
			t.Errorf("%s: %v, want %v", refusal.output, err, refusal.want)
		}
	}

	h.awaitActivity(t, id,
		"root player.kicked Kicked amy (client #5)",
		`root player.kicked Kicked client #6: be "nice" \o/`,
		"root player.moved Moved amy (client #5) to Company #1 (Acme)",
		"root player.moved Moved amy (client #5) to the spectators",
		"root company.reset Reset Company #1 (Acme)",
		"root company.reset Reset Company #15",
	)
	var refused int
	for _, line := range h.activity(t, id) {
		if strings.Contains(line, "player.moved") || strings.Contains(line, "company.reset") || strings.Contains(line, "player.kicked") {
			refused++
		}
	}
	if refused != 7 { // 2 kicks, 3 moves, 2 resets: no refused command
		t.Errorf("%d moderation entries", refused)
	}
}
