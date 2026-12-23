package server

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
	"openttd-server-manager/internal/openttd/ini"
	"openttd-server-manager/internal/stats"
)

// startConnected creates and starts a server and waits for its admin session.
func (h *harness) startConnected(t *testing.T) (string, *fakeAdmin) {
	t.Helper()
	v := h.create(t, CreateRequest{}, "")
	h.start(t, v.ID)
	session := h.net.session(t, 1)
	h.awaitState(t, v.ID, StateRunning)
	eventually(t, "initial polls", func() bool { _, polls, _ := session.history(); return len(polls) >= 5 })
	return v.ID, session
}

// sync waits until the bridge has handled everything sent before, using a date
// as the marker, and the recorder has seen the events of all that: it gets them
// a little later than the state changes.
func (h *harness) sync(t *testing.T, id string, session *fakeAdmin, date uint32) {
	t.Helper()
	session.send(admin.DateEvent{Date: date})
	h.await(t, id, "date "+admin.FormatDate(date), func(r RuntimeState) bool { return r.GameDate == admin.FormatDate(date) })
	eventually(t, "date event "+admin.FormatDate(date), func() bool {
		return slices.ContainsFunc(h.rec.of(events.TypeServerDateChanged, id), func(e events.Event) bool {
			return e.Data == DateData{GameDate: admin.FormatDate(date)}
		})
	})
}

func (h *harness) economy(t *testing.T, id string) EconomyResponse {
	t.Helper()
	e, err := h.m.GetEconomy(context.Background(), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	if e.Companies == nil || e.Games == nil || e.History == nil {
		t.Fatalf("nil slices: %+v", e)
	}
	return e
}

func lastCompanies(t *testing.T, h *harness, id string, atLeast int) (int, CompaniesData) {
	t.Helper()
	var all []events.Event
	eventually(t, "companies events", func() bool {
		all = h.rec.of(events.TypeServerCompaniesUpdated, id)
		return len(all) >= atLeast
	})
	return len(all), all[len(all)-1].Data.(CompaniesData)
}

func TestCompaniesLifecycle(t *testing.T) {
	t.Parallel()
	h := newHarness(t, withActivity(t))
	if _, err := h.m.GetEconomy(context.Background(), "srv_000000000000", 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown server = %v", err)
	}
	id, session := h.startConnected(t)
	if r := h.view(t, id).Runtime; r.Companies == nil || len(r.Companies) != 0 {
		t.Fatalf("companies = %#v", r.Companies)
	}
	encoded, err := json.Marshal(h.view(t, id).Runtime)
	if err != nil || !strings.Contains(string(encoded), `"companies":[]`) {
		t.Errorf("runtime = %s, %v", encoded, err)
	}

	// A player is there before their company is described.
	session.send(
		admin.ClientInfoEvent{ClientID: 4, Name: "amy", CompanyID: 2, Hostname: "192.0.2.4"},
		admin.CompanyNewEvent{CompanyID: 2},
		admin.CompanyInfoEvent{CompanyID: 2, Name: "Unnamed", ManagerName: "A. Boss", Colour: 5, InauguratedYear: 1950},
		admin.CompanyInfoEvent{CompanyID: 0, Name: "Robots", IsAI: true},
		admin.CompanyUpdateEvent{CompanyID: 2, Name: "Amy Transport", ManagerName: "Amy", Colour: 6, QuartersOfBankruptcy: 1},
		admin.CompanyEconomyEvent{CompanyID: 2, Money: 150000, Loan: 100000, Income: -2000, DeliveredCargo: 7},
		admin.CompanyStatsEvent{CompanyID: 2, Vehicles: admin.VehicleCounts{Trains: 1, Buses: 2}, Stations: admin.VehicleCounts{Ships: 3}},
		admin.CompanyEconomyEvent{CompanyID: 0, Money: 10, Loan: 500, History: [2]admin.EconomyQuarter{{CompanyValue: 12345, Performance: 321}, {CompanyValue: 1}}},
		admin.CompanyInfoEvent{CompanyID: 200, Name: "nonsense"},
		admin.CompanyEconomyEvent{CompanyID: 255},
	)
	h.sync(t, id, session, 730000)
	// The new company is asked about.
	eventually(t, "company poll", func() bool { _, polls, _ := session.history(); return len(polls) == 8 })
	_, polls, _ := session.history()
	if want := []admin.UpdateType{admin.UpdateCompanyInfo, admin.UpdateCompanyEconomy, admin.UpdateCompanyStats}; !slices.Equal(polls[5:], want) {
		t.Errorf("polls = %v", polls)
	}

	r := h.view(t, id).Runtime
	if len(r.Companies) != 2 || r.Companies[0].ID != 0 || r.Companies[1].ID != 2 {
		t.Fatalf("companies = %+v", r.Companies)
	}
	want := Company{
		ID: 2, Name: "Amy Transport", ManagerName: "Amy", Colour: 6, InauguratedYear: 1950, QuartersOfBankruptcy: 1,
		Money: 150000, Loan: 100000, Income: -2000, DeliveredCargo: 7, CompanyValue: 50000,
		Vehicles: admin.VehicleCounts{Trains: 1, Buses: 2}, Stations: admin.VehicleCounts{Ships: 3}, PlayerCount: 1,
	}
	if r.Companies[1] != want {
		t.Errorf("company = %+v, want %+v", r.Companies[1], want)
	}
	if ai := r.Companies[0]; !ai.IsAI || ai.CompanyValue != 12345 || ai.Performance != 321 || ai.PlayerCount != 0 {
		t.Errorf("ai = %+v", ai)
	}
	if r.Players[0].Hostname != "192.0.2.4" {
		t.Errorf("player = %+v", r.Players[0])
	}

	// Net worth never goes below zero before the first finished quarter.
	session.send(admin.CompanyEconomyEvent{CompanyID: 2, Money: 5, Loan: 100000})
	h.sync(t, id, session, 730001)
	if c := h.view(t, id).Runtime.Companies[1]; c.CompanyValue != 0 {
		t.Errorf("value = %d", c.CompanyValue)
	}

	// Unchanged information is not announced again.
	count, _ := lastCompanies(t, h, id, 1)
	session.send(admin.CompanyInfoEvent{CompanyID: 0, Name: "Robots", IsAI: true})
	h.sync(t, id, session, 730002)

	// Changing company keeps the player counts accurate; a new name does not
	// concern them.
	session.send(admin.ClientUpdateEvent{ClientID: 4, Name: "amy2", CompanyID: 2})
	h.sync(t, id, session, 730003)
	if n, _ := lastCompanies(t, h, id, count); n != count {
		t.Errorf("%d company events, want %d", n, count)
	}
	// The hostname survives updates.
	if p := h.view(t, id).Runtime.Players[0]; p.Name != "amy2" || p.Hostname != "192.0.2.4" {
		t.Errorf("player = %+v", p)
	}
	session.send(admin.ClientUpdateEvent{ClientID: 4, Name: "amy2", CompanyID: 0})
	_, data := lastCompanies(t, h, id, count+1)
	if data.Companies[0].PlayerCount != 1 || data.Companies[1].PlayerCount != 0 {
		t.Errorf("counts = %+v", data.Companies)
	}
	session.send(admin.ClientQuitEvent{ClientID: 4})
	_, data = lastCompanies(t, h, id, count+2)
	if data.Companies[0].PlayerCount != 0 {
		t.Errorf("data = %+v", data)
	}

	session.send(
		admin.CompanyRemoveEvent{CompanyID: 2, Reason: admin.CompanyRemovedBankrupt},
		// Gone before it was ever described.
		admin.CompanyNewEvent{CompanyID: 7},
		admin.CompanyRemoveEvent{CompanyID: 7, Reason: admin.CompanyRemovedAutoclean},
	)
	h.sync(t, id, session, 730004)
	if c := h.view(t, id).Runtime.Companies; len(c) != 1 || c[0].ID != 0 {
		t.Errorf("companies = %+v", c)
	}
	h.awaitActivity(t, id,
		"system company.founded Company #3 was founded",
		"system company.removed Company #3 (Amy Transport) went bankrupt",
		"system company.founded Company #8 was founded",
		"system company.removed Company #8 removed by the automatic cleanup",
	)

	h.stop(t, id)
	// The history outlives the process, the companies do not.
	if e := h.economy(t, id); len(e.Companies) != 0 || len(e.History) == 0 {
		t.Errorf("economy after stop = %+v", e)
	}
}

// point returns what the latest snapshot says about a company.
func point(e EconomyResponse, id uint8) stats.EconomyPoint {
	if n := len(e.History); n > 0 {
		for _, p := range e.History[n-1].Companies {
			if p.CompanyID == id {
				return p
			}
		}
	}
	return stats.EconomyPoint{}
}

func TestEconomyHistory(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	id, session := h.startConnected(t)
	session.send(
		admin.CompanyInfoEvent{CompanyID: 1, Name: "B", Colour: 2, InauguratedYear: 1950},
		admin.CompanyInfoEvent{CompanyID: 0, Name: "A", Colour: 1, InauguratedYear: 1950},
		// The date is not known yet: this would be filed under the wrong one.
		admin.CompanyEconomyEvent{CompanyID: 1, Money: 666},
	)
	h.sync(t, id, session, 730000)
	session.send(
		admin.CompanyEconomyEvent{CompanyID: 1, Money: 20},
		admin.CompanyEconomyEvent{CompanyID: 0, Money: 11, Loan: 1, Income: 7,
			History: [2]admin.EconomyQuarter{{CompanyValue: 9, Performance: 55, DeliveredCargo: 300}}},
		admin.CompanyStatsEvent{CompanyID: 0, Vehicles: admin.VehicleCounts{Planes: 4}, Stations: admin.VehicleCounts{Ships: 2}},
	)
	h.sync(t, id, session, 730001)
	e := h.economy(t, id)
	if len(e.History) != 1 || len(e.History[0].Companies) != 2 || e.GameID == 0 || len(e.Games) != 1 {
		t.Fatalf("economy = %+v", e)
	}
	got := point(e, 0)
	want := stats.EconomyPoint{
		LifeID: got.LifeID, Name: "A", Colour: 1, Money: 11, Loan: 1, Income: 7, Value: 9, Performance: 55, Cargo: 300,
		Vehicles: admin.VehicleCounts{Planes: 4}, Stations: admin.VehicleCounts{Ships: 2},
	}
	if got != want || e.History[0].GameDate != admin.FormatDate(730000) {
		t.Errorf("snapshot = %+v", e.History[0])
	}
	eventually(t, "economy event", func() bool { return len(h.rec.of(events.TypeServerEconomyRecorded, id)) > 0 })

	// Statistics alone do not start a snapshot.
	session.send(admin.CompanyStatsEvent{CompanyID: 0, Vehicles: admin.VehicleCounts{Planes: 5}})
	h.sync(t, id, session, 730031)
	if e := h.economy(t, id); len(e.History) != 1 {
		t.Errorf("history = %+v", e.History)
	}
	session.send(admin.CompanyEconomyEvent{CompanyID: 0, Money: 12})
	h.sync(t, id, session, 730032)

	// A reconnect to the same game continues it.
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	second := h.net.session(t, 2)
	h.await(t, id, "reconnect", func(r RuntimeState) bool { return r.AdminConnected && len(r.Companies) == 0 })
	h.sync(t, id, second, 730040)
	second.send(
		admin.CompanyInfoEvent{CompanyID: 0, Name: "A", Colour: 1, InauguratedYear: 1950},
		admin.CompanyEconomyEvent{CompanyID: 0, Money: 13},
	)
	h.sync(t, id, second, 730041)
	after := h.economy(t, id)
	if len(after.History) != 3 || after.GameID != e.GameID || point(after, 0).LifeID != got.LifeID {
		t.Fatalf("after reconnect = %+v", after)
	}

	// Another game has a history of its own, the old one remains.
	next := fakeWelcome
	next.Seed = 99
	second.send(admin.NewGameEvent{}, admin.WelcomeEvent{WelcomeInfo: next})
	h.sync(t, id, second, 730100)
	if e := h.economy(t, id); e.GameID != 0 || len(e.History) != 0 || len(e.Games) != 1 || len(e.Companies) != 0 {
		t.Errorf("new game = %+v", e)
	}
	second.send(admin.CompanyEconomyEvent{CompanyID: 3, Money: 1})
	h.sync(t, id, second, 730101)
	if e := h.economy(t, id); e.GameID == after.GameID || len(e.History) != 1 || len(e.Games) != 2 {
		t.Errorf("economy of the new game = %+v", e)
	}
	if e, err := h.m.GetEconomy(context.Background(), id, after.GameID); err != nil || len(e.History) != 3 || e.GameID != after.GameID || e.CurrentGameID == after.GameID || e.CurrentGameID == 0 {
		t.Errorf("economy of the old game = %+v, %v", e, err)
	}
	if _, err := h.m.GetEconomy(context.Background(), id, 12345); !errors.Is(err, ErrNotFound) || err.Error() != "game not found: 12345" {
		t.Errorf("unknown game = %v", err)
	}
}

func TestStandingCalendar(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		economy string
		want    bool
	}{
		{"", false},
		{"timekeeping_units = 0\nminutes_per_calendar_year = 0", false},
		{"timekeeping_units = 1", false},
		{"timekeeping_units = 1\nminutes_per_calendar_year = 12", false},
		{"timekeeping_units = 1\nminutes_per_calendar_year = 600", true},
		{"timekeeping_units = 1\nminutes_per_calendar_year = 0", true},
	} {
		main, err := ini.Parse(strings.NewReader("[economy]\n" + tc.economy + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		c := summarize(&ini.ServerConfigs{Main: main, Private: main, Secrets: main})
		if got := c.standingCalendar(); got != tc.want {
			t.Errorf("%q: %t, want %t (%+v)", tc.economy, got, tc.want, c)
		}
	}
}

func TestEconomySurvivesRestarts(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	id, session := h.startConnected(t)
	play := func(session *fakeAdmin, day uint32, money int64) {
		h.sync(t, id, session, day)
		session.send(
			admin.CompanyInfoEvent{CompanyID: 0, Name: "A", InauguratedYear: 1950},
			admin.CompanyEconomyEvent{CompanyID: 0, Money: money},
		)
		h.sync(t, id, session, day+1)
	}
	play(session, 730000, 1)
	h.stop(t, id)
	h.start(t, id)
	play(h.net.session(t, 2), 730030, 2)
	before := h.economy(t, id)
	if len(before.History) != 2 || len(before.Games) != 1 {
		t.Fatalf("after a restart of the server = %+v", before)
	}

	// Another manager finds everything the first one wrote as it shut down.
	h.net.session(t, 2).send(admin.CompanyEconomyEvent{CompanyID: 0, Money: 3})
	h.sync(t, id, h.net.session(t, 2), 730050)
	if err := h.m.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.m = h.newManager(t)
	if err := h.m.LoadExisting(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e := h.economy(t, id); e.GameID != before.GameID || len(e.History) != 3 || point(e, 0).Money != 3 {
		t.Errorf("after a restart of the manager = %+v", e)
	}
	if err := h.m.Delete(context.Background(), id, false); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := h.opts.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM stats_games) + (SELECT COUNT(*) FROM stats_economy)`).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("%d rows left of a deleted server, %v", rows, err)
	}
}

func TestBuildActivity(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(o *Options) { o.Timing.StatsInterval = 10 * time.Millisecond })
	id, session := h.startConnected(t)
	session.send(
		admin.CompanyInfoEvent{CompanyID: 2, Name: "Amy Transport", Colour: 6},
		admin.ClientInfoEvent{ClientID: 4, Name: "amy", CompanyID: 2},
		admin.CommandEvent{ClientID: 4, CompanyID: 2, Name: "CmdBuildRailroadTrack"},
		admin.CommandEvent{ClientID: 4, CompanyID: 2, Name: "CmdLandscapeClear"},
		admin.CommandEvent{ClientID: 4, CompanyID: 255, Name: "CmdBuildRoad"}, // a spectator
		admin.CommandEvent{ClientID: 9, CompanyID: 2, Name: "CmdBuildRoad"},   // a stranger
	)
	h.sync(t, id, session, 730000)
	a, err := h.m.GetBuildActivity(context.Background(), id, stats.RangeHour)
	if err != nil || len(a.Players) != 1 {
		t.Fatalf("activity = %+v, %v", a, err)
	}
	if p := a.Players[0]; p.Player != "amy" || p.Company != "Amy Transport" || p.Colour != 6 || p.CompanyID != 2 || p.Actions != 2 {
		t.Errorf("player = %+v", p)
	}
	eventually(t, "activity event", func() bool { return len(h.rec.of(events.TypeServerBuildActivity, id)) > 0 })
	if _, err := h.m.GetBuildActivity(context.Background(), id, "2y"); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("unknown range = %v", err)
	}
	if _, err := h.m.GetBuildActivity(context.Background(), "srv_000000000000", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown server = %v", err)
	}
}
