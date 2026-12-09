package server

import "testing"

func TestRedactSecretsFlavors(t *testing.T) {
	t.Parallel()
	keys := []string{
		"network.server_password", "network.rcon_password", "network.admin_password",
		"network.settings_password", "network.default_company_pass",
		"network.company_password_storage_token", "network.company_password_storage_secret",
	}
	for _, key := range keys {
		bare := key[len("network."):]
		for _, name := range []string{key, bare} {
			for line, want := range map[string]string{
				// vanilla: no colon, full stop
				"Current value for '" + name + "' is 'hunter2'.": "Current value for '" + name + "' is '[redacted]'.",
				// JGRPP: colon, no full stop
				"Current value for '" + name + "' is: 'hunter2'": "Current value for '" + name + "' is: '[redacted]'",
				// either way, with or without the other's punctuation
				"Current value for '" + name + "' is: 'hunter2'.": "Current value for '" + name + "' is: '[redacted]'.",
				"Current value for '" + name + "' is 'hunter2'":   "Current value for '" + name + "' is '[redacted]'",
				// a secret containing quotes and spaces
				"Current value for '" + name + "' is: 'it's a 'secret''": "Current value for '" + name + "' is: '[redacted]'",
				// list_settings
				name + " = hunter2": name + " = [redacted]",
				// commands, as typed and as echoed
				"setting " + name + " hunter2":                          "setting " + name + " [redacted]",
				"set " + name + ` "a b"`:                                "set " + name + " [redacted]",
				"setting_newgame " + name + " hunter2":                  "setting_newgame " + name + " [redacted]",
				"[admin] Rcon command from 'x': setting " + name + " z": "[admin] Rcon command from 'x': setting " + name + " [redacted]",
				// nothing to hide
				"setting " + name: "setting " + name,
			} {
				if got := redactSecrets(line); got != want {
					t.Errorf("redactSecrets(%q) = %q, want %q", line, got, want)
				}
			}
		}
	}
}

func TestRedactSecretsCommands(t *testing.T) {
	t.Parallel()
	for line, want := range map[string]string{
		"server_pw hunter2":                    "server_pw [redacted]",
		"rcon_pw hunter2":                      "rcon_pw [redacted]",
		"admin_pw hunter2":                     "admin_pw [redacted]",
		"company_pw 1 hunter2":                 "company_pw [redacted]",
		"COMPANY_PW 1 hunter2":                 "COMPANY_PW [redacted]",
		"company_pw_hash 1 abcdef":             "company_pw_hash [redacted]",
		"company_pw_hashes 1 abcdef 2 012345":  "company_pw_hashes [redacted]",
		"settings_access full hunter2":         "settings_access [redacted]",
		`"settings_access" hunter2`:            `"settings_access" [redacted]`,
		"dbg: Client-id 5 executed: rcon_pw x": "dbg: Client-id 5 executed: rcon_pw [redacted]",
		// without an argument there is nothing to hide
		"company_pw":      "company_pw",
		"settings_access": "settings_access",
		// other settings and text stay readable
		"setting network.max_clients 5":                   "setting network.max_clients 5",
		"Current value for 'network.max_clients' is: '5'": "Current value for 'network.max_clients' is: '5'",
		"network.server_name = My server":                 "network.server_name = My server",
		"set the company_password to something":           "set the company_password to something",
	} {
		if got := redactSecrets(line); got != want {
			t.Errorf("redactSecrets(%q) = %q, want %q", line, got, want)
		}
	}
}
