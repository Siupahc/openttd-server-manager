package server

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
)

const (
	maxReasonBytes   = 120
	maxBanEntryBytes = 64
	// bansSection is the list of private.cfg OpenTTD loads its ban list from.
	// As the processes run with -x, only the manager ever writes it.
	bansSection = "bans"

	banlistCommand = "banlist"
	// notBannedPrefix starts the answer of "unban" to an unknown address.
	notBannedPrefix = "Invalid list index or IP not in ban-list"
)

// BansChangedData is the payload of "server.bans_changed".
type BansChangedData struct {
	Bans []string `json:"bans"` // never nil
}

// consoleRefusals start the lines with which the OpenTTD console turns a
// moderation command down. The generic refusalMarkers do not do here: moving a
// client prints chat lines with player and company names.
var consoleRefusals = []struct {
	prefix string
	kind   error
}{
	{"Invalid client-id", ErrNotFound},
	{"Invalid client ID", ErrNotFound}, // kick and ban before 15.0-beta3 and JGRPP 0.67.1
	{"Client not found", ErrNotFound},
	{"Company does not exist", ErrNotFound},
	{"The given client-id is not a valid number", ErrInvalidInput},
	{"The given company-id is not a valid number", ErrInvalidInput},
	{"Maximum kick message length", ErrInvalidInput},
	{"You can not ", ErrConflict}, // kick or ban yourself
	{"You cannot ", ErrConflict},  // move the server, to an AI company, nowhere
	{"Cannot remove company", ErrConflict},
	{"Company is owned by an AI", ErrConflict},
	{notBannedPrefix, ErrNotFound},
	{"Command '", ErrConflict}, // unknown command
}

// openttdError is a moderation command OpenTTD turned down.
type openttdError struct {
	kind error
	line string
}

func (e *openttdError) Error() string {
	kind := "conflict"
	switch e.kind {
	case ErrNotFound:
		kind = "not found"
	case ErrInvalidInput:
		kind = "invalid input"
	}
	return kind + ": OpenTTD: " + e.line
}

func (e *openttdError) Unwrap() error { return e.kind }

// notBannedError is an Unban of an entry no ban list has.
type notBannedError struct{ entry string }

func (e *notBannedError) Error() string { return fmt.Sprintf("not found: %q is not banned", e.entry) }

func (e *notBannedError) Unwrap() error { return ErrNotFound }

// unknownCompanyError is a request for a company the running game does not have.
type unknownCompanyError struct{ id uint8 }

func (e *unknownCompanyError) Error() string {
	return fmt.Sprintf("not found: company %d does not exist", e.id)
}

func (e *unknownCompanyError) Unwrap() error { return ErrNotFound }

// coversManager reports whether banning an address or range would shut out the
// manager: OpenTTD applies its ban list to the admin port too. A range of zero
// bits is a single host to OpenTTD.
func coversManager(entry string) bool {
	own := netip.MustParseAddr(adminHost)
	if prefix, err := netip.ParsePrefix(entry); err == nil {
		if prefix.Bits() == 0 {
			return prefix.Addr().Unmap() == own
		}
		return prefix.Contains(own)
	}
	addr, err := netip.ParseAddr(entry)
	return err == nil && addr.Unmap() == own
}

// consoleLine strips what surrounds the text of a line of rcon output.
func consoleLine(l admin.RconLine) string {
	return strings.TrimSpace(strings.TrimLeft(l.Output, directionMarks))
}

// moderate runs a moderation command. A refusal by OpenTTD is an *openttdError.
func (m *Manager) moderate(ctx context.Context, i *instance, client AdminClient, command string) ([]admin.RconLine, error) {
	if len(command) > admin.MaxRconCommandLength {
		return nil, fmt.Errorf("%w: command exceeds %d bytes", ErrInvalidInput, admin.MaxRconCommandLength)
	}
	ctx, cancel := context.WithTimeout(ctx, m.timing.CommandTimeout)
	defer cancel()
	lines, err := client.Rcon(ctx, command)
	if err != nil {
		return nil, rconError(i.id, err)
	}
	for _, l := range lines {
		text := consoleLine(l)
		for _, r := range consoleRefusals {
			if strings.HasPrefix(text, r.prefix) {
				return lines, &openttdError{kind: r.kind, line: text}
			}
		}
	}
	return lines, nil
}

// banlistEntry matches a line of "banlist", such as "  1) 192.0.2.55".
var banlistEntry = regexp.MustCompile(`^\d+\) (.+)$`)

// liveBans asks a running server for its ban list.
func (m *Manager) liveBans(ctx context.Context, i *instance, client AdminClient) ([]string, error) {
	lines, err := m.moderate(ctx, i, client, banlistCommand)
	if err != nil {
		return nil, fmt.Errorf("read ban list of server %s: %w", i.id, err)
	}
	var bans []string
	for _, l := range lines {
		if match := banlistEntry.FindStringSubmatch(consoleLine(l)); match != nil {
			bans = append(bans, strings.TrimSpace(match[1]))
		}
	}
	return bans, nil
}

// mergeBans concatenates ban lists without repetitions. It is never nil.
func mergeBans(lists ...[]string) []string {
	merged := []string{}
	seen := map[string]bool{}
	for _, list := range lists {
		for _, entry := range list {
			if entry = strings.TrimSpace(entry); entry != "" && !seen[entry] {
				seen[entry] = true
				merged = append(merged, entry)
			}
		}
	}
	return merged
}

// persistable reports whether an entry survives being written to a list section.
// OpenTTD accepts anything with a dot or a colon as an address on its console.
func persistable(entry string) bool {
	return entry != "" && !strings.ContainsRune("#;[", rune(entry[0])) && len(entry) <= 1000 &&
		utf8.ValidString(entry) && !strings.ContainsFunc(entry, unicode.IsControl)
}

// savedBans reads the ban list of private.cfg. The caller holds i.cfgMu.
func savedBans(i *instance) ([]string, error) {
	configs, err := loadConfigs(i.dir)
	if err != nil {
		return nil, fmt.Errorf("read ban list of server %s: %w", i.id, err)
	}
	return mergeBans(configs.Private.RawLines(bansSection)), nil
}

// saveBans replaces the ban list of private.cfg. An entry typed on the console
// that would shut out the manager is not made permanent. The caller holds
// i.cfgMu.
func (m *Manager) saveBans(ctx context.Context, i *instance, bans []string) error {
	configs, err := loadConfigs(i.dir)
	if err != nil {
		return fmt.Errorf("save ban list of server %s: %w", i.id, err)
	}
	kept := slices.DeleteFunc(slices.Clone(bans), func(entry string) bool {
		return !persistable(entry) || coversManager(entry)
	})
	if err := configs.Private.SetRawLines(bansSection, kept); err != nil {
		return fmt.Errorf("save ban list of server %s: %w", i.id, err)
	}
	if err := m.commit(ctx, i, configs, nil, nil); err != nil {
		return fmt.Errorf("save ban list of server %s: %w", i.id, err)
	}
	return nil
}

func (m *Manager) publishBans(i *instance, bans []string) {
	m.publish(i, events.TypeServerBansChanged, BansChangedData{Bans: slices.Clone(bans)})
}

// banSession returns the admin client through which a change of the ban list
// has to be applied, nil if there is no process that would need it.
func (i *instance) banSession() (AdminClient, error) {
	x, client := i.activeRun()
	if x != nil && client == nil {
		// It may have read private.cfg already.
		return nil, fmt.Errorf("%w: server %s cannot be told about the ban list yet", ErrAdminUnavailable, i.id)
	}
	return client, nil
}

func validateClientID(clientID uint32) error {
	if clientID == 0 || clientID == admin.ServerClientID {
		return fmt.Errorf("%w: client id %d is not a player", ErrInvalidInput, clientID)
	}
	return nil
}

// validateReason returns the trimmed reason of a kick or ban.
func validateReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	switch {
	case len(reason) > maxReasonBytes:
		return "", fmt.Errorf("%w: reason exceeds %d bytes", ErrInvalidInput, maxReasonBytes)
	case !utf8.ValidString(reason) || strings.ContainsFunc(reason, unicode.IsControl):
		return "", fmt.Errorf("%w: reason contains control characters or invalid UTF-8", ErrInvalidInput)
	case strings.HasSuffix(reason, `\`):
		// It would escape the closing quote.
		return "", fmt.Errorf("%w: reason must not end with a backslash", ErrInvalidInput)
	}
	return reason, nil
}

func withReason(command, reason string) string {
	if reason == "" {
		return command
	}
	return command + " " + consoleQuote(reason)
}

func reasonSuffix(reason string) string {
	if reason == "" {
		return ""
	}
	return ": " + reason
}

// playerLabel names a client for the activity log.
func (i *instance) playerLabel(clientID uint32) string {
	i.mu.Lock()
	defer i.mu.Unlock()
	if p, ok := i.live.players[clientID]; ok && p.Name != "" {
		return fmt.Sprintf("%s (client #%d)", p.Name, clientID)
	}
	return fmt.Sprintf("client #%d", clientID)
}

// playerSession is what the commands on a running server start with.
func (m *Manager) playerSession(id string) (*instance, AdminClient, error) {
	i, err := m.lookup(id)
	if err != nil {
		return nil, nil, err
	}
	if m.isClosing() {
		return nil, nil, errShuttingDown
	}
	client, _, err := i.adminSession()
	if err != nil {
		return nil, nil, err
	}
	return i, client, nil
}

// KickPlayer disconnects a client of a running server.
func (m *Manager) KickPlayer(ctx context.Context, id string, clientID uint32, reason string) error {
	if err := validateClientID(clientID); err != nil {
		return err
	}
	reason, err := validateReason(reason)
	if err != nil {
		return err
	}
	i, client, err := m.playerSession(id)
	if err != nil {
		return err
	}
	label := i.playerLabel(clientID)
	if _, err := m.moderate(ctx, i, client, withReason(fmt.Sprintf("kick %d", clientID), reason)); err != nil {
		return fmt.Errorf("kick client %d of server %s: %w", clientID, id, err)
	}
	m.record(ctx, id, noteFrom(ctx, activity.ActionPlayerKicked, "Kicked "+label+reasonSuffix(reason)))
	return nil
}

// BanPlayer bans the address of a client of a running server, which disconnects
// everybody using it, and saves the ban list. It returns the banned address,
// empty if it could not be told. A player connecting from the address of the
// manager cannot be banned, only kicked.
func (m *Manager) BanPlayer(ctx context.Context, id string, clientID uint32, reason string) (string, error) {
	if err := validateClientID(clientID); err != nil {
		return "", err
	}
	reason, err := validateReason(reason)
	if err != nil {
		return "", err
	}
	var note activityNote
	defer func() { m.record(ctx, id, note) }() // after cfgMu is released
	i, release, err := m.lockForChange(ctx, id)
	if err != nil {
		return "", err
	}
	defer release()
	client, _, err := i.adminSession()
	if err != nil {
		return "", err
	}

	// The ban disconnects the player, so look them up first.
	label := i.playerLabel(clientID)
	i.mu.Lock()
	host := i.live.players[clientID].Hostname
	i.mu.Unlock()
	if coversManager(host) {
		return "", fmt.Errorf("%w: client %d connects from %s, which the manager needs itself; kick them instead",
			ErrConflict, clientID, host)
	}
	before, err := m.liveBans(ctx, i, client)
	if err != nil {
		return "", err
	}
	if _, err := m.moderate(ctx, i, client, withReason(fmt.Sprintf("ban %d", clientID), reason)); err != nil {
		return "", fmt.Errorf("ban client %d of server %s: %w", clientID, id, err)
	}
	note = noteFrom(ctx, activity.ActionPlayerBanned, "Banned "+label+reasonSuffix(reason))

	// The ban is in effect: save it even if the caller has left.
	ctx = context.WithoutCancel(ctx)
	after, listErr := m.liveBans(ctx, i, client)
	address := bannedAddress(host, before, after)
	if listErr != nil {
		address = host
	}
	saved, err := savedBans(i)
	if err != nil {
		return address, fmt.Errorf("client %d is banned until the next restart: %w", clientID, err)
	}
	bans := mergeBans(saved, after, []string{address})
	if err := m.saveBans(ctx, i, bans); err != nil {
		return address, fmt.Errorf("client %d is banned until the next restart: %w", clientID, err)
	}
	m.publishBans(i, bans)
	if listErr != nil {
		if address == "" {
			return "", fmt.Errorf("client %d is banned until the next restart: %w", clientID, listErr)
		}
		m.logger.Warn("read ban list after a ban", "serverId", id, "error", listErr)
	}
	return address, nil
}

// bannedAddress finds the address a ban added: that of the player, or else the
// only new entry of the list.
func bannedAddress(host string, before, after []string) string {
	if host != "" && slices.Contains(after, host) {
		return host
	}
	added := slices.DeleteFunc(slices.Clone(after), func(entry string) bool { return slices.Contains(before, entry) })
	if len(added) == 1 {
		return added[0]
	}
	return ""
}

func validateAddress(ip string) (string, error) {
	ip = strings.TrimSpace(ip)
	if addr, err := netip.ParseAddr(ip); err == nil {
		// A zone may contain anything.
		if addr.Zone() == "" {
			return ip, nil
		}
	} else if _, err := netip.ParsePrefix(ip); err == nil {
		return ip, nil
	}
	return "", fmt.Errorf("%w: %q is not an IP address or CIDR range", ErrInvalidInput, ip)
}

// BanIP bans an address or range, on the running server and in private.cfg, or
// only the latter if the server is stopped. It returns the ban list.
func (m *Manager) BanIP(ctx context.Context, id, ip, reason string) ([]string, error) {
	ip, err := validateAddress(ip)
	if err != nil {
		return nil, err
	}
	if coversManager(ip) {
		return nil, fmt.Errorf("%w: banning %s would cut the manager off from the server", ErrInvalidInput, ip)
	}
	reason, err = validateReason(reason)
	if err != nil {
		return nil, err
	}
	var note activityNote
	defer func() { m.record(ctx, id, note) }() // after cfgMu is released
	i, release, err := m.lockForChange(ctx, id)
	if err != nil {
		return nil, err
	}
	defer release()
	client, err := i.banSession()
	if err != nil {
		return nil, err
	}
	// Read first: nothing is banned if the list could not be saved anyway.
	saved, err := savedBans(i)
	if err != nil {
		return nil, err
	}
	banned := noteFrom(ctx, activity.ActionPlayerBanned, "Banned "+ip+reasonSuffix(reason))
	var live []string
	if client != nil {
		if _, err := m.moderate(ctx, i, client, withReason("ban "+ip, reason)); err != nil {
			return nil, fmt.Errorf("ban %s on server %s: %w", ip, id, err)
		}
		note = banned // in effect, whatever happens to the file
		ctx = context.WithoutCancel(ctx)
		if live, err = m.liveBans(ctx, i, client); err != nil {
			m.logger.Warn("read ban list after a ban", "serverId", id, "error", err)
		}
	}
	bans := mergeBans(saved, live, []string{ip})
	if err := m.saveBans(ctx, i, bans); err != nil {
		return nil, err
	}
	note = banned
	m.publishBans(i, bans)
	return bans, nil
}

func validateBanEntry(ip string) (string, error) {
	ip = strings.TrimSpace(ip)
	forbidden := func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune(`"';`, r)
	}
	if ip == "" || len(ip) > maxBanEntryBytes || !utf8.ValidString(ip) || strings.ContainsFunc(ip, forbidden) {
		return "", fmt.Errorf("%w: not an entry of a ban list", ErrInvalidInput)
	}
	return ip, nil
}

// Unban removes an entry of the ban list, from the running server and from
// private.cfg. It returns the remaining list.
func (m *Manager) Unban(ctx context.Context, id, ip string) ([]string, error) {
	ip, err := validateBanEntry(ip)
	if err != nil {
		return nil, err
	}
	var note activityNote
	defer func() { m.record(ctx, id, note) }() // after cfgMu is released
	i, release, err := m.lockForChange(ctx, id)
	if err != nil {
		return nil, err
	}
	defer release()
	client, err := i.banSession()
	if err != nil {
		return nil, err
	}
	saved, err := savedBans(i)
	if err != nil {
		return nil, err
	}
	var live []string
	if client != nil {
		if live, err = m.liveBans(ctx, i, client); err != nil {
			return nil, err
		}
	}
	isIP := func(entry string) bool { return entry == ip }
	inLive := slices.Contains(live, ip)
	if !inLive && !slices.Contains(saved, ip) {
		return nil, &notBannedError{ip}
	}
	// "unban" takes a number that is not in the list as a position in it, which
	// would lift the ban of somebody else.
	_, numberErr := strconv.ParseUint(ip, 10, 64)
	if client != nil && (inLive || numberErr != nil) {
		// A hand edited private.cfg can make OpenTTD list an entry twice, and
		// "unban" removes one at a time.
		listed := 0
		for _, entry := range live {
			if isIP(entry) {
				listed++
			}
		}
		for range max(listed, 1) {
			_, err := m.moderate(ctx, i, client, "unban "+ip)
			var refused *openttdError
			unknown := errors.As(err, &refused) && strings.HasPrefix(refused.line, notBannedPrefix)
			if err != nil && (inLive || !unknown) {
				return nil, fmt.Errorf("unban %s on server %s: %w", ip, id, err)
			}
			ctx = context.WithoutCancel(ctx)
		}
	}
	remaining := slices.DeleteFunc(slices.Clone(saved), isIP)
	if err := m.saveBans(ctx, i, remaining); err != nil {
		return nil, err
	}
	bans := mergeBans(remaining, slices.DeleteFunc(live, isIP))
	note = noteFrom(ctx, activity.ActionPlayerUnbanned, "Unbanned "+ip)
	m.publishBans(i, bans)
	return bans, nil
}

// ListBans returns the ban list of a server: what private.cfg holds and, if the
// server runs, what was banned on its console. It is never nil unless there is
// an error.
func (m *Manager) ListBans(ctx context.Context, id string) ([]string, error) {
	i, release, err := m.lockConfig(id)
	if err != nil {
		return nil, err
	}
	defer release()
	saved, err := savedBans(i)
	if err != nil {
		return nil, err
	}
	_, client := i.activeRun()
	if client == nil {
		return saved, nil
	}
	live, err := m.liveBans(ctx, i, client)
	if err != nil {
		return nil, err
	}
	return mergeBans(saved, live), nil
}

// MovePlayer moves a client to a company, given by its zero based ID, or to the
// spectators (admin.CompanySpectator).
func (m *Manager) MovePlayer(ctx context.Context, id string, clientID uint32, companyID uint8) error {
	if err := validateClientID(clientID); err != nil {
		return err
	}
	if companyID != admin.CompanySpectator && companyID >= maxCompanies {
		return fmt.Errorf("%w: company id must be below %d, or %d for spectators",
			ErrInvalidInput, maxCompanies, admin.CompanySpectator)
	}
	i, client, err := m.playerSession(id)
	if err != nil {
		return err
	}
	// The console counts companies from one, but knows the spectators by the
	// same number as the admin port.
	console, target := int(companyID), "the spectators"
	label := i.playerLabel(clientID)
	if companyID != admin.CompanySpectator {
		console++
		i.mu.Lock()
		target = companyLabel(companyID, i.companyNameLocked(companyID))
		i.mu.Unlock()
	}
	if _, err := m.moderate(ctx, i, client, fmt.Sprintf("move %d %d", clientID, console)); err != nil {
		return fmt.Errorf("move client %d of server %s: %w", clientID, id, err)
	}
	m.record(ctx, id, noteFrom(ctx, activity.ActionPlayerMoved, "Moved "+label+" to "+target))
	return nil
}

// companyPlayers snapshots the clients connected to a company, sorted by client
// ID and without the server. known tells whether the game has the company at
// all, isAI whether it belongs to an AI.
func (i *instance) companyPlayers(companyID uint8) (clients []uint32, known, isAI bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	c, known := i.live.companies[companyID]
	if !known {
		return nil, false, false
	}
	for clientID, p := range i.live.players {
		if p.CompanyID == companyID && clientID != 0 && clientID != admin.ServerClientID {
			clients = append(clients, clientID)
		}
	}
	slices.Sort(clients)
	return clients, true, c.IsAI
}

// vanishedPlayer reports whether OpenTTD turned a move down because the client
// has left, or is already where it was to go, in the meantime.
func vanishedPlayer(err error) bool {
	var refused *openttdError
	if !errors.As(err, &refused) {
		return false
	}
	return strings.HasPrefix(refused.line, "Invalid client-id") ||
		strings.HasPrefix(refused.line, "Client not found") ||
		strings.HasPrefix(refused.line, "You cannot move someone")
}

// moveToSpectators moves clients to the spectators, one after the other. Those
// that disconnected on the way are skipped. It returns how many were moved.
func (m *Manager) moveToSpectators(ctx context.Context, i *instance, client AdminClient, clients []uint32) (int, error) {
	moved := 0
	for _, clientID := range clients {
		label := i.playerLabel(clientID)
		_, err := m.moderate(ctx, i, client, fmt.Sprintf("move %d %d", clientID, admin.CompanySpectator))
		if vanishedPlayer(err) {
			continue
		}
		if err != nil {
			return moved, fmt.Errorf("move client %d of server %s: %w", clientID, i.id, err)
		}
		moved++
		m.record(ctx, i.id, noteFrom(ctx, activity.ActionPlayerMoved, "Moved "+label+" to the spectators"))
	}
	return moved, nil
}

// EvictCompanyPlayers moves every player of a company, given by its zero based
// ID, to the spectators. It returns how many were moved. AI companies have no
// players to move, and are refused.
func (m *Manager) EvictCompanyPlayers(ctx context.Context, id string, companyID uint8) (int, error) {
	if companyID >= maxCompanies {
		return 0, fmt.Errorf("%w: company id must be below %d", ErrInvalidInput, maxCompanies)
	}
	i, client, err := m.playerSession(id)
	if err != nil {
		return 0, err
	}
	clients, known, isAI := i.companyPlayers(companyID)
	switch {
	case !known:
		return 0, &unknownCompanyError{companyID}
	case isAI:
		return 0, fmt.Errorf("%w: company %d is owned by an AI", ErrConflict, companyID)
	case len(clients) == 0:
		return 0, nil
	}
	return m.moveToSpectators(ctx, i, client, clients)
}

// ResetCompany removes a company, given by its zero based ID. OpenTTD refuses
// while players are in it, and for AI companies. With force the players of the
// company are moved to the spectators first.
func (m *Manager) ResetCompany(ctx context.Context, id string, companyID uint8, force bool) error {
	if companyID >= maxCompanies {
		return fmt.Errorf("%w: company id must be below %d", ErrInvalidInput, maxCompanies)
	}
	i, client, err := m.playerSession(id)
	if err != nil {
		return err
	}
	if force {
		// An unknown or AI company is left to OpenTTD to refuse.
		if clients, known, isAI := i.companyPlayers(companyID); known && !isAI && len(clients) > 0 {
			if _, err := m.moveToSpectators(ctx, i, client, clients); err != nil {
				return fmt.Errorf("reset company %d of server %s: %w", companyID, id, err)
			}
		}
	}
	i.mu.Lock()
	label := companyLabel(companyID, i.companyNameLocked(companyID))
	i.mu.Unlock()
	if _, err := m.moderate(ctx, i, client, fmt.Sprintf("reset_company %d", int(companyID)+1)); err != nil {
		return fmt.Errorf("reset company %d of server %s: %w", companyID, id, err)
	}
	m.record(ctx, id, noteFrom(ctx, activity.ActionCompanyReset, "Reset "+label))
	return nil
}
