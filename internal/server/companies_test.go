package server

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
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
// as the marker.
func (h *harness) sync(t *testing.T, id string, session *fakeAdmin, date uint32) {
	t.Helper()
	session.send(admin.DateEvent{Date: date})
	h.await(t, id, "date "+admin.FormatDate(date), func(r RuntimeState) bool { return r.GameDate == admin.FormatDate(date) })
}

func (h *harness) economy(t *testing.T, id string) EconomyResponse {
	t.Helper()
	e, err := h.m.GetEconomy(id)
	if err != nil {
		t.Fatal(err)
	}
	if e.Companies == nil || e.History == nil {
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
	if _, err := h.m.GetEconomy("srv_000000000000"); !errors.Is(err, ErrNotFound) {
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
	if data.Companies[0].PlayerCount != 0 || data.LatestSnapshot == nil {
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
	if e := h.economy(t, id); len(e.Companies) != 0 || len(e.History) != 0 {
		t.Errorf("economy after stop = %+v", e)
	}
}

func TestEconomyHistory(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	id, session := h.startConnected(t)
	session.send(
		admin.CompanyInfoEvent{CompanyID: 1, Name: "B", Colour: 2},
		admin.CompanyInfoEvent{CompanyID: 0, Name: "A", Colour: 1},
	)
	h.sync(t, id, session, 730000)
	session.send(
		admin.CompanyEconomyEvent{CompanyID: 1, Money: 20},
		admin.CompanyEconomyEvent{CompanyID: 0, Money: 10},
	)
	h.sync(t, id, session, 730000)
	eventually(t, "two economy snapshots", func() bool {
		e := h.economy(t, id)
		return len(e.History) == 1 && len(e.History[0].Companies) == 2
	})
	_, published := lastCompanies(t, h, id, 4)

	// Same date: the snapshot is updated, also by the statistics that follow.
	session.send(
		admin.CompanyEconomyEvent{CompanyID: 0, Money: 11, Loan: 1},
		admin.CompanyStatsEvent{CompanyID: 0, Vehicles: admin.VehicleCounts{Planes: 4}},
	)
	eventually(t, "vehicles", func() bool {
		e := h.economy(t, id)
		return len(e.History) == 1 && e.History[0].Companies[0].Vehicles == 4
	})
	first := h.economy(t, id).History[0]
	want := []CompanyEconomyPoint{
		{CompanyID: 0, Name: "A", Colour: 1, Money: 11, Loan: 1, Value: 10, Vehicles: 4},
		{CompanyID: 1, Name: "B", Colour: 2, Money: 20, Value: 20},
	}
	if !slices.Equal(first.Companies, want) || first.GameDate != admin.FormatDate(730000) || first.RecordedAt.IsZero() {
		t.Errorf("snapshot = %+v", first)
	}
	// What was published before is left alone.
	if p := published.LatestSnapshot.Companies; len(p) != 2 || p[0].Money != 10 || p[0].Vehicles != 0 {
		t.Errorf("published snapshot was modified: %+v", p)
	}

	// Statistics alone do not start a snapshot.
	h.sync(t, id, session, 730031)
	session.send(admin.CompanyStatsEvent{CompanyID: 0, Vehicles: admin.VehicleCounts{Planes: 5}})
	h.sync(t, id, session, 730032)
	if n := len(h.economy(t, id).History); n != 1 {
		t.Errorf("%d snapshots", n)
	}

	for n := range 70 {
		h.sync(t, id, session, uint32(730100+n))
		session.send(admin.CompanyEconomyEvent{CompanyID: 0, Money: int64(n)})
	}
	eventually(t, "full history", func() bool {
		history := h.economy(t, id).History
		return len(history) == economyCapacity && history[economyCapacity-1].Companies[0].Money == 69
	})
	history := h.economy(t, id).History
	if history[0].Companies[0].Money != 10 || history[0].GameDate != admin.FormatDate(730110) {
		t.Errorf("oldest = %+v", history[0])
	}
	// The caller gets a copy.
	history[0].Companies[0].Money = -1
	if h.economy(t, id).History[0].Companies[0].Money != 10 {
		t.Error("history is shared with the caller")
	}

	// A reconnect to the same game keeps the history, the companies are polled
	// again.
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	second := h.net.session(t, 2)
	h.await(t, id, "reconnect", func(r RuntimeState) bool { return r.AdminConnected && len(r.Companies) == 0 })
	if n := len(h.economy(t, id).History); n != economyCapacity {
		t.Errorf("%d snapshots after reconnect", n)
	}

	// A new game forgets everything.
	second.send(admin.CompanyInfoEvent{CompanyID: 0, Name: "A"}, admin.NewGameEvent{})
	eventually(t, "reset", func() bool {
		e := h.economy(t, id)
		return len(e.History) == 0 && len(e.Companies) == 0
	})
	eventually(t, "reset event", func() bool {
		all := h.rec.of(events.TypeServerCompaniesUpdated, id)
		data := all[len(all)-1].Data.(CompaniesData)
		return data.LatestSnapshot == nil && data.Companies != nil && len(data.Companies) == 0
	})

	// So does another welcome, as sent for a loaded game.
	second.send(admin.CompanyEconomyEvent{CompanyID: 3, Money: 1})
	eventually(t, "snapshot", func() bool { return len(h.economy(t, id).History) == 1 })
	next := fakeWelcome
	next.Seed = 99
	second.send(admin.WelcomeEvent{WelcomeInfo: next})
	eventually(t, "reset by welcome", func() bool {
		e := h.economy(t, id)
		return len(e.History) == 0 && len(e.Companies) == 0
	})
}
