package server

import "regexp"

// passwordKey matches the name of a password setting as the console accepts it.
const passwordKey = `(?:network\.)?(?:server|rcon|admin)_password`

// secretPatterns find passwords in console lines. OpenTTD echoes every rcon
// command in its debug output ("[admin] Rcon command from ...: setting
// network.server_password ..."), which reaches us on the admin console, so
// keeping the commands of the manager out of the history is not enough.
var secretPatterns = []struct {
	pattern     *regexp.Regexp
	replacement string
}{
	// A command setting a password, as typed or as echoed, aliases included.
	{regexp.MustCompile(`(?i)((?:\b(?:set|setting(?:_newgame)?)\s+"?` + passwordKey + `"?|\b(?:server|rcon|admin)_pw"?)\s+)\S.*`), "${1}[redacted]"},
	// The answers to "setting <name>" and "list_settings".
	{regexp.MustCompile(`(?i)(\bCurrent value for '` + passwordKey + `' is ').+('\.)`), "${1}[redacted]${2}"},
	{regexp.MustCompile(`(?i)^(` + passwordKey + ` = ).+`), "${1}[redacted]"},
}

// redactSecrets removes passwords from a line of the history.
func redactSecrets(line string) string {
	for _, s := range secretPatterns {
		line = s.pattern.ReplaceAllString(line, s.replacement)
	}
	return line
}
