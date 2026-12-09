package ini

import (
	"errors"
	"strings"
	"testing"
)

func intPtr(v int) *int { return &v }

// jgrppParams are valid parameters of a JGRPP server.
func jgrppParams() ServerConfigParams {
	p := validParams()
	p.Flavor = FlavorJGRPP
	return p
}

func TestFlavorValidation(t *testing.T) {
	for _, flavor := range []string{"", FlavorVanilla, FlavorJGRPP} {
		p := validParams()
		p.Flavor = flavor
		if err := p.ApplyDefaultsAndValidate(); err != nil {
			t.Errorf("flavor %q: %v", flavor, err)
		}
		if p.Flavor != flavor {
			t.Errorf("flavor %q was changed to %q", flavor, p.Flavor)
		}
	}
	for _, flavor := range []string{"JGRPP", "Vanilla", "jgrpp ", "openttd", "15.3", "patchpack"} {
		p := validParams()
		p.Flavor = flavor
		err := p.ApplyDefaultsAndValidate()
		if !errors.Is(err, ErrInvalidParams) || !strings.Contains(err.Error(), "flavor") {
			t.Errorf("flavor %q: error = %v, want ErrInvalidParams naming the flavor", flavor, err)
		}
		if configs, err := GenerateServerConfigs(p); !errors.Is(err, ErrInvalidParams) || configs != nil {
			t.Errorf("flavor %q: GenerateServerConfigs = %v, %v", flavor, configs != nil, err)
		}
	}
}

func TestVanillaLimitsUnchanged(t *testing.T) {
	for _, flavor := range []string{"", FlavorVanilla} {
		invalid := map[string]func(*ServerConfigParams){
			"map x 13":      func(p *ServerConfigParams) { p.MapX = 13 },
			"map y 13":      func(p *ServerConfigParams) { p.MapY = 13 },
			"map x 20":      func(p *ServerConfigParams) { p.MapX = 20 },
			"map y 5":       func(p *ServerConfigParams) { p.MapY = 5 },
			"rivers 4":      func(p *ServerConfigParams) { p.AmountOfRivers = intPtr(4) },
			"rivers 5":      func(p *ServerConfigParams) { p.AmountOfRivers = intPtr(5) },
			"rivers -1":     func(p *ServerConfigParams) { p.AmountOfRivers = intPtr(-1) },
			"map x 14 y 14": func(p *ServerConfigParams) { p.MapX, p.MapY = 14, 14 },
		}
		for name, change := range invalid {
			p := validParams()
			p.Flavor = flavor
			change(&p)
			if err := p.ApplyDefaultsAndValidate(); !errors.Is(err, ErrInvalidParams) {
				t.Errorf("flavor %q, %s: error = %v, want ErrInvalidParams", flavor, name, err)
			}
		}
		p := validParams()
		p.Flavor = flavor
		p.MapX, p.MapY, p.AmountOfRivers = 12, 12, intPtr(3) // 2^24 tiles, the vanilla maximum
		if err := p.ApplyDefaultsAndValidate(); err != nil {
			t.Errorf("flavor %q: largest vanilla map: %v", flavor, err)
		}
	}
}

func TestJGRPPLimits(t *testing.T) {
	valid := map[string]func(*ServerConfigParams){
		"defaults":           func(p *ServerConfigParams) {},
		"vanilla maximum":    func(p *ServerConfigParams) { p.MapX, p.MapY = 12, 12 },
		"x at 20":            func(p *ServerConfigParams) { p.MapX, p.MapY = 20, 8 },
		"y at 20":            func(p *ServerConfigParams) { p.MapX, p.MapY = 8, 20 },
		"largest square":     func(p *ServerConfigParams) { p.MapX, p.MapY = 14, 14 },
		"largest rectangle":  func(p *ServerConfigParams) { p.MapX, p.MapY = 20, 8 },
		"thin and long":      func(p *ServerConfigParams) { p.MapX, p.MapY = 6, 20 },
		"smallest":           func(p *ServerConfigParams) { p.MapX, p.MapY = 6, 6 },
		"rivers none":        func(p *ServerConfigParams) { p.AmountOfRivers = intPtr(0) },
		"rivers very many":   func(p *ServerConfigParams) { p.AmountOfRivers = intPtr(4) },
		"rivers extremely":   func(p *ServerConfigParams) { p.AmountOfRivers = intPtr(5) },
		"big map and rivers": func(p *ServerConfigParams) { p.MapX, p.MapY, p.AmountOfRivers = 13, 15, intPtr(5) },
	}
	for name, change := range valid {
		p := jgrppParams()
		change(&p)
		if err := p.ApplyDefaultsAndValidate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	invalid := map[string]struct {
		change func(*ServerConfigParams)
		want   string
	}{
		"x too big":        {func(p *ServerConfigParams) { p.MapX = 21 }, "map x must be between 6 and 20"},
		"y too big":        {func(p *ServerConfigParams) { p.MapY = 21 }, "map y must be between 6 and 20"},
		"x too small":      {func(p *ServerConfigParams) { p.MapX = 5 }, "map x must be between 6 and 20"},
		"y too small":      {func(p *ServerConfigParams) { p.MapY = 5 }, "map y must be between 6 and 20"},
		"sum 29":           {func(p *ServerConfigParams) { p.MapX, p.MapY = 15, 14 }, "map x + map y must be at most 28"},
		"sum 29 reversed":  {func(p *ServerConfigParams) { p.MapX, p.MapY = 14, 15 }, "map x + map y must be at most 28"},
		"sum 40":           {func(p *ServerConfigParams) { p.MapX, p.MapY = 20, 20 }, "map x + map y must be at most 28"},
		"sum 21 + 8":       {func(p *ServerConfigParams) { p.MapX, p.MapY = 21, 8 }, "map x must be between 6 and 20"},
		"rivers too many":  {func(p *ServerConfigParams) { p.AmountOfRivers = intPtr(6) }, "amount of rivers must be between 0 and 5"},
		"rivers negative":  {func(p *ServerConfigParams) { p.AmountOfRivers = intPtr(-1) }, "amount of rivers must be between 0 and 5"},
		"sum and rivers":   {func(p *ServerConfigParams) { p.MapX, p.MapY, p.AmountOfRivers = 16, 16, intPtr(9) }, "amount of rivers"},
		"sum names y also": {func(p *ServerConfigParams) { p.MapX, p.MapY = 18, 12 }, "18 + 12"},
	}
	for name, tt := range invalid {
		p := jgrppParams()
		tt.change(&p)
		configs, err := GenerateServerConfigs(p)
		if !errors.Is(err, ErrInvalidParams) || configs != nil {
			t.Errorf("%s: configs %v, error %v; want ErrInvalidParams", name, configs != nil, err)
			continue
		}
		if !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: error %q lacks %q", name, err, tt.want)
		}
		if strings.Contains(err.Error(), "secret-value") {
			t.Errorf("%s: error leaks a password: %v", name, err)
		}
	}
}

func TestGenerateJGRPPConfigs(t *testing.T) {
	p := jgrppParams()
	p.MapX, p.MapY, p.AmountOfRivers = 14, 13, intPtr(5)
	configs, err := GenerateServerConfigs(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []*File{configs.Main, configs.Private, configs.Secrets} {
		wantValue(t, f, "version", "ini_version", "8")
	}
	wantValue(t, configs.Main, "game_creation", "map_x", "14")
	wantValue(t, configs.Main, "game_creation", "map_y", "13")
	wantValue(t, configs.Main, "game_creation", "amount_of_rivers", "5")
	wantValue(t, configs.Main, "network", "server_port", "3979")
	wantValue(t, configs.Main, "network", "allow_insecure_admin_login", "false")
	wantValue(t, configs.Secrets, "network", "admin_password", p.AdminPassword)

	// The files of a JGRPP server can be written like any other.
	if err := WriteServerConfigs(t.TempDir(), configs); err != nil {
		t.Errorf("WriteServerConfigs: %v", err)
	}
}

func TestIniVersionPerFlavor(t *testing.T) {
	for flavor, want := range map[string]string{"": "7", FlavorVanilla: "7", FlavorJGRPP: "8"} {
		p := validParams()
		p.Flavor = flavor
		configs, err := GenerateServerConfigs(p)
		if err != nil {
			t.Fatalf("flavor %q: %v", flavor, err)
		}
		for name, f := range map[string]*File{MainConfigName: configs.Main, PrivateConfigName: configs.Private, SecretsConfigName: configs.Secrets} {
			if got, _ := f.Get("version", "ini_version"); got != want {
				t.Errorf("flavor %q: %s has ini_version %q, want %q", flavor, name, got, want)
			}
		}
	}
}

func TestJGRPPSecretsStayInSecretsFile(t *testing.T) {
	for _, key := range []string{"settings_password", "default_company_pass", "company_password_storage_token", "company_password_storage_secret"} {
		for name, target := range map[string]func(*ServerConfigs) *File{
			"openttd.cfg": func(c *ServerConfigs) *File { return c.Main },
			"private.cfg": func(c *ServerConfigs) *File { return c.Private },
		} {
			configs, err := GenerateServerConfigs(jgrppParams())
			if err != nil {
				t.Fatal(err)
			}
			mustSet(t, target(configs), "network", key, "LEAKED")
			dir := t.TempDir()
			err = WriteServerConfigs(dir, configs)
			if err == nil {
				t.Errorf("%s in %s: WriteServerConfigs succeeded", key, name)
			} else if strings.Contains(err.Error(), "LEAKED") {
				t.Errorf("%s in %s: error discloses the value: %v", key, name, err)
			}
			checkOnlyEntries(t, dir)
		}
	}

	// An empty value is not a secret, and secrets.cfg may hold all of them.
	configs, err := GenerateServerConfigs(jgrppParams())
	if err != nil {
		t.Fatal(err)
	}
	mustSet(t, configs.Main, "network", "settings_password", `""`)
	for _, key := range []string{"settings_password", "default_company_pass", "company_password_storage_token", "company_password_storage_secret"} {
		mustSet(t, configs.Secrets, "network", key, "value-"+key)
	}
	if err := WriteServerConfigs(t.TempDir(), configs); err != nil {
		t.Errorf("WriteServerConfigs: %v", err)
	}
}
