package ini

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The tests in this file start a real OpenTTD with generated configs. They need
// Docker and an image containing OpenTTD, and run only when OPENTTD_TEST_IMAGE
// names one:
//
//	OPENTTD_TEST_IMAGE=openttd-manager:m0-test go test -v ./internal/openttd/ini/

// probeScript starts a dedicated server, waits for it to listen on $ADMIN_PORT
// (given in hex), queries settings on its console and shuts it down.
const probeScript = `
set -u
mkdir -p /tmp/srv && cd /tmp/srv
for f in openttd private secrets; do
	eval "printf %s \"\$CFG_$f\"" | base64 -d > $f.cfg
done
sha256sum *.cfg > /tmp/before
mkfifo /tmp/console
/usr/local/bin/openttd -D -c /tmp/srv/openttd.cfg -x -d net=3 < /tmp/console > /tmp/out.log 2>&1 &
pid=$!
exec 3> /tmp/console
i=0
while [ $i -lt 40 ]; do
	grep -q ":$ADMIN_PORT 00000000:0000 0A" /proc/net/tcp && break
	i=$((i+1)); sleep 0.5
done
sleep 2
for s in server_name server_port server_admin_port server_game_type max_clients max_companies \
	min_active_clients map_x map_y landscape starting_year autosave_interval \
	allow_insecure_admin_login server_password rcon_password admin_password; do
	echo "setting $s" >&3
done
sleep 2
echo "--- LISTEN"
awk '$4 == "0A" { print "tcp " $2 }' /proc/net/tcp
echo quit >&3
exec 3>&-
wait $pid
echo "--- EXIT $?"
sha256sum -c /tmp/before
echo "--- LOG"
cat /tmp/out.log
`

func runOpenTTD(t *testing.T, configs *ServerConfigs, adminPort int) string {
	t.Helper()
	image := os.Getenv("OPENTTD_TEST_IMAGE")
	if image == "" {
		t.Skip("OPENTTD_TEST_IMAGE is not set")
	}

	// The configs travel through the environment, so that the test does not
	// depend on bind mounts and their file ownership.
	args := []string{"run", "--rm", "--network", "none", "--entrypoint", "/bin/sh",
		"-e", fmt.Sprintf("ADMIN_PORT=%04X", adminPort)}
	for name, f := range map[string]*File{"openttd": configs.Main, "private": configs.Private, "secrets": configs.Secrets} {
		args = append(args, "-e", "CFG_"+name+"="+base64.StdEncoding.EncodeToString(f.Bytes()))
	}
	args = append(args, image, "-c", strings.ReplaceAll(probeScript, "\r", ""))

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker run: %v\n%s", err, out)
	}
	t.Logf("OpenTTD probe output:\n%s", out)
	return string(out)
}

func TestOpenTTDAcceptsGeneratedConfigs(t *testing.T) {
	for _, landscape := range []string{LandscapeTemperate, LandscapeArctic, LandscapeTropic, LandscapeToyland} {
		t.Run(landscape, func(t *testing.T) {
			params := ServerConfigParams{
				ServerName:       `"Quoted" = name #1; [x]`,
				GamePort:         3985,
				AdminPort:        4985,
				AdminPassword:    strings.Repeat("a", 32),
				ServerPassword:   "=join pass",
				RconPassword:     `"rcon"`,
				ServerGameType:   GameTypeInviteOnly,
				MaxClients:       42,
				MaxCompanies:     7,
				MinActiveClients: 3,
				MapX:             6,
				MapY:             7,
				Landscape:        landscape,
				StartingYear:     2001,
				Autosave:         "half year",
			}
			configs, err := GenerateServerConfigs(params)
			if err != nil {
				t.Fatal(err)
			}
			out := runOpenTTD(t, configs, params.AdminPort)

			for _, want := range []string{
				fmt.Sprintf("tcp 00000000:%04X", params.GamePort),
				// Only opened when admin_password was read from secrets.cfg.
				fmt.Sprintf("tcp 00000000:%04X", params.AdminPort),
				"--- EXIT 0",
				"openttd.cfg: OK", "private.cfg: OK", "secrets.cfg: OK", // -x left them alone
				settingLine("network.server_name", params.ServerName),
				settingLine("network.server_port", "3985"),
				settingLine("network.server_admin_port", "4985"),
				settingLine("network.server_game_type", "invite-only"),
				settingLine("network.max_clients", "42"),
				settingLine("network.max_companies", "7"),
				settingLine("network.min_active_clients", "3"),
				settingLine("game_creation.map_x", "6"),
				settingLine("game_creation.map_y", "7"),
				settingLine("game_creation.landscape", landscape),
				settingLine("game_creation.starting_year", "2001"),
				settingLine("gui.autosave_interval", "60"),
				settingLine("network.allow_insecure_admin_login", "false"),
				settingLine("network.server_password", params.ServerPassword),
				settingLine("network.rcon_password", params.RconPassword),
				settingLine("network.admin_password", params.AdminPassword),
			} {
				if !strings.Contains(out, want) {
					t.Errorf("output lacks %q", want)
				}
			}
			for _, unwanted := range []string{"ini [", "invalid", "Invalid", "warning", "Warning", "Unnamed"} {
				if strings.Contains(out, unwanted) {
					t.Errorf("output contains %q", unwanted)
				}
			}
		})
	}
}

// Documents why openttd.cfg must declare ini_version.
func TestOpenTTDIgnoresSecretsWithoutIniVersion(t *testing.T) {
	configs, err := GenerateServerConfigs(validParams())
	if err != nil {
		t.Fatal(err)
	}
	configs.Main.Delete("version", "ini_version")
	out := runOpenTTD(t, configs, 4979)

	if strings.Contains(out, fmt.Sprintf("tcp 00000000:%04X", 4979)) {
		t.Error("admin port is open although secrets.cfg should have been ignored")
	}
	if !strings.Contains(out, "Unnamed Server") {
		t.Error("private.cfg should have been ignored")
	}
}

// settingLine is how the console reports the value of a setting.
func settingLine(name, value string) string {
	return fmt.Sprintf("Current value for '%s' is '%s'", name, value)
}
