package stats

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"openttd-server-manager/internal/db"
	"openttd-server-manager/internal/openttd/admin"
)

const (
	day0   uint32 = 712223 // 1950-01-01
	server        = "srv_a"
)

var testGame = Game{Seed: 0xffffffff, StartDay: day0, MapWidth: 256, MapHeight: 512, Landscape: "arctic"}

// fixture is a recorder whose clock only moves when told, and which only writes
// when something is read.
type fixture struct {
	*Recorder
	t       *testing.T
	conn    *sql.DB
	clock   time.Time
	updates []EconomyUpdate
	changes int // of the commands
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	conn, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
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
	for n, id := range []string{server, "srv_b"} {
		if _, err := conn.Exec(`INSERT INTO servers (id, name, game_port, admin_port, created_at, updated_at)
			VALUES (?, ?, ?, ?, '', '')`, id, id, 1+n, 100+n); err != nil {
			t.Fatal(err)
		}
	}
	f := &fixture{t: t, conn: conn, clock: time.Date(2026, 12, 22, 12, 0, 30, 0, time.UTC)}
	f.restart()
	return f
}

// restart replaces the recorder, as a restart of the manager does.
func (f *fixture) restart() {
	f.t.Helper()
	if f.Recorder != nil {
		if err := f.Close(context.Background()); err != nil {
			f.t.Fatal(err)
		}
	}
	r, err := NewRecorder(f.conn, Options{
		FlushInterval: time.Hour, Logger: slog.New(slog.DiscardHandler),
		OnEconomy:  func(_ string, u EconomyUpdate) { f.updates = append(f.updates, u) },
		OnCommands: func(string) { f.changes++ },
	})
	if err != nil {
		f.t.Fatal(err)
	}
	r.now = func() time.Time { return f.clock }
	f.Recorder = r
	f.t.Cleanup(func() {
		if err := r.Close(context.Background()); err != nil {
			f.t.Error(err)
		}
	})
}

func (f *fixture) economy(gameID int64) Economy {
	f.t.Helper()
	e, err := f.Economy(context.Background(), server, gameID)
	if err != nil {
		f.t.Fatal(err)
	}
	if e.Games == nil || e.Snapshots == nil {
		f.t.Fatalf("nil slices: %+v", e)
	}
	return e
}

// month records the economy of company 0 on a day.
func (f *fixture) month(day uint32, money int64) {
	f.RecordEconomy(server, day, false, company(0, money))
}

func company(id uint8, money int64) Company {
	return Company{ID: id, Name: fmt.Sprintf("C%d", id), Colour: id, InauguratedYear: 1950, Money: money}
}

// money returns that of the first company of each snapshot.
func money(e Economy) []int64 {
	all := []int64{}
	for _, s := range e.Snapshots {
		all = append(all, s.Companies[0].Money)
	}
	return all
}

func (f *fixture) wantMoney(e Economy, want ...int64) {
	f.t.Helper()
	if got := money(e); !slices.Equal(got, want) {
		f.t.Errorf("money = %v, want %v", got, want)
	}
}

func TestSnapshots(t *testing.T) {
	f := newFixture(t)
	f.month(day0, 1) // before any game is known
	if e := f.economy(0); e.GameID != 0 || len(e.Games) != 0 || len(e.Snapshots) != 0 {
		t.Fatalf("nothing recorded: %+v", e)
	}

	f.OpenGame(server, testGame, day0+31)
	if e := f.economy(0); e.GameID != 0 || len(e.Games) != 0 {
		t.Errorf("a game without companies: %+v", e)
	}
	c := company(3, -5)
	c.Loan, c.Income, c.Value, c.Performance, c.Cargo = 1, 2, 1<<40, 1000, 65535
	f.RecordEconomy(server, day0+31, false, c)
	f.month(day0+31, 7)
	c.Vehicles = admin.VehicleCounts{Trains: 1, Trucks: 2, Buses: 3, Planes: 4, Ships: 5}
	c.Stations = admin.VehicleCounts{Trains: 6, Trucks: 7, Buses: 8, Planes: 9, Ships: 10}
	c.Name = "Renamed"
	f.RefreshCompany(server, day0+31, c)
	f.RefreshCompany(server, day0+31, company(9, 1)) // unknown
	f.RefreshCompany(server, day0+32, company(0, 8)) // no snapshot of that day

	e := f.economy(0)
	if len(e.Snapshots) != 1 || e.GameID == 0 {
		t.Fatalf("economy = %+v", e)
	}
	s := e.Snapshots[0]
	if s.GameDate != "1950-02-01" || !s.RecordedAt.Equal(f.clock) || len(s.Companies) != 2 || s.Companies[0].Money != 7 {
		t.Errorf("snapshot = %+v", s)
	}
	want := EconomyPoint{
		LifeID: s.Companies[1].LifeID, CompanyID: 3, Name: "Renamed", Colour: 3, Money: -5, Loan: 1, Income: 2,
		Value: 1 << 40, Performance: 1000, Cargo: 65535, Vehicles: c.Vehicles, Stations: c.Stations,
	}
	if s.Companies[1] != want {
		t.Errorf("point = %+v, want %+v", s.Companies[1], want)
	}
	wantGame := GameInfo{
		ID: e.GameID, FirstDate: "1950-02-01", LastDate: "1950-02-01",
		Landscape: "arctic", MapWidth: 256, MapHeight: 512, UpdatedAt: e.Games[0].UpdatedAt,
	}
	if len(e.Games) != 1 || e.Games[0] != wantGame {
		t.Errorf("games = %+v", e.Games)
	}

	// The next month is announced on its own.
	f.updates = nil
	f.month(day0+59, 9)
	f.wantMoney(f.economy(0), 7, 9)
	if len(f.updates) != 1 || f.updates[0].Reset || f.updates[0].GameID != e.GameID || len(f.updates[0].Snapshots) != 1 {
		t.Errorf("updates = %+v", f.updates)
	}

	if _, err := f.Economy(context.Background(), "srv_b", e.GameID); !errors.Is(err, ErrNotFound) {
		t.Errorf("game of another server = %v", err)
	}
	f.Forget(server)
	if _, err := f.conn.Exec(`DELETE FROM servers WHERE id = ?`, server); err != nil {
		t.Fatal(err)
	}
	if e := f.economy(0); len(e.Games) != 0 {
		t.Errorf("deleted server = %+v", e)
	}
}

func TestStandingCalendar(t *testing.T) {
	f := newFixture(t)
	f.OpenGame(server, testGame, day0)
	record := func(c Company) { f.RecordEconomy(server, day0, true, c) }
	record(company(0, 1))
	record(company(1, 2)) // the same burst
	record(company(0, 3)) // a reconnect poll right away
	f.wantMoney(f.economy(0), 3)
	f.clock = f.clock.Add(time.Minute)
	refreshed := company(0, 3)
	refreshed.Vehicles.Trains = 4
	f.RefreshCompany(server, day0, refreshed) // never appends
	if e := f.economy(0); len(e.Snapshots) != 1 || e.Snapshots[0].Companies[0].Vehicles.Trains != 4 {
		t.Errorf("refresh = %+v", e.Snapshots)
	}
	record(company(0, 4)) // the next month
	record(company(1, 5)) // which it shares
	e := f.economy(0)
	f.wantMoney(e, 3, 4)
	if len(e.Snapshots[1].Companies) != 2 {
		t.Errorf("snapshots = %+v", e.Snapshots)
	}

	// A new company may report first: it was not there a minute ago.
	f.clock = f.clock.Add(time.Minute)
	record(company(2, 6))
	record(company(0, 7))
	record(company(1, 8))
	e = f.economy(0)
	if len(e.Snapshots) != 3 || len(e.Snapshots[1].Companies) != 2 || len(e.Snapshots[2].Companies) != 3 {
		t.Errorf("snapshots = %+v", e.Snapshots)
	}

	// With a calendar that moves there is one per date, whenever that is told.
	g := newFixture(t)
	g.OpenGame(server, testGame, day0)
	g.month(day0, 1)
	g.clock = g.clock.Add(time.Hour)
	g.month(day0, 2)
	g.wantMoney(g.economy(0), 2)
}

func TestCompanyLives(t *testing.T) {
	f := newFixture(t)
	f.OpenGame(server, testGame, day0)
	// Described only after its first report.
	f.RecordEconomy(server, day0, false, Company{Money: 1})
	f.RefreshCompany(server, day0, company(0, 1))
	f.RecordEconomy(server, day0+31, false, Company{Money: 2}) // must not blank it
	f.EndCompany(server, day0+40, 0)
	f.EndCompany(server, day0+40, 0)
	f.month(day0+59, 3)
	later := company(0, 4)
	later.InauguratedYear = 1951 // replaced without a word
	f.RecordEconomy(server, day0+90, false, later)

	e := f.economy(0)
	f.wantMoney(e, 1, 2, 3, 4)
	var lives []int64
	for _, s := range e.Snapshots {
		if s.Companies[0].Name != "C0" {
			t.Errorf("name = %q", s.Companies[0].Name)
		}
		lives = append(lives, s.Companies[0].LifeID)
	}
	if lives[0] != lives[1] || lives[1] == lives[2] || lives[2] == lives[3] {
		t.Errorf("lives = %v", lives)
	}
}

func TestRestartContinuesGame(t *testing.T) {
	f := newFixture(t)
	f.OpenGame(server, testGame, day0)
	f.month(day0, 1)
	f.month(day0+31, 2)
	before := f.economy(0)

	f.restart()
	if e := f.economy(0); e.GameID != before.GameID || len(e.Snapshots) != 2 {
		t.Fatalf("after a restart = %+v", e)
	}
	// The poll of the new session repeats the day.
	f.updates = nil
	f.OpenGame(server, testGame, day0+31)
	f.month(day0+31, 3)
	f.month(day0+59, 4)
	e := f.economy(0)
	f.wantMoney(e, 1, 3, 4)
	if e.GameID != before.GameID || e.Snapshots[2].Companies[0].LifeID != before.Snapshots[0].Companies[0].LifeID {
		t.Errorf("not continued: %+v", e)
	}

	// Another map is another game, the old one stays.
	other := testGame
	other.Seed = 1
	f.clock = f.clock.Add(time.Minute)
	f.OpenGame(server, other, day0)
	if e := f.economy(0); e.GameID != 0 || len(e.Snapshots) != 0 || len(e.Games) != 1 {
		t.Errorf("new game = %+v", e)
	}
	f.month(day0, 5)
	f.wantMoney(f.economy(0), 5)
	f.wantMoney(f.economy(before.GameID), 1, 3, 4)
	if games := f.economy(0).Games; len(games) != 2 || games[1].ID != before.GameID {
		t.Errorf("games = %+v", games)
	}
}

func TestRewind(t *testing.T) {
	f := newFixture(t)
	f.OpenGame(server, testGame, day0)
	f.month(day0, 1)
	f.month(day0+31, 2)
	f.EndCompany(server, day0+40, 0)
	f.RecordEconomy(server, day0+59, false, company(1, 3))
	before := f.economy(0)

	// An autosave from before the company was removed.
	f.updates = nil
	f.OpenGame(server, testGame, day0+35)
	e := f.economy(0)
	f.wantMoney(e, 1, 2)
	if e.GameID != before.GameID || len(f.updates) != 1 || !f.updates[0].Reset {
		t.Errorf("economy = %+v, updates = %+v", e, f.updates)
	}
	f.month(day0+59, 4)
	e = f.economy(0)
	f.wantMoney(e, 1, 2, 4)
	if e.Snapshots[2].Companies[0].LifeID != before.Snapshots[0].Companies[0].LifeID {
		t.Error("the company did not come back to life")
	}
}

func TestRewindFarBranches(t *testing.T) {
	f := newFixture(t)
	f.OpenGame(server, testGame, day0)
	f.month(day0, 1)
	f.EndCompany(server, day0+10, 0)
	f.month(day0+31, 2)
	f.month(day0+3650, 3)
	f.EndCompany(server, day0+3651, 0)
	original := f.economy(0)

	f.clock = f.clock.Add(time.Minute)
	f.OpenGame(server, testGame, day0+40)
	f.month(day0+59, 4)
	branch := f.economy(0)
	f.wantMoney(branch, 1, 2, 4)
	f.wantMoney(f.economy(original.GameID), 1, 2, 3)
	if branch.GameID == original.GameID || len(branch.Games) != 2 {
		t.Errorf("branch = %+v", branch)
	}
	a, b, c := branch.Snapshots[0].Companies[0], branch.Snapshots[1].Companies[0], branch.Snapshots[2].Companies[0]
	if a.LifeID == b.LifeID || b.LifeID != c.LifeID || a.LifeID == original.Snapshots[0].Companies[0].LifeID {
		t.Errorf("lives = %d, %d, %d", a.LifeID, b.LifeID, c.LifeID)
	}

	// Restarting the branch stays on it, a late savegame leads back.
	f.restart()
	f.OpenGame(server, testGame, day0+60)
	if e := f.economy(0); e.GameID != branch.GameID {
		t.Errorf("restart leads to game %d", e.GameID)
	}
	f.OpenGame(server, testGame, day0+3660)
	if e := f.economy(0); e.GameID != original.GameID || len(e.Snapshots) != 3 {
		t.Errorf("late savegame leads to %+v", e)
	}
	// Generating the same map again starts over.
	f.OpenGame(server, testGame, day0)
	f.month(day0+1, 9)
	if e := f.economy(0); e.GameID == original.GameID {
		t.Errorf("same map again = %+v", e)
	}
	f.wantMoney(f.economy(original.GameID), 1, 2, 3)
}

// A branch reads the game it leaves, which may be the next one to go.
func TestBranchOfOldestGame(t *testing.T) {
	f := newFixture(t)
	f.OpenGame(server, testGame, day0)
	f.month(day0, 1)
	f.month(day0+3650, 2)
	oldest := f.economy(0).GameID
	for n := range maxGames - 1 {
		game := testGame
		game.Seed = uint32(n)
		f.clock = f.clock.Add(time.Minute)
		f.OpenGame(server, game, day0)
		f.month(day0, 9)
		f.economy(0)
	}

	f.clock = f.clock.Add(time.Minute)
	f.OpenGame(server, testGame, day0+10)
	f.month(day0+31, 3)
	e := f.economy(0)
	f.wantMoney(e, 1, 3)
	if len(e.Games) != maxGames || e.GameID == oldest {
		t.Errorf("%d games, current %d", len(e.Games), e.GameID)
	}

	// Without anything to copy there is no game to make room for.
	f.OpenGame(server, testGame, day0+3650)
	f.month(day0+3650, 4)
	f.economy(0)
	games := len(f.economy(0).Games)
	early := testGame
	early.Seed = 0
	f.OpenGame(server, early, day0+3650)
	f.month(day0+3650, 5)
	f.economy(0)
	f.OpenGame(server, early, day0-3650)
	if e := f.economy(0); len(e.Games) != games {
		t.Errorf("%d games, want %d", len(e.Games), games)
	}
}

// A reconnect opens the same game again, maybe before the last report is written.
func TestReopenWithinOneBatch(t *testing.T) {
	f := newFixture(t)
	f.OpenGame(server, testGame, day0)
	f.month(day0, 1)
	f.economy(0)
	f.updates = nil
	f.month(day0+31, 2)
	f.OpenGame(server, testGame, day0+31)
	f.month(day0+59, 3)
	e := f.economy(0)
	if len(f.updates) != 1 || f.updates[0].Reset || len(f.updates[0].Snapshots) != 2 || f.updates[0].GameID != e.GameID {
		t.Errorf("updates = %+v", f.updates)
	}
}

// A batch may hold the end of one game and the beginning of another.
func TestGamesWithinOneBatch(t *testing.T) {
	f := newFixture(t)
	f.OpenGame(server, testGame, day0)
	f.month(day0, 1)
	f.month(day0+31, 2)
	f.OpenGame(server, testGame, day0+5) // reloaded at once
	f.month(day0+31, 3)
	f.wantMoney(f.economy(0), 1, 3)
}

func TestHistoryIsBounded(t *testing.T) {
	f := newFixture(t)
	f.OpenGame(server, testGame, day0)
	const months = maxSnapshots*2 + 50
	for n := range months {
		f.month(day0+uint32(n)*31, int64(n))
		if n%100 == 0 {
			f.economy(0)
		}
	}
	got := money(f.economy(0))
	if len(got) > maxSnapshots || len(got) < maxSnapshots/2 {
		t.Errorf("%d snapshots", len(got))
	}
	if got[0] != 0 || got[len(got)-1] != months-1 || !slices.IsSorted(got) {
		t.Errorf("history from %d to %d", got[0], got[len(got)-1])
	}
	if recent := got[len(got)-maxSnapshots/2:]; recent[0] != months-maxSnapshots/2 {
		t.Errorf("the recent half starts with %d", recent[0])
	}

	for n := range maxGames + 5 {
		game := testGame
		game.Seed = uint32(n)
		f.clock = f.clock.Add(time.Minute)
		f.OpenGame(server, game, day0)
		f.month(day0, 1)
	}
	if e := f.economy(0); len(e.Games) != maxGames || e.Games[0].ID != e.GameID {
		t.Errorf("%d games, current %d", len(e.Games), e.GameID)
	}
	var orphans int
	if err := f.conn.QueryRow(`SELECT COUNT(*) FROM stats_economy WHERE snapshot_id NOT IN (SELECT id FROM stats_snapshots)`).Scan(&orphans); err != nil || orphans != 0 {
		t.Errorf("%d orphans, %v", orphans, err)
	}
}

func TestFailedWriteIsRepeated(t *testing.T) {
	f := newFixture(t)
	f.OpenGame(server, testGame, day0)
	f.month(day0, 1)
	f.economy(0)

	f.month(day0+31, 2)
	f.RecordCommand(server, Actor{Player: "amy"}, "CmdBuildRoad")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := f.Flush(cancelled, server); !errors.Is(err, context.Canceled) {
		t.Fatalf("flush = %v", err)
	}
	f.month(day0+59, 3)
	f.RecordCommand(server, Actor{Player: "amy"}, "CmdBuildRoad")
	f.wantMoney(f.economy(0), 1, 2, 3)
	if a := f.activity(RangeHour); len(a.Players) != 1 || a.Players[0].Actions != 2 {
		t.Errorf("activity = %+v", a)
	}

	// Closing writes the rest, and nothing is taken afterwards.
	f.month(day0+90, 4)
	if err := f.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.month(day0+120, 5)
	f.wantMoney(f.economy(0), 1, 2, 3, 4)
}

func TestPendingIsBounded(t *testing.T) {
	f := newFixture(t)
	f.OpenGame(server, testGame, day0)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for range 3 {
		for n := range maxPending {
			f.month(day0+uint32(n), 1)
			f.RecordCommand(server, Actor{Player: fmt.Sprint("p", n)}, "CmdBuildRoad")
		}
		f.EndCompany(server, day0, 9)
		if err := f.Flush(cancelled, server); err == nil {
			t.Fatal("the write did not fail")
		}
		f.clock = f.clock.Add(time.Minute)
	}
	b := f.pending[server]
	if ends := len(b.ops) - maxPending; ends < 0 || ends > 3 || len(b.commands) != maxPendingCommands {
		t.Errorf("%d operations and %d commands wait", len(b.ops), len(b.commands))
	}
	f.Forget(server)
	if e := f.economy(0); len(e.Games) != 0 || len(f.activity("").Players) != 0 {
		t.Errorf("written after all: %+v", e)
	}
}

func TestConcurrentUse(t *testing.T) {
	f := newFixture(t)
	r, err := NewRecorder(f.conn, Options{FlushInterval: time.Millisecond, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	const rounds = 60
	ctx := context.Background()
	var wg sync.WaitGroup
	for _, id := range []string{server, "srv_b"} {
		wg.Go(func() {
			r.OpenGame(id, testGame, day0)
			for n := range uint32(rounds) {
				r.RecordEconomy(id, day0+n, false, company(0, int64(n)))
				r.RecordCommand(id, Actor{Player: "amy"}, "CmdBuildRoad")
				if n%20 == 10 {
					r.OpenGame(id, testGame, day0+n)
				}
				time.Sleep(time.Millisecond)
			}
		})
		wg.Go(func() {
			for range rounds {
				if _, err := r.Economy(ctx, id, 0); err != nil {
					t.Error(err)
				}
				if _, err := r.Activity(ctx, id, RangeHour); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Go(func() {
		for range rounds {
			r.Forget("srv_c")
			if err := r.Flush(ctx, server); err != nil {
				t.Error(err)
			}
		}
	})
	wg.Wait()
	if err := r.Close(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{server, "srv_b"} {
		e, err := r.Economy(ctx, id, 0)
		if err != nil || len(e.Snapshots) != rounds {
			t.Errorf("%s: %d snapshots, %v", id, len(e.Snapshots), err)
		}
		a, err := r.Activity(ctx, id, RangeHour)
		if err != nil || len(a.Players) != 1 || a.Players[0].Actions != rounds {
			t.Errorf("%s: activity %+v, %v", id, a, err)
		}
	}
}

func TestWritesOnItsOwn(t *testing.T) {
	f := newFixture(t)
	written := make(chan EconomyUpdate, 1)
	r, err := NewRecorder(f.conn, Options{
		FlushInterval: time.Millisecond, Logger: slog.New(slog.DiscardHandler),
		OnEconomy: func(_ string, u EconomyUpdate) {
			if len(u.Snapshots) > 0 || u.GameID != 0 {
				select {
				case written <- u:
				default:
				}
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	r.OpenGame(server, testGame, day0)
	r.RecordEconomy(server, day0, false, company(0, 1))
	select {
	case <-written:
	case <-time.After(10 * time.Second):
		t.Error("nothing was written")
	}
	if err := r.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := NewRecorder(nil, Options{}); err == nil {
		t.Error("a nil database was accepted")
	}
}

func (f *fixture) activity(period Range) Activity {
	f.t.Helper()
	a, err := f.Activity(context.Background(), server, period)
	if err != nil {
		f.t.Fatal(err)
	}
	if a.Players == nil || a.Buckets == nil {
		f.t.Fatalf("nil slices: %+v", a)
	}
	return a
}

func TestActivity(t *testing.T) {
	f := newFixture(t)
	if a := f.activity(""); a.Range != RangeDay || len(a.Players) != 0 {
		t.Errorf("empty activity = %+v", a)
	}
	amy, bob := Actor{"amy", 0, "Amy Ltd", 3}, Actor{"bob", 1, "", -1}
	give := func(actor Actor, count int, command string) {
		for range count {
			f.RecordCommand(server, actor, command)
		}
	}
	start := f.clock
	f.clock = start.Add(-29 * 24 * time.Hour)
	give(amy, 1, "CmdBuildRoad")
	f.clock = start.Add(-30 * time.Minute)
	give(amy, 5, "CmdBuildRailroadTrack")
	f.activity("") // written in two parts
	give(amy, 2, "CmdBuildRailroadTrack")
	give(amy, 3, "CmdInsertOrder")
	f.clock = start
	amy.CompanyID, amy.Company, amy.Colour = 4, "Amy Two", 9
	give(amy, 2, "CmdLandscapeClear")
	give(bob, 4, "CmdBuildVehicle")
	give(bob, 9, "CmdClearOrderBackup") // sent by the client on its own
	give(Actor{}, 1, "CmdBuildRoad")
	f.RecordCommand("srv_b", bob, "CmdBuildRoad")

	a := f.activity(RangeHour)
	if a.BucketMinutes != 1 || a.BucketCount != 60 || !a.From.Equal(start.Truncate(time.Minute).Add(-59*time.Minute)) {
		t.Errorf("range = %+v", a)
	}
	if len(a.Players) != 2 {
		t.Fatalf("players = %+v", a.Players)
	}
	p := a.Players[0]
	if p.Player != "amy" || p.Actions != 12 || p.ActiveMinutes != 2 || p.Peak != 10 || p.CompanyID != 4 ||
		p.Company != "Amy Two" || p.Colour != 9 || !p.LastAt.Equal(start.Truncate(time.Minute)) ||
		!maps.Equal(p.Categories, map[Category]int{CategoryBuild: 7, CategoryOrders: 3, CategoryDemolish: 2}) {
		t.Errorf("amy = %+v", p)
	}
	if p := a.Players[1]; p.Player != "bob" || p.Actions != 4 || p.Colour != -1 {
		t.Errorf("bob = %+v", p)
	}
	if len(a.Buckets) != 3 || a.Buckets[0].Index != 29 || a.Buckets[1].Index != 59 || a.Buckets[2].Player != "bob" ||
		!maps.Equal(a.Buckets[0].Categories, map[Category]int{CategoryBuild: 7, CategoryOrders: 3}) {
		t.Errorf("buckets = %+v", a.Buckets)
	}
	for period, want := range map[Range]int{RangeDay: 12, RangeWeek: 12, RangeMonth: 13} {
		a := f.activity(period)
		if a.Players[0].Actions != want {
			t.Errorf("%s: %+v", period, a.Players[0])
		}
		if last := a.Buckets[len(a.Buckets)-1]; last.Index != a.BucketCount-1 {
			t.Errorf("%s: last bucket %d of %d", period, last.Index, a.BucketCount)
		}
	}
	if _, err := f.Activity(context.Background(), server, "2y"); err == nil {
		t.Error("an unknown range was accepted")
	}
	if f.changes == 0 {
		t.Error("changes were not announced")
	}

	f.clock = start.Add(2 * 24 * time.Hour)
	if err := f.pruneIfDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	var oldest int64
	if err := f.conn.QueryRow(`SELECT MIN(minute) FROM stats_commands`).Scan(&oldest); err != nil || oldest != start.Unix()/60-30 {
		t.Errorf("oldest = %d, %v", oldest, err)
	}
}

func TestCategorize(t *testing.T) {
	for category, commands := range map[Category][]string{
		CategoryBuild: {"CmdBuildRailroadTrack", "CmdBuildSingleSignal", "CmdBuildTrainDepot", "CmdBuildRoadDepot",
			"CmdBuildShipDepot", "CmdBuildAirport", "CmdConvertRail", "CmdBuildIndustry", "CmdFoundTown", "CmdBuildObject",
			"CmdProgramSignalTraceRestrict", "CmdAddVehicleTraceRestrictSlot"},
		CategoryVehicles: {"CmdBuildVehicle", "CmdCloneVehicle", "CmdMoveRailVehicle", "CmdDepotSellAllVehicles",
			"CmdAutoreplaceVehicle", "CmdSetAutoReplace", "CmdRemoveAllVehiclesGroup", "CmdTurnRoadVeh",
			"CmdReverseTrainDirection", "CmdChangeServiceInt", "CmdDeleteGroup"},
		CategoryOrders:    {"CmdInsertOrder", "CmdOrderRefit", "CmdBulkChangeTimetable", "CmdSetVehicleOnTime", "CmdSchDispatchAdd"},
		CategoryLandscape: {"CmdTerraformLand", "CmdLevelLand", "CmdPlantTree"},
		CategoryDemolish: {"CmdLandscapeClear", "CmdClearArea", "CmdRemoveRailroadTrack", "CmdRemoveLongRoad",
			"CmdRemoveSignalTrack", "CmdRemoveFromRailStation", "CmdRemoveFromRoadWaypoint", "CmdRemoveRoadStop"},
		CategoryOther: {"CmdIncreaseLoan", "CmdRenameStation", "CmdDoTownAction", "CmdPlaceSign", "CmdAddPlan",
			"CmdRemovePlan", "CmdChangeCompanySetting", ""},
	} {
		for _, command := range commands {
			if got, ok := Categorize(command); got != category || !ok {
				t.Errorf("%s = %q, %t, want %q", command, got, ok, category)
			}
		}
	}
	for _, command := range []string{"CmdClearOrderBackup", "CmdCompanyCtrl", "CmdPause"} {
		if got, ok := Categorize(command); ok {
			t.Errorf("%s = %q", command, got)
		}
	}
}
