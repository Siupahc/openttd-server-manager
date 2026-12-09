package ini

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const sample = `; leading comment

[misc]
language = english.lng
keyboard =

# about the network
[network]
server_port = 3979
server_password =
yapf.max_search_nodes = 10000
town_noise_population[0] = 800

[currency]
separator = "."
suffix = " credits"
"spaced key" = 1

[server_bind_addresses]
0.0.0.0
::

[bans]
192.0.2.1
  198.51.100.0/24

[newgrf]
; a grf
4D470305|0123456789ABCDEF0123456789ABCDEF|some grf.grf = 1 2 3
4D470306|0123456789ABCDEF0123456789ABCDEF|other.grf =

[ai_players]
none =
none =

; trailing comment
`

func mustParse(t *testing.T, text string) *File {
	t.Helper()
	f, err := Parse(strings.NewReader(text))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return f
}

func mustSet(t *testing.T, f *File, section, key, value string) {
	t.Helper()
	if err := f.Set(section, key, value); err != nil {
		t.Fatalf("Set(%q, %q): %v", section, key, err)
	}
}

func wantValue(t *testing.T, f *File, section, key, want string) {
	t.Helper()
	got, ok := f.Get(section, key)
	if !ok || got != want {
		t.Errorf("Get(%q, %q) = %q, %v; want %q, true", section, key, got, ok, want)
	}
}

func TestRoundTrip(t *testing.T) {
	for name, input := range map[string]string{
		"lf":   sample,
		"crlf": strings.ReplaceAll(sample, "\n", "\r\n"),
		"bom":  "\xef\xbb\xbf" + sample,
	} {
		t.Run(name, func(t *testing.T) {
			if got := mustParse(t, input).String(); got != sample {
				t.Errorf("round trip changed the file:\n%q\nwant\n%q", got, sample)
			}
		})
	}

	for input, want := range map[string]string{
		"":            "",
		"\n":          "\n",
		"[a]\nk = v":  "[a]\nk = v\n",
		"[a]\n\n\n":   "[a]\n\n\n",
		"[a]\nk=v \n": "[a]\nk=v \n",
	} {
		if got := mustParse(t, input).String(); got != want {
			t.Errorf("Parse(%q) wrote %q, want %q", input, got, want)
		}
	}
}

func TestRead(t *testing.T) {
	f := mustParse(t, sample)

	wantValue(t, f, "network", "server_port", "3979")
	wantValue(t, f, "network", "server_password", "")
	wantValue(t, f, "network", "town_noise_population[0]", "800")
	wantValue(t, f, "currency", "suffix", `" credits"`)
	wantValue(t, f, "currency", "spaced key", "1")
	for _, missing := range [][2]string{{"network", "nope"}, {"nope", "server_port"}, {"network", "SERVER_PORT"}, {"bans", "192.0.2.1"}} {
		if v, ok := f.Get(missing[0], missing[1]); ok {
			t.Errorf("Get(%q, %q) = %q, want missing", missing[0], missing[1], v)
		}
	}

	wantSections := []string{"misc", "network", "currency", "server_bind_addresses", "bans", "newgrf", "ai_players"}
	if got := f.Sections(); !slices.Equal(got, wantSections) {
		t.Errorf("Sections() = %q, want %q", got, wantSections)
	}
	if !f.HasSection("bans") || f.HasSection("nope") {
		t.Error("HasSection is wrong")
	}

	if got, want := f.RawLines("bans"), []string{"192.0.2.1", "  198.51.100.0/24"}; !slices.Equal(got, want) {
		t.Errorf("RawLines(bans) = %q, want %q", got, want)
	}
	if got := f.RawLines("newgrf"); len(got) != 2 || !strings.HasSuffix(got[0], "some grf.grf = 1 2 3") {
		t.Errorf("RawLines(newgrf) = %q", got)
	}
	if got := f.RawLines("nope"); got != nil {
		t.Errorf("RawLines(nope) = %q, want nil", got)
	}

	values := f.SectionValues("misc")
	if want := map[string]string{"language": "english.lng", "keyboard": ""}; !reflect.DeepEqual(values, want) {
		t.Errorf("SectionValues(misc) = %v, want %v", values, want)
	}
	values["language"] = "changed"
	wantValue(t, f, "misc", "language", "english.lng")
	if got := f.SectionValues("nope"); got == nil || len(got) != 0 {
		t.Errorf("SectionValues(nope) = %#v, want empty map", got)
	}
}

func TestParseLikeOpenTTD(t *testing.T) {
	f := mustParse(t, "orphan = 1\n  [a]  \n  k1=v1  \nk2 v2\nk3\t=\t= v3\n# k4 = no\n;k5 = no\nk6 = a # b ; c\nlonely\nk1 = second\n[b]\n[a]\nk1 = third\nk7 = unseen\n")

	wantValue(t, f, "a", "k1", "v1")
	wantValue(t, f, "a", "k2", "v2")
	wantValue(t, f, "a", "k3", "v3")
	wantValue(t, f, "a", "k6", "a # b ; c")
	for _, key := range []string{"orphan", "# k4", "k4", "k5", "lonely", "k7"} {
		if _, ok := f.Get("a", key); ok {
			t.Errorf("Get(a, %q) found a value", key)
		}
	}
}

func TestSet(t *testing.T) {
	f := mustParse(t, sample)

	mustSet(t, f, "network", "server_port", "4000")      // update in place
	mustSet(t, f, "network", "server_admin_port", "401") // append to section
	mustSet(t, f, "fresh", "a b", "c")                   // new section
	wantValue(t, f, "fresh", "a b", "c")

	want := strings.Replace(sample, "server_port = 3979", "server_port = 4000", 1)
	want = strings.Replace(want, "town_noise_population[0] = 800\n", "town_noise_population[0] = 800\nserver_admin_port = 401\n", 1)
	want += "\n[fresh]\n\"a b\" = c\n" // sample ends with a comment, so a blank line is added
	if got := f.String(); got != want {
		t.Errorf("after Set:\n%s\nwant:\n%s", got, want)
	}
	if got := mustParse(t, f.String()).String(); got != want {
		t.Errorf("written file does not round trip:\n%s", got)
	}
}

func TestSetKeepsCommentsOfNextSection(t *testing.T) {
	f := mustParse(t, "[a]\nx = 1\n\n# about b\n[b]\n[c]\n# about c's content\n\n# about d\n[d]\n")
	mustSet(t, f, "a", "y", "2")
	mustSet(t, f, "b", "z", "3")
	mustSet(t, f, "c", "w", "4")
	want := "[a]\nx = 1\ny = 2\n\n# about b\n[b]\nz = 3\n[c]\n# about c's content\nw = 4\n\n# about d\n[d]\n"
	if got := f.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestZeroFile(t *testing.T) {
	var f File
	mustSet(t, &f, "a", "k", "")
	mustSet(t, &f, "b", "k", "v")
	if got, want := f.String(), "[a]\nk = \n\n[b]\nk = v\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := New().String(); got != "" {
		t.Errorf("New() = %q, want empty", got)
	}
}

func TestSetRejectsInjection(t *testing.T) {
	long := strings.Repeat("x", maxLineLen)
	cases := []struct{ section, key, value string }{
		{"network", "server_name", "x\nadmin_password = pwned"},
		{"network", "server_name", "x\r[network]"},
		{"network", "server_name", "x\x00y"},
		{"network", "server_name", "x\u0085y"},
		{"network", "server_name", "\xff"},
		{"network", "server_name", long},
		{"network\n[x]", "k", "v"},
		{"net]work", "k", "v"},
		{"[network", "k", "v"},
		{"a=b", "k", "v"},
		{"", "k", "v"},
		{" network", "k", "v"},
		{"network", "", "v"},
		{"network", "k\nx", "v"},
		{"network", "k\r", "v"},
		{"network", "a=b", "v"},
		{"network", "[evil]", "v"},
		{"network", "#k", "v"},
		{"network", ";k", "v"},
		{"network", `a"b`, "v"},
		{"network", "k ", "v"},
		{"network", "k\tl", "v"},
	}
	for _, c := range cases {
		f := mustParse(t, sample)
		err := f.Set(c.section, c.key, c.value)
		if !errors.Is(err, ErrInvalidEntry) {
			t.Errorf("Set(%q, %q, %.20q) = %v, want ErrInvalidEntry", c.section, c.key, c.value, err)
		}
		if f.String() != sample {
			t.Errorf("Set(%q, %q) modified the file although it failed", c.section, c.key)
		}
	}

	err := New().Set("network", "admin_password", "hunter2\n")
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error must exist and not leak the value, got %v", err)
	}
}

func TestSetRawLines(t *testing.T) {
	f := mustParse(t, "[bans]\n# keep me\n1.1.1.1\n2.2.2.2\n\n[x]\n")
	if err := f.SetRawLines("bans", []string{"3.3.3.3"}); err != nil {
		t.Fatal(err)
	}
	if err := f.SetRawLines("server_bind_addresses", []string{"127.0.0.1", "::1"}); err != nil {
		t.Fatal(err)
	}
	want := "[bans]\n# keep me\n3.3.3.3\n\n[x]\n\n[server_bind_addresses]\n127.0.0.1\n::1\n"
	if got := f.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if err := f.SetRawLines("bans", nil); err != nil {
		t.Fatal(err)
	}
	if got := f.RawLines("bans"); got != nil {
		t.Errorf("RawLines = %q, want none", got)
	}

	for _, bad := range []string{"", "  ", "# c", "; c", "[network]", " [network]", "a\nb", strings.Repeat("x", maxLineLen+1)} {
		before := f.String()
		if err := f.SetRawLines("bans", []string{bad}); !errors.Is(err, ErrInvalidEntry) {
			t.Errorf("SetRawLines(%.20q) = %v, want ErrInvalidEntry", bad, err)
		}
		if f.String() != before {
			t.Errorf("SetRawLines(%.20q) modified the file", bad)
		}
	}
}

func TestDelete(t *testing.T) {
	f := mustParse(t, "[a]\nk = 1\nother = 2\nk = 3\n[b]\nk = 4\n[a]\nk = 5\n")
	if !f.Delete("a", "k") {
		t.Fatal("Delete(a, k) = false")
	}
	if f.Delete("a", "k") || f.Delete("nope", "k") {
		t.Error("Delete of a missing key = true")
	}
	if got, want := f.String(), "[a]\nother = 2\n[b]\nk = 4\n[a]\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestQuote(t *testing.T) {
	for _, v := range []string{"", "plain", "a b", `mid " quote`, `end"`, " lead", "trail ", "=eq", `"quoted"`, `"`, "\tx", "#h", ";s", "[x]"} {
		f := New()
		mustSet(t, f, "network", "k", Quote(v))
		got, _ := mustParse(t, f.String()).Get("network", "k")
		if Unquote(got) != v {
			t.Errorf("Quote(%q) read back as %q", v, Unquote(got))
		}
	}
	if got := Quote("plain name"); got != "plain name" {
		t.Errorf("Quote quoted needlessly: %q", got)
	}
}

func TestWriteAndLoadFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "deeper", "secrets.cfg")
	f := mustParse(t, sample)

	for range 2 { // create, then replace
		if err := f.WriteFile(path, 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		loaded, err := LoadFile(path)
		if err != nil {
			t.Fatalf("LoadFile: %v", err)
		}
		if !bytes.Equal(loaded.Bytes(), f.Bytes()) {
			t.Error("loaded file differs from written one")
		}
		mustSet(t, f, "network", "server_port", "1")
	}
	checkPerm(t, path, 0o600)
	checkOnlyEntries(t, filepath.Dir(path), "secrets.cfg")

	if _, err := LoadFile(filepath.Join(dir, "missing.cfg")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("LoadFile(missing) = %v, want os.ErrNotExist", err)
	}
}

func TestWriteFileCleansUpOnError(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "openttd.cfg")
	// A non-empty directory in the way makes the final rename fail.
	if err := os.MkdirAll(filepath.Join(target, "child"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := New().WriteFile(target, 0o640); err == nil {
		t.Fatal("WriteFile succeeded over a directory")
	}
	checkOnlyEntries(t, dir, "openttd.cfg")
}

func checkPerm(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("%s has mode %o, want %o", path, got, want)
	}
}

func checkOnlyEntries(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("directory holds %q, want %q", got, want)
	}
}

func validParams() ServerConfigParams {
	return ServerConfigParams{
		ServerName:     "My Server",
		GamePort:       3979,
		AdminPort:      4979,
		AdminPassword:  "admin-secret-value",
		ServerPassword: "join-secret-value",
		RconPassword:   "rcon-secret-value",
	}
}

func TestDefaults(t *testing.T) {
	p := ServerConfigParams{ServerName: "  x  ", GamePort: 1, AdminPort: 2, AdminPassword: "p"}
	if err := p.ApplyDefaultsAndValidate(); err != nil {
		t.Fatal(err)
	}
	want := ServerConfigParams{
		ServerName: "x", GamePort: 1, AdminPort: 2, AdminPassword: "p",
		ServerGameType: "local", MaxClients: 25, MaxCompanies: 15, MinActiveClients: 0,
		MapX: 9, MapY: 9, Landscape: "temperate", StartingYear: 1950, TownName: "english", Autosave: "monthly",
	}
	if p != want {
		t.Errorf("got %+v, want %+v", p, want)
	}
}

func TestValidation(t *testing.T) {
	valid := map[string]func(*ServerConfigParams){
		"longest name":      func(p *ServerConfigParams) { p.ServerName = strings.Repeat("n", 79) },
		"longest password":  func(p *ServerConfigParams) { p.AdminPassword = strings.Repeat("p", 32) },
		"no passwords":      func(p *ServerConfigParams) { p.ServerPassword, p.RconPassword = "", "" },
		"limits low":        func(p *ServerConfigParams) { p.MaxClients, p.MaxCompanies, p.MapX, p.StartingYear = 2, 1, 6, 1 },
		"limits high":       func(p *ServerConfigParams) { p.MaxClients, p.MinActiveClients, p.MapY = 255, 255, 12 },
		"invite only":       func(p *ServerConfigParams) { p.ServerGameType = GameTypeInviteOnly },
		"autosave off":      func(p *ServerConfigParams) { p.Autosave = "off" },
		"autosave minutes":  func(p *ServerConfigParams) { p.Autosave = "1440" },
		"autosave halfyear": func(p *ServerConfigParams) { p.Autosave = "half year" },
		"town name french":  func(p *ServerConfigParams) { p.TownName = "french" },
		"town name catalan": func(p *ServerConfigParams) { p.TownName = "catalan" },
		"world gen zero": func(p *ServerConfigParams) {
			zero := 0
			p.TerrainType, p.Variety, p.Smoothness, p.AmountOfRivers = &zero, &zero, &zero, &zero
			p.NumberTowns, p.IndustryDensity, p.SeaLevel, p.WaterBorders = &zero, &zero, &zero, &zero
		},
		"world gen max": func(p *ServerConfigParams) {
			v5, v3, v4, v6, v16 := 5, 3, 4, 6, 16
			h, c, s := 255, 5000, 90
			p.TerrainType, p.CustomTerrainType = &v5, &h
			p.Variety, p.Smoothness, p.AmountOfRivers = &v5, &v3, &v3
			p.NumberTowns, p.CustomTownNumber = &v4, &c
			p.IndustryDensity, p.CustomIndustryNumber = &v6, &c
			p.SeaLevel, p.CustomSeaLevel = &v4, &s
			p.WaterBorders = &v16
		},
	}
	for name, change := range valid {
		p := validParams()
		change(&p)
		if err := p.ApplyDefaultsAndValidate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	invalid := map[string]func(*ServerConfigParams){
		"no name":           func(p *ServerConfigParams) { p.ServerName = "   " },
		"bad town name":     func(p *ServerConfigParams) { p.TownName = "klingon" },
		"name too long":     func(p *ServerConfigParams) { p.ServerName = strings.Repeat("n", 80) },
		"name too long utf": func(p *ServerConfigParams) { p.ServerName = strings.Repeat("é", 40) },
		"name newline":      func(p *ServerConfigParams) { p.ServerName = "a\n[network]" },
		"name tab":          func(p *ServerConfigParams) { p.ServerName = "a\tb" },
		"name bad utf8":     func(p *ServerConfigParams) { p.ServerName = "\xff" },
		"no game port":      func(p *ServerConfigParams) { p.GamePort = 0 },
		"big game port":     func(p *ServerConfigParams) { p.GamePort = 65536 },
		"no admin port":     func(p *ServerConfigParams) { p.AdminPort = 0 },
		"same ports":        func(p *ServerConfigParams) { p.AdminPort = p.GamePort },
		"no admin password": func(p *ServerConfigParams) { p.AdminPassword = "" },
		"long password":     func(p *ServerConfigParams) { p.AdminPassword = strings.Repeat("p", 33) },
		"star password":     func(p *ServerConfigParams) { p.ServerPassword = "*" },
		"password newline":  func(p *ServerConfigParams) { p.RconPassword = "a\r\nb" },
		"game type":         func(p *ServerConfigParams) { p.ServerGameType = "invite_only" },
		"one client":        func(p *ServerConfigParams) { p.MaxClients = 1 },
		"many clients":      func(p *ServerConfigParams) { p.MaxClients = 256 },
		"many companies":    func(p *ServerConfigParams) { p.MaxCompanies = 16 },
		"negative active":   func(p *ServerConfigParams) { p.MinActiveClients = -1 },
		"small map":         func(p *ServerConfigParams) { p.MapX = 5 },
		"big map":           func(p *ServerConfigParams) { p.MapY = 13 },
		"landscape":         func(p *ServerConfigParams) { p.Landscape = "tropical" },
		"negative year":     func(p *ServerConfigParams) { p.StartingYear = -1 },
		"late year":         func(p *ServerConfigParams) { p.StartingYear = 5_000_001 },
		"autosave name":     func(p *ServerConfigParams) { p.Autosave = "weekly" },
		"autosave minutes":  func(p *ServerConfigParams) { p.Autosave = "1441" },
		"terrain too high":  func(p *ServerConfigParams) { v := 6; p.TerrainType = &v },
		"smoothness high":   func(p *ServerConfigParams) { v := 4; p.Smoothness = &v },
		"variety high":      func(p *ServerConfigParams) { v := 6; p.Variety = &v },
		"rivers high":       func(p *ServerConfigParams) { v := 4; p.AmountOfRivers = &v },
		"towns high":        func(p *ServerConfigParams) { v := 5; p.NumberTowns = &v },
		"industries high":   func(p *ServerConfigParams) { v := 7; p.IndustryDensity = &v },
		"sea level high":    func(p *ServerConfigParams) { v := 5; p.SeaLevel = &v },
		"custom sea high":   func(p *ServerConfigParams) { v := 91; p.CustomSeaLevel = &v },
		"water borders":     func(p *ServerConfigParams) { v := 17; p.WaterBorders = &v },
	}
	for name, change := range invalid {
		p := validParams()
		change(&p)
		configs, err := GenerateServerConfigs(p)
		if !errors.Is(err, ErrInvalidParams) || configs != nil {
			t.Errorf("%s: got configs %v, err %v; want ErrInvalidParams", name, configs != nil, err)
			continue
		}
		if strings.Contains(err.Error(), "secret-value") {
			t.Errorf("%s: error leaks a password: %v", name, err)
		}
	}
}

func TestGenerateServerConfigs(t *testing.T) {
	params := validParams()
	params.Autosave = "quarterly"
	configs, err := GenerateServerConfigs(params)
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ section, key, value string }{
		{"version", "ini_version", "7"},
		{"network", "server_port", "3979"},
		{"network", "server_admin_port", "4979"},
		{"network", "allow_insecure_admin_login", "false"},
		{"network", "server_game_type", "local"},
		{"network", "max_clients", "25"},
		{"network", "max_companies", "15"},
		{"network", "min_active_clients", "0"},
		{"game_creation", "map_x", "9"},
		{"game_creation", "map_y", "9"},
		{"game_creation", "landscape", "temperate"},
		{"game_creation", "starting_year", "1950"},
		{"gui", "autosave_interval", "30"},
	} {
		wantValue(t, configs.Main, c.section, c.key, c.value)
	}
	wantValue(t, configs.Private, "network", "server_name", "My Server")
	if got := configs.Private.RawLines("server_bind_addresses"); !slices.Equal(got, BindAddresses()) {
		t.Errorf("bind addresses = %q", got)
	}
	wantValue(t, configs.Secrets, "network", "admin_password", params.AdminPassword)
	wantValue(t, configs.Secrets, "network", "server_password", params.ServerPassword)
	wantValue(t, configs.Secrets, "network", "rcon_password", params.RconPassword)

	for name, f := range map[string]*File{MainConfigName: configs.Main, PrivateConfigName: configs.Private} {
		text := f.String()
		if strings.Contains(text, "secret-value") || strings.Contains(text, "_password") {
			t.Errorf("%s contains secrets:\n%s", name, text)
		}
	}

	dir := filepath.Join(t.TempDir(), "servers", "abc")
	if err := WriteServerConfigs(dir, configs); err != nil {
		t.Fatal(err)
	}
	checkOnlyEntries(t, dir, MainConfigName, PrivateConfigName, SecretsConfigName)
	checkPerm(t, filepath.Join(dir, MainConfigName), 0o640)
	checkPerm(t, filepath.Join(dir, PrivateConfigName), 0o640)
	checkPerm(t, filepath.Join(dir, SecretsConfigName), 0o600)
}

func TestWriteServerConfigsGuards(t *testing.T) {
	cases := map[string]func(*ServerConfigs){
		"secret in main":     func(c *ServerConfigs) { mustSet(t, c.Main, "network", "admin_password", "x") },
		"secret in private":  func(c *ServerConfigs) { mustSet(t, c.Private, "network", "rcon_password", "x") },
		"no ini_version":     func(c *ServerConfigs) { c.Main.Delete("version", "ini_version") },
		"ini_version zero":   func(c *ServerConfigs) { mustSet(t, c.Main, "version", "ini_version", "0") },
		"missing secrets":    func(c *ServerConfigs) { c.Secrets = nil },
		"missing private":    func(c *ServerConfigs) { c.Private = nil },
		"missing main":       func(c *ServerConfigs) { c.Main = nil },
		"client secret leak": func(c *ServerConfigs) { mustSet(t, c.Main, "network", "client_secret_key", "AB") },
	}
	for name, change := range cases {
		configs, err := GenerateServerConfigs(validParams())
		if err != nil {
			t.Fatal(err)
		}
		change(configs)
		dir := t.TempDir()
		if err := WriteServerConfigs(dir, configs); err == nil {
			t.Errorf("%s: WriteServerConfigs succeeded", name)
		}
		checkOnlyEntries(t, dir)
	}
	if err := WriteServerConfigs("", nil); err == nil {
		t.Error("WriteServerConfigs without directory succeeded")
	}
}

func TestGenerateSecretPassword(t *testing.T) {
	seen := map[string]bool{}
	for _, n := range []int{12, 16, 24, 24} {
		p, err := GenerateSecretPassword(n)
		if err != nil {
			t.Fatal(err)
		}
		if want := (n*8 + 5) / 6; len(p) != want || len(p) > maxPasswordBytes {
			t.Errorf("GenerateSecretPassword(%d) has length %d, want %d", n, len(p), want)
		}
		if seen[p] || Quote(p) != p {
			t.Errorf("GenerateSecretPassword(%d) repeated or needs quoting", n)
		}
		seen[p] = true
	}
	for _, n := range []int{-1, 0, 11, 25} {
		if _, err := GenerateSecretPassword(n); err == nil {
			t.Errorf("GenerateSecretPassword(%d) succeeded", n)
		}
	}
}

func TestApplyBindAddresses(t *testing.T) {
	f, err := Parse(strings.NewReader(`[network]
client_name = Server

[server_bind_addresses]
0.0.0.0

[bans]
1.2.3.4
`))
	if err != nil {
		t.Fatal(err)
	}
	changed, err := ApplyBindAddresses(f)
	if err != nil || !changed {
		t.Fatalf("first apply = %v, %v", changed, err)
	}
	if got := f.RawLines("server_bind_addresses"); !slices.Equal(got, []string{"0.0.0.0", "::"}) {
		t.Errorf("bind addresses = %q", got)
	}
	if got := f.RawLines("bans"); !slices.Equal(got, []string{"1.2.3.4"}) {
		t.Errorf("bans = %q", got)
	}
	if changed, err := ApplyBindAddresses(f); err != nil || changed {
		t.Errorf("second apply = %v, %v", changed, err)
	}

	empty, err := Parse(strings.NewReader("[network]\nclient_name = Server\n"))
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := ApplyBindAddresses(empty); err != nil || !changed || !slices.Equal(empty.RawLines("server_bind_addresses"), BindAddresses()) {
		t.Errorf("apply to a file without the section = %v, %v", changed, err)
	}
	if _, err := ApplyBindAddresses(nil); err == nil {
		t.Error("nil file accepted")
	}
}

func TestListSections(t *testing.T) {
	// A line with a space and no '=' is a plain list entry in a list section but
	// a key with a value elsewhere. settings_authorized_keys is JGRPP's list of
	// keys allowed to change settings through the admin port.
	for _, section := range []string{
		"admin_authorized_keys", "bans", "newgrf", "newgrf-static", "rcon_authorized_keys",
		"server_authorized_keys", "server_bind_addresses", "servers", "settings_authorized_keys",
	} {
		f := mustParse(t, "["+section+"]\nentry with space\nplain\n")
		if got := f.RawLines(section); !slices.Equal(got, []string{"entry with space", "plain"}) {
			t.Errorf("[%s] raw lines = %q", section, got)
		}
		if _, ok := f.Get(section, "entry"); ok {
			t.Errorf("[%s]: \"entry with space\" was read as a key", section)
		}
	}
	f := mustParse(t, "[other]\nentry with space\n")
	wantValue(t, f, "other", "entry", "with space")

	// A section of keys survives an edit of the rest of the file untouched.
	text := "[settings_authorized_keys]\nSOMEKEY-1\nSOMEKEY-2\n\n[network]\nclient_name = x\n"
	f = mustParse(t, text)
	mustSet(t, f, "network", "client_name", "y")
	if got := f.RawLines("settings_authorized_keys"); !slices.Equal(got, []string{"SOMEKEY-1", "SOMEKEY-2"}) {
		t.Errorf("settings_authorized_keys = %q", got)
	}
}

func TestSecretKeys(t *testing.T) {
	want := []string{
		"server_password", "rcon_password", "admin_password", "client_secret_key", "server_invite_code_secret",
		// JGRPP.
		"settings_password", "default_company_pass", "company_password_storage_token", "company_password_storage_secret",
	}
	if !slices.Equal(secretKeys, want) {
		t.Errorf("secretKeys = %q, want %q", secretKeys, want)
	}
}
