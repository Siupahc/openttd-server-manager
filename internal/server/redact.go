package server

import "regexp"

// passwordKey matches the name of a secret setting as the console accepts it:
// the passwords of vanilla OpenTTD and JGRPP, and the secrets JGRPP keeps in
// secrets.cfg to hash company passwords. It is a group of its own, so that it
// can be embedded anywhere.
const passwordKey = `(?:(?:network\.)?(?:server|rcon|admin|settings)_password` +
	`|(?:network\.)?default_company_pass` +
	`|(?:network\.)?company_password_storage_(?:token|secret))`

// passwordCommand matches the console commands (and aliases) that take a
// password as argument: vanilla's server_pw, rcon_pw and admin_pw, and JGRPP's
// company_pw, company_pw_hash, company_pw_hashes and settings_access.
const passwordCommand = `(?:(?:server|rcon|admin|company)_pw(?:_hashes|_hash)?|settings_access)`

// secretPatterns find passwords in console lines. OpenTTD echoes every rcon
// command in its debug output ("[admin] Rcon command from ...: setting
// network.server_password ..."), which reaches us on the admin console, so
// keeping the commands of the manager out of the history is not enough.
var secretPatterns = []struct {
	pattern     *regexp.Regexp
	replacement string
}{
	// A command setting a password, as typed or as echoed, aliases included.
	{regexp.MustCompile(`(?i)((?:\b(?:set|setting(?:_newgame)?)\s+"?` + passwordKey + `"?|\b` + passwordCommand + `"?)\s+)\S.*`), "${1}[redacted]"},
	// The answers to "setting <name>" and "list_settings". Vanilla prints
	// "... is 'value'." and JGRPP "... is: 'value'" (a colon, no full stop).
	{regexp.MustCompile(`(?i)(\bCurrent value for '` + passwordKey + `' is:?\s*').+('\.?)`), "${1}[redacted]${2}"},
	{regexp.MustCompile(`(?i)^(` + passwordKey + ` = ).+`), "${1}[redacted]"},
}

// redactSecrets removes passwords from a line of the history.
func redactSecrets(line string) string {
	for _, s := range secretPatterns {
		line = s.pattern.ReplaceAllString(line, s.replacement)
	}
	return line
}
