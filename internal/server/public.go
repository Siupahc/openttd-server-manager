package server

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"openttd-server-manager/internal/openttd/versions"
)

// maxPublicHostBytes is the longest DNS name.
const maxPublicHostBytes = 253

// validatePublicHost trims and checks the hostname or IP shown in invites: no
// scheme, port, path, query or userinfo. Empty is valid and means "use the
// host the panel is reached on". IPv6 addresses are written without brackets.
func validatePublicHost(raw string) (string, error) {
	host := strings.TrimSpace(raw)
	invalid := func(why string) (string, error) {
		return "", fmt.Errorf("%w: public host %s", ErrInvalidInput, why)
	}
	switch {
	case len(host) > maxPublicHostBytes:
		return invalid(fmt.Sprintf("must be at most %d bytes", maxPublicHostBytes))
	case !utf8.ValidString(host):
		return invalid("must be valid UTF-8")
	case strings.Contains(host, "://"):
		return invalid("must not include a scheme such as https://")
	case strings.ContainsAny(host, "/?#\\@[]"):
		return invalid("must be a bare hostname or IP, without path, query, user or brackets")
	case strings.Count(host, ":") == 1:
		return invalid("must not include a port")
	}
	for _, r := range host {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return invalid("must not contain spaces or control characters")
		}
	}
	return host, nil
}

// PublicPlayer is a connected player as shown on the public status page. It
// carries no client ID and no network address.
type PublicPlayer struct {
	Name      string `json:"name"`
	CompanyID uint8  `json:"companyId"` // zero based; 254 joining, 255 spectator
}

// PublicCompany is a company as shown on the public status page. It leaves the
// finances of the company (cash, loan, income) out.
type PublicCompany struct {
	ID              uint8  `json:"id"`
	Name            string `json:"name"`
	ManagerName     string `json:"managerName"`
	Colour          uint8  `json:"colour"`
	InauguratedYear uint32 `json:"inauguratedYear"`
	IsAI            bool   `json:"isAI"`
	CompanyValue    int64  `json:"companyValue"`
	Performance     uint16 `json:"performance"`
	VehiclesTotal   int    `json:"vehiclesTotal"`
	StationsTotal   int    `json:"stationsTotal"`
	PlayerCount     int    `json:"playerCount"`
	// Protected is set for a company with a password (JGRPP only).
	Protected bool `json:"protected,omitempty"`
}

// PublicServerStatus is the sanitized, read-only status of a server that
// enabled its public status page. It is a separate type, not a trimmed
// ServerView, so that nothing sensitive can be added to it by accident: never
// put player addresses, client IDs, ports other than the game port, process
// details, errors, paths or secrets in here.
type PublicServerStatus struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	GamePort    int    `json:"gamePort"`
	PublicHost  string `json:"publicHost"`

	State  State `json:"state"`
	Paused bool  `json:"paused"`

	// OpenTTDVersion is what the running process reports, else the pinned
	// release; empty if neither is known.
	OpenTTDVersion string `json:"openttdVersion"`
	GameDate       string `json:"gameDate"`
	MapWidth       uint32 `json:"mapWidth"`
	MapHeight      uint32 `json:"mapHeight"`
	Landscape      string `json:"landscape"`
	// Flavor is "vanilla" or "jgrpp", after OpenTTDVersion.
	Flavor string `json:"flavor"`
	// Wallclock is set when the game counts time in minutes, and its calendar
	// may stand still.
	Wallclock bool `json:"wallclock,omitempty"`

	PlayerCount       int  `json:"playerCount"`
	MaxClients        int  `json:"maxClients"`
	HasServerPassword bool `json:"hasServerPassword"`

	Players   []PublicPlayer  `json:"players"`   // never nil, sorted by name
	Companies []PublicCompany `json:"companies"` // never nil, sorted by ID

	ServerTime time.Time `json:"serverTime"` // UTC
}

// GetPublicStatus returns the public status of a server. A server that does not
// exist and one that did not enable its status page are indistinguishable:
// both yield ErrNotFound.
func (m *Manager) GetPublicStatus(id string) (PublicServerStatus, error) {
	i, err := m.lookup(id)
	if err != nil {
		return PublicServerStatus{}, err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.deleted || !i.rec.PublicStatus {
		return PublicServerStatus{}, fmt.Errorf("%w: %q", ErrNotFound, id)
	}

	version := i.rec.OpenTTDVersion
	if i.state.active() && i.live.version != "" {
		version = i.live.version
	}
	status := PublicServerStatus{
		ID:                i.rec.ID,
		Name:              i.rec.Name,
		Description:       i.rec.Description,
		GamePort:          i.rec.GamePort,
		PublicHost:        i.rec.PublicHost,
		State:             i.state,
		Paused:            i.live.paused,
		OpenTTDVersion:    version,
		Flavor:            string(versions.FlavorOf(cmp.Or(version, i.defaultVersion))),
		Wallclock:         i.config.Wallclock,
		GameDate:          i.live.gameDate,
		MapWidth:          i.live.mapWidth,
		MapHeight:         i.live.mapHeight,
		Landscape:         i.live.landscape,
		PlayerCount:       len(i.live.players),
		MaxClients:        i.config.MaxClients,
		HasServerPassword: i.config.HasServerPassword,
		Players:           make([]PublicPlayer, 0, len(i.live.players)),
		ServerTime:        time.Now().UTC(),
	}
	for _, p := range i.live.players {
		status.Players = append(status.Players, PublicPlayer{Name: p.Name, CompanyID: p.CompanyID})
	}
	slices.SortFunc(status.Players, func(a, b PublicPlayer) int {
		return cmp.Or(
			cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			cmp.Compare(a.Name, b.Name),
			cmp.Compare(a.CompanyID, b.CompanyID),
		)
	})
	companies := i.companiesLocked() // sorted by ID, never nil
	status.Companies = make([]PublicCompany, 0, len(companies))
	for _, c := range companies {
		status.Companies = append(status.Companies, PublicCompany{
			ID:              c.ID,
			Name:            c.Name,
			ManagerName:     c.ManagerName,
			Colour:          c.Colour,
			InauguratedYear: c.InauguratedYear,
			IsAI:            c.IsAI,
			CompanyValue:    c.CompanyValue,
			Performance:     c.Performance,
			VehiclesTotal:   c.Vehicles.Total(),
			StationsTotal:   c.Stations.Total(),
			PlayerCount:     c.PlayerCount,
			Protected:       c.Protected,
		})
	}
	return status, nil
}
