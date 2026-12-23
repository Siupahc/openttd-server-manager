package server

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
	"openttd-server-manager/internal/openttd/versions"
	"openttd-server-manager/internal/stats"
)

const (
	// maxCompanies is the number of company IDs OpenTTD has, 0 to 14.
	maxCompanies = 15
	// unnamedCompany is what OpenTTD calls a company that has not built
	// anything yet, as every new one.
	unnamedCompany = "Unnamed"
	// defaultCalendarYearMinutes makes the calendar of a wallclock game as fast
	// as its economy, of which a month takes a minute.
	defaultCalendarYearMinutes = 12
	// slowCalendarYearMinutes is where a calendar day begins to take as long as a
	// month of the economy, so that several may be reported on the same day.
	slowCalendarYearMinutes = 360
)

// Company is a company of a running game.
type Company struct {
	ID                   uint8  `json:"id"` // zero based (0..14)
	Name                 string `json:"name"`
	ManagerName          string `json:"managerName"`
	Colour               uint8  `json:"colour"`
	InauguratedYear      uint32 `json:"inauguratedYear"`
	IsAI                 bool   `json:"isAI"`
	QuartersOfBankruptcy uint8  `json:"quartersOfBankruptcy"`
	// Money, Loan and Income are in OpenTTD's base currency (pounds).
	Money          int64  `json:"money"`
	Loan           int64  `json:"loan"`
	Income         int64  `json:"income"` // of the current year
	DeliveredCargo uint16 `json:"deliveredCargo"`
	// CompanyValue is the value of the last finished quarter. Before the first
	// one it is the cash that is not borrowed, never negative.
	CompanyValue int64                   `json:"companyValue"`
	Performance  uint16                  `json:"performance"` // of the last finished quarter, 0..1000
	History      [2]admin.EconomyQuarter `json:"history"`     // last quarter first
	Vehicles     admin.VehicleCounts     `json:"vehicles"`
	Stations     admin.VehicleCounts     `json:"stations"`
	PlayerCount  int                     `json:"playerCount"` // connected players in it
	// Protected is set for a company with a password. Only JGRPP has them:
	// vanilla OpenTTD 15.3 sends it for every company.
	Protected bool `json:"protected,omitempty"`
}

// CompaniesData is the payload of "server.companies_updated".
type CompaniesData struct {
	Companies []Company `json:"companies"` // never nil, sorted by ID
}

// EconomyResponse is the companies of a server and the economic history of one
// of its games.
type EconomyResponse struct {
	Companies []Company `json:"companies"` // that exist now, never nil, sorted by ID
	// GameID is the game History is about, 0 for one nothing was recorded of yet.
	GameID int64 `json:"gameId"`
	// CurrentGameID is the game played now, or played last.
	CurrentGameID int64            `json:"currentGameId"`
	Games         []stats.GameInfo `json:"games"`   // all with a history, last played first, never nil
	History       []stats.Snapshot `json:"history"` // oldest first, never nil
}

// derived fills in the fields of a stored company that follow from others.
func (c Company) derived() Company {
	c.CompanyValue = c.History[0].CompanyValue
	if c.CompanyValue == 0 {
		c.CompanyValue = max(0, c.Money-c.Loan)
	}
	c.Performance = c.History[0].Performance
	return c
}

// recorded returns what the statistics keep of a company.
func (c Company) recorded() stats.Company {
	c = c.derived()
	return stats.Company{
		ID: c.ID, Name: c.Name, Colour: c.Colour, InauguratedYear: c.InauguratedYear,
		Money: c.Money, Loan: c.Loan, Income: c.Income, Value: c.CompanyValue,
		Performance: c.Performance, Cargo: c.History[0].DeliveredCargo,
		Vehicles: c.Vehicles, Stations: c.Stations,
	}
}

// companiesLocked returns the companies sorted by ID, never nil.
func (i *instance) companiesLocked() []Company {
	companies := make([]Company, 0, len(i.live.companies))
	for _, id := range slices.Sorted(maps.Keys(i.live.companies)) {
		c := i.live.companies[id].derived()
		for _, p := range i.live.players {
			if p.CompanyID == id {
				c.PlayerCount++
			}
		}
		companies = append(companies, c)
	}
	return companies
}

// companyProtected tells whether a company has a password, given what the
// admin port says. Vanilla OpenTTD 15.3 has no company passwords any more but
// still sends true for every company, so only JGRPP is believed.
func (i *instance) companyProtected(reported bool) bool {
	return reported && versions.FlavorOf(i.live.version) == versions.FlavorJGRPP
}

func (i *instance) knownCompanyLocked(id uint8) bool {
	_, ok := i.live.companies[id]
	return ok
}

func (m *Manager) publishCompaniesLocked(i *instance) {
	m.publish(i, events.TypeServerCompaniesUpdated, CompaniesData{Companies: i.companiesLocked()})
}

// clearCompaniesLocked forgets the companies of a game.
func (i *instance) clearCompaniesLocked() {
	i.live.companies, i.live.founded = nil, nil
}

// updateCompanyLocked applies change to a company, which is added if unknown,
// and reports whether anything changed.
func (i *instance) updateCompanyLocked(id uint8, change func(*Company)) (Company, bool) {
	if id >= maxCompanies {
		return Company{}, false
	}
	old, known := i.live.companies[id]
	c := old
	c.ID = id
	change(&c)
	if known && c == old {
		return c, false
	}
	if i.live.companies == nil {
		i.live.companies = map[uint8]Company{}
	}
	i.live.companies[id] = c
	return c, true
}

// standingCalendar reports whether the game date may not have moved between two
// monthly reports.
func (c ConfigSummary) standingCalendar() bool {
	return c.Wallclock && (c.CalendarYearMinutes == 0 || c.CalendarYearMinutes >= slowCalendarYearMinutes)
}

// recordEconomyLocked adds the economy of a company to the statistics.
func (m *Manager) recordEconomyLocked(i *instance, c Company) {
	if i.live.dated {
		m.stats.RecordEconomy(i.id, i.live.day, i.config.standingCalendar(), c.recorded())
	}
}

// refreshEconomyLocked updates what the statistics already have of a company at
// the current date: OpenTTD sends the vehicle counts after the economy.
func (m *Manager) refreshEconomyLocked(i *instance, c Company) {
	if i.live.dated {
		m.stats.RefreshCompany(i.id, i.live.day, c.recorded())
	}
}

func (m *Manager) endCompanyLocked(i *instance, id uint8) {
	if i.live.dated {
		m.stats.EndCompany(i.id, i.live.day, id)
	}
}

// recordCommandLocked counts what a player does for a company.
func (m *Manager) recordCommandLocked(i *instance, e admin.CommandEvent) {
	p, known := i.live.players[e.ClientID]
	if !known || e.CompanyID >= maxCompanies {
		return
	}
	actor := stats.Actor{Player: p.Name, CompanyID: e.CompanyID, Colour: -1}
	if c, ok := i.live.companies[e.CompanyID]; ok {
		actor.Company, actor.Colour = c.Name, int(c.Colour)
	}
	m.stats.RecordCommand(i.id, actor, e.Name)
}

func companyLabel(id uint8, name string) string {
	if name == "" {
		return fmt.Sprintf("Company #%d", int(id)+1)
	}
	return fmt.Sprintf("Company #%d (%s)", int(id)+1, name)
}

func foundedNote(id uint8, name string) activityNote {
	if name == unnamedCompany {
		name = ""
	}
	return systemNote(activity.ActionCompanyFounded, companyLabel(id, name)+" was founded")
}

func removalReason(reason admin.CompanyRemoveReason) string {
	switch reason {
	case admin.CompanyRemovedManually:
		return "removed manually"
	case admin.CompanyRemovedAutoclean:
		return "removed by the automatic cleanup"
	case admin.CompanyRemovedBankrupt:
		return "went bankrupt"
	}
	return fmt.Sprintf("removed, reason %d", reason)
}

// onCompanyEventLocked applies an event about companies and returns what to add
// to the activity log.
func (m *Manager) onCompanyEventLocked(i *instance, event admin.Event) []activityNote {
	var notes []activityNote
	switch e := event.(type) {
	case admin.CompanyNewEvent:
		// The name arrives with the CompanyInfoEvent that follows.
		if e.CompanyID >= maxCompanies {
			return nil
		}
		if i.live.founded == nil {
			i.live.founded = map[uint8]bool{}
		}
		i.live.founded[e.CompanyID] = true
		m.endCompanyLocked(i, e.CompanyID)
		if i.knownCompanyLocked(e.CompanyID) { // a leftover of its predecessor
			delete(i.live.companies, e.CompanyID)
			m.publishCompaniesLocked(i)
		}
	case admin.CompanyInfoEvent:
		c, changed := i.updateCompanyLocked(e.CompanyID, func(c *Company) {
			c.Name, c.ManagerName, c.Colour = e.Name, e.ManagerName, e.Colour
			c.InauguratedYear, c.IsAI = e.InauguratedYear, e.IsAI
			c.QuartersOfBankruptcy = e.QuartersOfBankruptcy
			c.Protected = i.companyProtected(e.Protected)
		})
		if i.live.founded[e.CompanyID] {
			delete(i.live.founded, e.CompanyID)
			notes = append(notes, foundedNote(e.CompanyID, e.Name))
		}
		if changed {
			m.refreshEconomyLocked(i, c)
			m.publishCompaniesLocked(i)
		}
	case admin.CompanyUpdateEvent:
		c, changed := i.updateCompanyLocked(e.CompanyID, func(c *Company) {
			c.Name, c.ManagerName, c.Colour = e.Name, e.ManagerName, e.Colour
			c.QuartersOfBankruptcy = e.QuartersOfBankruptcy
			c.Protected = i.companyProtected(e.Protected)
		})
		if changed {
			m.refreshEconomyLocked(i, c)
			m.publishCompaniesLocked(i)
		}
	case admin.CompanyEconomyEvent:
		c, _ := i.updateCompanyLocked(e.CompanyID, func(c *Company) {
			c.Money, c.Loan, c.Income = e.Money, e.Loan, e.Income
			c.DeliveredCargo, c.History = e.DeliveredCargo, e.History
		})
		if e.CompanyID < maxCompanies {
			m.recordEconomyLocked(i, c)
			m.publishCompaniesLocked(i)
		}
	case admin.CompanyStatsEvent:
		c, changed := i.updateCompanyLocked(e.CompanyID, func(c *Company) {
			c.Vehicles, c.Stations = e.Vehicles, e.Stations
		})
		if changed {
			m.refreshEconomyLocked(i, c)
			m.publishCompaniesLocked(i)
		}
	case admin.CompanyRemoveEvent:
		m.endCompanyLocked(i, e.CompanyID)
		c, known := i.live.companies[e.CompanyID]
		if i.live.founded[e.CompanyID] {
			delete(i.live.founded, e.CompanyID)
			notes = append(notes, foundedNote(e.CompanyID, c.Name))
		}
		notes = append(notes, systemNote(activity.ActionCompanyRemoved,
			companyLabel(e.CompanyID, c.Name)+" "+removalReason(e.Reason)))
		if known {
			delete(i.live.companies, e.CompanyID)
			m.publishCompaniesLocked(i)
		}
	}
	return notes
}

// pollCompanies asks for everything about all companies.
func pollCompanies(ctx context.Context, client AdminClient) error {
	return errors.Join(
		client.Poll(ctx, admin.UpdateCompanyInfo, admin.PollAll),
		client.Poll(ctx, admin.UpdateCompanyEconomy, admin.PollAll),
		client.Poll(ctx, admin.UpdateCompanyStats, admin.PollAll),
	)
}

// GetEconomy returns the companies of a server, none while no process is running,
// and the recorded economy of one of its games. gameID 0 selects the current or
// else the last one.
func (m *Manager) GetEconomy(ctx context.Context, id string, gameID int64) (EconomyResponse, error) {
	i, err := m.lookup(id)
	if err != nil {
		return EconomyResponse{}, err
	}
	economy, err := m.stats.Economy(ctx, id, gameID)
	if err != nil {
		return EconomyResponse{}, statsError(err)
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return EconomyResponse{
		Companies: i.companiesLocked(), GameID: economy.GameID, CurrentGameID: economy.CurrentID,
		Games: economy.Games, History: economy.Snapshots,
	}, nil
}

// GetBuildActivity returns what the players of a server did lately. An empty
// period selects the last 24 hours.
func (m *Manager) GetBuildActivity(ctx context.Context, id string, period stats.Range) (stats.Activity, error) {
	if _, err := m.lookup(id); err != nil {
		return stats.Activity{}, err
	}
	if !period.Valid() {
		return stats.Activity{}, fmt.Errorf("%w: unknown range %q", ErrInvalidInput, period)
	}
	a, err := m.stats.Activity(ctx, id, period)
	if err != nil {
		return stats.Activity{}, statsError(err)
	}
	return a, nil
}

// notFoundError matches ErrNotFound without its message, which speaks of a
// server.
type notFoundError struct{ error }

func (e notFoundError) Unwrap() error { return e.error }

func (notFoundError) Is(target error) bool { return target == ErrNotFound }

// statsError maps the errors of the statistics to those of the manager.
func statsError(err error) error {
	if errors.Is(err, stats.ErrNotFound) {
		return notFoundError{err}
	}
	return err
}
