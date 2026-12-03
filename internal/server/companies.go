package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
)

const (
	// maxCompanies is the number of company IDs OpenTTD has, 0 to 14.
	maxCompanies = 15
	// economyCapacity is the number of economy snapshots kept per game.
	economyCapacity = 60
	// unnamedCompany is what OpenTTD calls a company that has not built
	// anything yet, as every new one.
	unnamedCompany = "Unnamed"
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
}

// CompanyEconomyPoint is the economy of one company in an EconomySnapshot.
type CompanyEconomyPoint struct {
	CompanyID   uint8  `json:"companyId"`
	Name        string `json:"name"`
	Colour      uint8  `json:"colour"`
	Money       int64  `json:"money"`
	Loan        int64  `json:"loan"`
	Income      int64  `json:"income"`
	Value       int64  `json:"value"`
	Performance uint16 `json:"performance"`
	Vehicles    int    `json:"vehicles"`
}

// EconomySnapshot is the economy of the companies at one game date.
type EconomySnapshot struct {
	GameDate   string                `json:"gameDate"`
	RecordedAt time.Time             `json:"recordedAt"`
	Companies  []CompanyEconomyPoint `json:"companies"` // never nil, sorted by company ID
}

// CompaniesData is the payload of "server.companies_updated".
type CompaniesData struct {
	Companies      []Company        `json:"companies"` // never nil, sorted by ID
	LatestSnapshot *EconomySnapshot `json:"latestSnapshot,omitempty"`
}

// EconomyResponse is the companies of a server and their economic history.
type EconomyResponse struct {
	Companies []Company         `json:"companies"` // never nil, sorted by ID
	History   []EconomySnapshot `json:"history"`   // oldest first, never nil
}

func (s EconomySnapshot) clone() EconomySnapshot {
	s.Companies = slices.Clone(s.Companies)
	return s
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

func (c Company) point() CompanyEconomyPoint {
	c = c.derived()
	return CompanyEconomyPoint{
		CompanyID: c.ID, Name: c.Name, Colour: c.Colour,
		Money: c.Money, Loan: c.Loan, Income: c.Income,
		Value: c.CompanyValue, Performance: c.Performance,
		Vehicles: c.Vehicles.Total(),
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

func (i *instance) knownCompanyLocked(id uint8) bool {
	_, ok := i.live.companies[id]
	return ok
}

func (m *Manager) publishCompaniesLocked(i *instance) {
	data := CompaniesData{Companies: i.companiesLocked()}
	if n := len(i.live.economy); n > 0 {
		latest := i.live.economy[n-1].clone()
		data.LatestSnapshot = &latest
	}
	m.publish(i, events.TypeServerCompaniesUpdated, data)
}

// clearCompaniesLocked forgets the companies and the history of a game.
func (i *instance) clearCompaniesLocked() {
	i.live.companies, i.live.founded, i.live.economy = nil, nil, nil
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

func comparePoint(p CompanyEconomyPoint, id uint8) int { return cmp.Compare(p.CompanyID, id) }

// snapshotEconomyLocked puts the economy of a company into the snapshot of the
// current game date, starting one if needed. The slices of snapshots are
// replaced rather than modified, as published events share them.
func (i *instance) snapshotEconomyLocked(c Company) {
	n := len(i.live.economy)
	if n == 0 || i.live.economy[n-1].GameDate != i.live.gameDate {
		i.live.economy = append(i.live.economy, EconomySnapshot{
			GameDate:   i.live.gameDate,
			RecordedAt: time.Now().UTC(),
			Companies:  []CompanyEconomyPoint{c.point()},
		})
		if excess := len(i.live.economy) - economyCapacity; excess > 0 {
			i.live.economy = slices.Delete(i.live.economy, 0, excess)
		}
		return
	}
	latest := &i.live.economy[n-1]
	points := slices.Clone(latest.Companies)
	if at, found := slices.BinarySearchFunc(points, c.ID, comparePoint); found {
		points[at] = c.point()
	} else {
		points = slices.Insert(points, at, c.point())
	}
	latest.Companies = points
}

// refreshSnapshotLocked updates a company that is already part of the snapshot
// of the current game date: OpenTTD sends the vehicle counts after the economy.
func (i *instance) refreshSnapshotLocked(c Company) {
	n := len(i.live.economy)
	if n == 0 || i.live.economy[n-1].GameDate != i.live.gameDate {
		return
	}
	if _, found := slices.BinarySearchFunc(i.live.economy[n-1].Companies, c.ID, comparePoint); found {
		i.snapshotEconomyLocked(c)
	}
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
		if i.knownCompanyLocked(e.CompanyID) { // a leftover of its predecessor
			delete(i.live.companies, e.CompanyID)
			m.publishCompaniesLocked(i)
		}
	case admin.CompanyInfoEvent:
		c, changed := i.updateCompanyLocked(e.CompanyID, func(c *Company) {
			c.Name, c.ManagerName, c.Colour = e.Name, e.ManagerName, e.Colour
			c.InauguratedYear, c.IsAI = e.InauguratedYear, e.IsAI
			c.QuartersOfBankruptcy = e.QuartersOfBankruptcy
		})
		if i.live.founded[e.CompanyID] {
			delete(i.live.founded, e.CompanyID)
			notes = append(notes, foundedNote(e.CompanyID, e.Name))
		}
		if changed {
			i.refreshSnapshotLocked(c)
			m.publishCompaniesLocked(i)
		}
	case admin.CompanyUpdateEvent:
		c, changed := i.updateCompanyLocked(e.CompanyID, func(c *Company) {
			c.Name, c.ManagerName, c.Colour = e.Name, e.ManagerName, e.Colour
			c.QuartersOfBankruptcy = e.QuartersOfBankruptcy
		})
		if changed {
			i.refreshSnapshotLocked(c)
			m.publishCompaniesLocked(i)
		}
	case admin.CompanyEconomyEvent:
		c, _ := i.updateCompanyLocked(e.CompanyID, func(c *Company) {
			c.Money, c.Loan, c.Income = e.Money, e.Loan, e.Income
			c.DeliveredCargo, c.History = e.DeliveredCargo, e.History
		})
		if e.CompanyID < maxCompanies {
			i.snapshotEconomyLocked(c)
			m.publishCompaniesLocked(i)
		}
	case admin.CompanyStatsEvent:
		c, changed := i.updateCompanyLocked(e.CompanyID, func(c *Company) {
			c.Vehicles, c.Stations = e.Vehicles, e.Stations
		})
		if changed {
			i.refreshSnapshotLocked(c)
			m.publishCompaniesLocked(i)
		}
	case admin.CompanyRemoveEvent:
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

// GetEconomy returns the companies of a server and the history of their economy
// since the current game was started or loaded. Both are empty while no process
// is running.
func (m *Manager) GetEconomy(id string) (EconomyResponse, error) {
	i, err := m.lookup(id)
	if err != nil {
		return EconomyResponse{}, err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	history := make([]EconomySnapshot, 0, len(i.live.economy))
	for _, s := range i.live.economy {
		history = append(history, s.clone())
	}
	return EconomyResponse{Companies: i.companiesLocked(), History: history}, nil
}
