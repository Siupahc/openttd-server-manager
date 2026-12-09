package server

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"openttd-server-manager/internal/openttd/admin"
)

func TestValidatePublicHost(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"":                       "",
		"   ":                    "",
		"ottd.example.com":       "ottd.example.com",
		"  ottd.example.com\t":   "ottd.example.com",
		"203.0.113.10":           "203.0.113.10",
		"2001:db8::1":            "2001:db8::1",
		"::1":                    "::1",
		"localhost":              "localhost",
		"bücher.example":         "bücher.example",
		strings.Repeat("a", 253): strings.Repeat("a", 253),
	} {
		got, err := validatePublicHost(in)
		if err != nil || got != want {
			t.Errorf("validatePublicHost(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for name, in := range map[string]string{
		"https scheme":   "https://ottd.example.com",
		"bare scheme":    "tcp://ottd.example.com",
		"path":           "ottd.example.com/status",
		"trailing slash": "ottd.example.com/",
		"query":          "ottd.example.com?x=1",
		"fragment":       "ottd.example.com#top",
		"inner space":    "ottd example.com",
		"tab":            "ottd\texample.com",
		"newline":        "ottd.example.com\nevil",
		"nul":            "ottd\x00.example.com",
		"del":            "ottd\x7f.example.com",
		"port":           "ottd.example.com:3979",
		"ipv4 port":      "203.0.113.10:3979",
		"brackets":       "[2001:db8::1]",
		"userinfo":       "bob@ottd.example.com",
		"backslash":      `ottd.example.com\x`,
		"too long":       strings.Repeat("a", 254),
		"bad utf-8":      "ottd\xff.example.com",
		"unicode space":  "ottd .example.com",
	} {
		if got, err := validatePublicHost(in); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: validatePublicHost(%q) = %q, %v; want ErrInvalidInput", name, in, got, err)
		}
	}
}

func TestUpdateServerPublicSettings(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	v := h.create(t, CreateRequest{Name: "Public"}, "")
	if v.PublicStatus || v.PublicHost != "" {
		t.Fatalf("new server is public: %+v", v)
	}

	got, err := h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{PublicStatus: ptr(true), PublicHost: ptr("  ottd.example.com ")})
	if err != nil {
		t.Fatal(err)
	}
	if !got.PublicStatus || got.PublicHost != "ottd.example.com" {
		t.Errorf("view = %+v", got)
	}
	if r := h.stored(t, v.ID); !r.PublicStatus || r.PublicHost != "ottd.example.com" {
		t.Errorf("stored = %+v", r)
	}
	h.awaitConfigEvent(t, v.ID, func(s ServerView) bool { return s.PublicStatus && s.PublicHost == "ottd.example.com" })

	// An unrelated change keeps both.
	if got, err = h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{Description: ptr("hi")}); err != nil || !got.PublicStatus || got.PublicHost != "ottd.example.com" {
		t.Errorf("after description change: %+v, %v", got, err)
	}

	// A rejected host changes nothing, not even the other fields of the request.
	_, err = h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{PublicStatus: ptr(false), PublicHost: ptr("https://nope")})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("err = %v, want ErrInvalidInput", err)
	}
	if view := h.view(t, v.ID); !view.PublicStatus || view.PublicHost != "ottd.example.com" {
		t.Errorf("rejected request changed the server: %+v", view)
	}

	if got, err = h.m.UpdateServer(ctx, v.ID, UpdateServerRequest{PublicStatus: ptr(false), PublicHost: ptr("")}); err != nil || got.PublicStatus || got.PublicHost != "" {
		t.Errorf("clear: %+v, %v", got, err)
	}
	if r := h.stored(t, v.ID); r.PublicStatus || r.PublicHost != "" {
		t.Errorf("stored after clear = %+v", r)
	}

	if names := (UpdateServerRequest{PublicStatus: ptr(true), PublicHost: ptr("")}).fields(); !slices.Equal(names, []string{"public status", "public host"}) {
		t.Errorf("fields = %q", names)
	}
}

func TestPublicStatusHiddenUnlessEnabled(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	v := h.create(t, CreateRequest{Name: "Hidden"}, "")

	_, errDisabled := h.m.GetPublicStatus(v.ID)
	_, errUnknown := h.m.GetPublicStatus("srv_000000000000")
	_, errMalformed := h.m.GetPublicStatus("../etc/passwd")
	for name, err := range map[string]error{"disabled": errDisabled, "unknown": errUnknown, "malformed": errMalformed} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: err = %v, want ErrNotFound", name, err)
		}
	}

	if _, err := h.m.UpdateServer(context.Background(), v.ID, UpdateServerRequest{PublicStatus: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.GetPublicStatus(v.ID); err != nil {
		t.Errorf("enabled: %v", err)
	}
	if _, err := h.m.UpdateServer(context.Background(), v.ID, UpdateServerRequest{PublicStatus: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.GetPublicStatus(v.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("disabled again: %v", err)
	}
}

func TestPublicStatusStopped(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	v := h.create(t, CreateRequest{Name: "Idle", Description: "A quiet one", ServerPassword: "pw", MaxClients: 12}, "")
	if _, err := h.m.UpdateServer(context.Background(), v.ID, UpdateServerRequest{PublicStatus: ptr(true), PublicHost: ptr("ottd.example.com")}); err != nil {
		t.Fatal(err)
	}
	s, err := h.m.GetPublicStatus(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s.ID != v.ID || s.Name != "Idle" || s.Description != "A quiet one" || s.GamePort != v.GamePort ||
		s.PublicHost != "ottd.example.com" || s.State != StateStopped || s.MaxClients != 12 || !s.HasServerPassword ||
		s.PlayerCount != 0 || s.OpenTTDVersion != "" || s.ServerTime.IsZero() || s.ServerTime.Location().String() != "UTC" {
		t.Errorf("status = %+v", s)
	}
	if s.Players == nil || s.Companies == nil {
		t.Errorf("nil slices: %+v", s)
	}
	encoded, err := json.Marshal(s)
	if err != nil || !strings.Contains(string(encoded), `"players":[]`) || !strings.Contains(string(encoded), `"companies":[]`) {
		t.Errorf("json = %s, %v", encoded, err)
	}
}

// publicTopLevelKeys is everything the public status page may show. Adding a
// field to PublicServerStatus must be a deliberate decision: extend this list.
// "wallclock" (and "protected" of a company) is left out while it is false.
var (
	publicTopLevelKeys = []string{
		"id", "name", "description", "gamePort", "publicHost", "state", "paused", "openttdVersion", "gameDate",
		"mapWidth", "mapHeight", "landscape", "flavor", "playerCount", "maxClients", "hasServerPassword",
		"players", "companies", "serverTime",
	}
	publicPlayerKeys  = []string{"name", "companyId"}
	publicCompanyKeys = []string{
		"id", "name", "managerName", "colour", "inauguratedYear", "isAI", "companyValue", "performance",
		"vehiclesTotal", "stationsTotal", "playerCount",
	}
)

func keysOf(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func sorted(s []string) []string { s = slices.Clone(s); slices.Sort(s); return s }

func TestPublicStatusRunningIsSanitized(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	id, session := h.startConnected(t)
	const secretPassword = "s3cret-join-pw"
	if _, err := h.m.UpdateServer(context.Background(), id, UpdateServerRequest{PublicStatus: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.PatchSettings(context.Background(), id, map[string]any{"network.server_password": secretPassword}); err != nil {
		t.Fatal(err)
	}

	session.send(
		admin.ClientInfoEvent{ClientID: 7, Name: "zed", CompanyID: 255, Hostname: "192.0.2.77"},
		admin.ClientInfoEvent{ClientID: 4, Name: "Amy", CompanyID: 2, Hostname: "198.51.100.4"},
		admin.ClientInfoEvent{ClientID: 5, Name: "bob", CompanyID: 2, Hostname: "2001:db8::5"},
		admin.CompanyNewEvent{CompanyID: 2},
		admin.CompanyInfoEvent{CompanyID: 2, Name: "Amy Transport", ManagerName: "Amy", Colour: 6, InauguratedYear: 1950},
		admin.CompanyInfoEvent{CompanyID: 0, Name: "Robots", IsAI: true},
		admin.CompanyEconomyEvent{CompanyID: 2, Money: 150000123, Loan: 100000, Income: -2000, History: [2]admin.EconomyQuarter{{CompanyValue: 777, Performance: 321}}},
		admin.CompanyStatsEvent{CompanyID: 2, Vehicles: admin.VehicleCounts{Trains: 1, Buses: 2}, Stations: admin.VehicleCounts{Ships: 3}},
	)
	h.sync(t, id, session, 730000)

	s, err := h.m.GetPublicStatus(id)
	if err != nil {
		t.Fatal(err)
	}
	if s.State != StateRunning || s.GameDate != admin.FormatDate(730000) || s.PlayerCount != 3 {
		t.Errorf("status = %+v", s)
	}
	if s.OpenTTDVersion != "15.3" || s.MapWidth != 128 || s.MapHeight != 256 || s.Landscape == "" {
		t.Errorf("game info = %+v", s)
	}
	if want := []PublicPlayer{{"Amy", 2}, {"bob", 2}, {"zed", 255}}; !slices.Equal(s.Players, want) {
		t.Errorf("players = %+v, want %+v", s.Players, want)
	}
	if len(s.Companies) != 2 || s.Companies[0].ID != 0 || s.Companies[1].ID != 2 {
		t.Fatalf("companies = %+v", s.Companies)
	}
	if want := (PublicCompany{ID: 2, Name: "Amy Transport", ManagerName: "Amy", Colour: 6, InauguratedYear: 1950,
		CompanyValue: 777, Performance: 321, VehiclesTotal: 3, StationsTotal: 3, PlayerCount: 2}); s.Companies[1] != want {
		t.Errorf("company = %+v, want %+v", s.Companies[1], want)
	}
	if !s.Companies[0].IsAI {
		t.Errorf("ai = %+v", s.Companies[0])
	}
	if !s.HasServerPassword {
		t.Error("password requirement not reported")
	}

	encoded, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &top); err != nil {
		t.Fatal(err)
	}
	if got := keysOf(t, encoded); !slices.Equal(got, sorted(publicTopLevelKeys)) {
		t.Errorf("top-level keys = %q, want %q", got, sorted(publicTopLevelKeys))
	}
	var players, companies []json.RawMessage
	if err := json.Unmarshal(top["players"], &players); err != nil || len(players) != 3 {
		t.Fatalf("players = %s, %v", top["players"], err)
	}
	for _, p := range players {
		if got := keysOf(t, p); !slices.Equal(got, sorted(publicPlayerKeys)) {
			t.Errorf("player keys = %q", got)
		}
	}
	if err := json.Unmarshal(top["companies"], &companies); err != nil || len(companies) != 2 {
		t.Fatalf("companies = %s, %v", top["companies"], err)
	}
	for _, c := range companies {
		if got := keysOf(t, c); !slices.Equal(got, sorted(publicCompanyKeys)) {
			t.Errorf("company keys = %q", got)
		}
	}

	body := string(encoded)
	for _, leak := range []string{
		"192.0.2.77", "198.51.100.4", "2001:db8::5", "hostname", "clientId",
		"adminPort", "pid", "lastError", "exitCode", "pendingRestart", "startupSave", "adminConnected",
		"metrics", "startedAt", "money", "loan", "income", "150000123",
		secretPassword, "rcon", "secret", "admin_password",
	} {
		if strings.Contains(strings.ToLower(body), strings.ToLower(leak)) {
			t.Errorf("public status leaks %q: %s", leak, body)
		}
	}
	i, err := h.m.lookup(id)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, ":"+itoa(i.adminPort)) {
		t.Errorf("public status carries the admin port: %s", body)
	}

	// Stopping hides the live data but keeps the page up.
	h.stop(t, id)
	h.awaitState(t, id, StateStopped)
	if s, err = h.m.GetPublicStatus(id); err != nil || s.State != StateStopped || len(s.Players) != 0 || len(s.Companies) != 0 {
		t.Errorf("stopped status = %+v, %v", s, err)
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
