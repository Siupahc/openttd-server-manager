package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"openttd-server-manager/internal/activity"
	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
	"openttd-server-manager/internal/stats"
)

const (
	adminHost = "127.0.0.1"
	// setupTimeout bounds the subscriptions right after connecting.
	setupTimeout = 10 * time.Second
	// directionMarks are the invisible characters OpenTTD puts in front of
	// console lines (LRM U+200E and RLM U+200F).
	directionMarks = "\u200e\u200f"
)

// bridge keeps an admin session to a running process and translates its events,
// until the process exits or a stop is requested.
func (m *Manager) bridge(i *instance, x *execution, password string) {
	defer close(x.bridgeDone)
	cfg := admin.Config{
		Addr:        net.JoinHostPort(adminHost, strconv.Itoa(i.adminPort)),
		Password:    password,
		EventBuffer: adminEventBuffer,
		Logger:      m.logger.With("serverId", i.id),
	}
	windowEnd := time.Now().Add(m.timing.AdminConnectWindow)
	connectedBefore, warned := false, false
	failures := 0
	for !i.over(x) {
		client, err := m.dial(x.ctx, cfg)
		if err == nil && m.session(i, x, client) {
			connectedBefore, failures = true, 0
		}
		if i.over(x) {
			return
		}

		delay := m.timing.AdminRetryInterval
		switch {
		case connectedBefore:
			delay = m.timing.ReconnectBackoff[min(failures, len(m.timing.ReconnectBackoff)-1)]
			failures++
		case time.Now().After(windowEnd):
			delay = m.timing.AdminSlowRetry
			if !warned {
				warned = true
				m.reportUnreachable(i, x, err)
			}
		}
		if err != nil {
			m.logger.Debug("admin port not reachable", "serverId", i.id, "retryIn", delay, "error", err)
		}
		select {
		case <-x.exited:
			return
		case <-x.ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

// reportUnreachable notes that the server is taking unusually long to accept us.
func (m *Manager) reportUnreachable(i *instance, x *execution, cause error) {
	message := "admin port not reachable yet, still trying"
	if errors.Is(cause, admin.ErrAuthFailed) {
		message = "admin port rejects our password, still trying"
	}
	m.logger.Warn(message, "serverId", i.id, "error", cause)
	m.systemLog(i, "Warning: "+message)
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.run == x && i.state == StateStarting {
		i.lastError = message
		m.publishStateLocked(i)
	}
}

// session subscribes to a fresh admin connection and consumes it until it ends.
// It reports whether the session became usable.
func (m *Manager) session(i *instance, x *execution, client AdminClient) bool {
	closeClient := func() {
		if err := client.Close(); err != nil {
			m.logger.Debug("close admin client", "serverId", i.id, "error", err)
		}
	}
	defer closeClient()
	defer context.AfterFunc(x.ctx, closeClient)()

	if err := m.subscribe(x.ctx, i, client); err != nil {
		m.logger.Warn("set up admin session", "serverId", i.id, "error", err)
		return false
	}
	// From here on the process output is redundant.
	x.mirrored.Store(true)
	defer x.mirrored.Store(false)

	welcome := client.Welcome()
	i.mu.Lock()
	if i.run != x || x.stopRequested {
		i.mu.Unlock()
		return false
	}
	x.client = client
	i.state, i.lastError = StateRunning, ""
	i.live.adminConnected = true
	i.applyWelcomeLocked(welcome)
	m.publishStateLocked(i)
	i.mu.Unlock()
	m.logger.Info("admin port connected", "serverId", i.id, "openttd", welcome.Version)

	m.poll(x.ctx, i, client)
	welcomed := false
	for event := range client.Events() {
		if w, ok := event.(admin.WelcomeEvent); ok {
			// The first one repeats what we applied above; later ones announce
			// another game.
			if welcomed {
				m.onNewMap(i, x, w.WelcomeInfo)
				m.poll(x.ctx, i, client)
			}
			welcomed = true
			continue
		}
		m.onAdminEvent(i, x, client, event)
	}

	x.mirrored.Store(false)
	i.mu.Lock()
	x.client = nil
	lost := i.run == x && !x.stopRequested
	if i.run == x {
		i.live.adminConnected = false
	}
	i.mu.Unlock()
	if !lost {
		return true
	}
	// A process that is exiting closes the session just before it is reaped;
	// give that a moment before calling the connection lost.
	select {
	case <-x.exited:
		return true
	case <-x.ctx.Done():
		return true
	case <-time.After(m.timing.AdminRetryInterval):
	}
	m.systemLog(i, "Admin connection lost, reconnecting")
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.run == x && !x.stopRequested {
		m.publishStateLocked(i)
	}
	return true
}

// subscribe asks for the updates we follow. The ping makes sure the server has
// processed the subscriptions.
func (m *Manager) subscribe(ctx context.Context, i *instance, client AdminClient) error {
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	for _, s := range []struct {
		typ  admin.UpdateType
		freq admin.UpdateFrequency
	}{
		{admin.UpdateConsole, admin.FrequencyAutomatic},
		{admin.UpdateClientInfo, admin.FrequencyAutomatic},
		{admin.UpdateDate, admin.FrequencyDaily},
		{admin.UpdateCompanyInfo, admin.FrequencyAutomatic},
		{admin.UpdateCompanyEconomy, admin.FrequencyMonthly},
		{admin.UpdateCompanyStats, admin.FrequencyMonthly},
		{admin.UpdateChat, admin.FrequencyAutomatic},
	} {
		if err := client.Subscribe(ctx, s.typ, s.freq); err != nil {
			return err
		}
	}
	// Only the statistics need the commands, so that a server without them works.
	if err := client.Subscribe(ctx, admin.UpdateCmdLogging, admin.FrequencyAutomatic); err != nil {
		m.logger.Warn("follow the commands of players", "serverId", i.id, "error", err)
	}
	return client.Ping(ctx, 1)
}

// poll asks for the current players, date and companies. The date comes before
// the economy, whose snapshots are filed under it.
func (m *Manager) poll(ctx context.Context, i *instance, client AdminClient) {
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	if err := errors.Join(
		client.Poll(ctx, admin.UpdateClientInfo, admin.PollAll),
		client.Poll(ctx, admin.UpdateDate, 0),
		pollCompanies(ctx, client),
	); err != nil {
		// The session is most likely ending, which the event stream tells.
		m.logger.Debug("poll admin port", "serverId", i.id, "error", err)
	}
}

// Bounds of the exponents of map_x and map_y that mapSize accepts.
const (
	minMapExponent = 6
	maxMapExponent = 20
)

// mapSize returns the dimensions of the map a welcome announces, in tiles. The
// welcome carries them as 16 bits, which wrap to zero for the 65536 tiles of
// the biggest maps JGRPP makes; the width or height is then taken from the
// settings of the server, which are what the map was generated with. A loaded
// savegame may differ from them, which a zero width can no longer tell.
func mapSize(w admin.WelcomeInfo, config ConfigSummary) (width, height uint32) {
	width, height = uint32(w.MapWidth), uint32(w.MapHeight)
	if exp := config.MapX; width == 0 && exp >= minMapExponent && exp <= maxMapExponent {
		width = uint32(1) << exp
	}
	if exp := config.MapY; height == 0 && exp >= minMapExponent && exp <= maxMapExponent {
		height = uint32(1) << exp
	}
	return width, height
}

func (i *instance) applyWelcomeLocked(w admin.WelcomeInfo) {
	i.live.version = w.Version
	width, height := mapSize(w, i.config)
	i.live.mapWidth, i.live.mapHeight = width, height
	i.live.landscape = w.Landscape.String()
	i.live.gameDate = admin.FormatDate(w.StartDate)
	// Pausing is announced as it happens; a game that starts paused says so on
	// the console right after its welcome.
	i.live.paused = false
	i.live.players = map[uint32]Player{}
	// The date and the companies are polled again. The welcome only knows the
	// date the map was made for, so the recording waits for the real one.
	i.live.game = stats.Game{
		Seed: w.Seed, StartDay: w.StartDate, MapWidth: width, MapHeight: height, Landscape: i.live.landscape,
	}
	i.live.dated = false
	i.clearCompaniesLocked()
}

// onNewMap handles the welcome of a new or loaded game.
func (m *Manager) onNewMap(i *instance, x *execution, w admin.WelcomeInfo) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.run != x {
		return
	}
	i.applyWelcomeLocked(w)
	m.publishStateLocked(i)
	m.publishPlayersLocked(i)
	m.publishCompaniesLocked(i)
}

func (m *Manager) onAdminEvent(i *instance, x *execution, client AdminClient, event admin.Event) {
	if e, ok := event.(admin.ConsoleEvent); ok {
		line := strings.TrimLeft(e.Message, directionMarks)
		m.appendLog(i, events.TypeServerConsole, SourceConsole, e.Origin, line)
		m.reportSaved(i, line)
		if paused, ok := pauseNotice(line); ok {
			m.setPaused(i, x, paused)
		}
		return
	}
	for _, note := range m.applyAdminEvent(i, x, event) {
		m.record(x.ctx, i.id, note)
	}
	if _, ok := event.(admin.CompanyNewEvent); ok {
		m.goBackground(func() {
			ctx, cancel := context.WithTimeout(x.ctx, setupTimeout)
			defer cancel()
			if err := pollCompanies(ctx, client); err != nil {
				m.logger.Debug("poll new company", "serverId", i.id, "error", err)
			}
		})
	}
}

// applyAdminEvent updates the live state and returns what to add to the
// activity log, which must not be written while i.mu is held.
func (m *Manager) applyAdminEvent(i *instance, x *execution, event admin.Event) []activityNote {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.run != x {
		return nil
	}
	switch e := event.(type) {
	case admin.DateEvent:
		i.live.day = e.Date
		if !i.live.dated && i.live.game != (stats.Game{}) {
			i.live.dated = true
			m.stats.OpenGame(i.id, i.live.game, e.Date)
		}
		if date := e.String(); date != i.live.gameDate {
			i.live.gameDate = date
			m.publish(i, events.TypeServerDateChanged, DateData{GameDate: date})
			// Time is ticking, so whatever paused the game has let go of it. This
			// keeps the state right when a notice was missed.
			if i.live.paused {
				i.live.paused = false
				m.publishStateLocked(i)
			}
		}
	case admin.ClientInfoEvent:
		m.setPlayerLocked(i, Player{
			ClientID:  e.ClientID,
			Name:      e.Name,
			CompanyID: e.CompanyID,
			JoinDate:  i.joinDate(e.JoinDate),
			Hostname:  e.Hostname,
		})
	case admin.ClientUpdateEvent:
		p := i.live.players[e.ClientID]
		p.ClientID, p.Name, p.CompanyID = e.ClientID, e.Name, e.CompanyID
		m.setPlayerLocked(i, p)
	// Joining and leaving are only announced as they happen, unlike the client
	// list, which is also polled.
	case admin.ClientJoinEvent:
		if p, ok := i.live.players[e.ClientID]; ok {
			return []activityNote{{p.Name, activity.ActionPlayerJoined, p.Name + " joined the game"}}
		}
	case admin.ClientQuitEvent:
		if p, ok := m.removePlayerLocked(i, e.ClientID); ok {
			return []activityNote{{p.Name, activity.ActionPlayerLeft, p.Name + " left the game"}}
		}
	case admin.ClientErrorEvent:
		if p, ok := m.removePlayerLocked(i, e.ClientID); ok {
			summary := fmt.Sprintf("%s was disconnected: %s", p.Name, e.ErrorCode)
			return []activityNote{{p.Name, activity.ActionPlayerLeft, summary}}
		}
	case admin.NewGameEvent:
		clear(i.live.players)
		i.clearCompaniesLocked()
		// Nothing belongs to a known game until the welcome of the next one.
		i.live.game, i.live.dated = stats.Game{}, false
		m.publishPlayersLocked(i)
		m.publishCompaniesLocked(i)
	case admin.CompanyNewEvent, admin.CompanyInfoEvent, admin.CompanyUpdateEvent,
		admin.CompanyRemoveEvent, admin.CompanyEconomyEvent, admin.CompanyStatsEvent:
		return m.onCompanyEventLocked(i, e)
	case admin.CommandEvent:
		m.recordCommandLocked(i, e)
	case admin.ChatEvent:
		m.onChatLocked(i, e)
	}
	return nil
}

// joinDate formats the date a client joined. It is an economy date, which in
// wallclock mode counts years of 360 days.
func (i *instance) joinDate(date uint32) string {
	if i.config.Wallclock {
		return admin.FormatEconDate(date)
	}
	return admin.FormatDate(date)
}

func (m *Manager) setPlayerLocked(i *instance, p Player) {
	// The dedicated server lists itself as a client; it is not a player.
	if p.ClientID == admin.ServerClientID {
		return
	}
	old, known := i.live.players[p.ClientID]
	if known && old == p {
		return
	}
	i.live.players[p.ClientID] = p
	m.publishPlayersLocked(i)
	moved := !known || old.CompanyID != p.CompanyID
	if moved && (i.knownCompanyLocked(p.CompanyID) || known && i.knownCompanyLocked(old.CompanyID)) {
		m.publishCompaniesLocked(i)
	}
}

// removePlayerLocked removes a player and returns them, if known.
func (m *Manager) removePlayerLocked(i *instance, id uint32) (Player, bool) {
	p, ok := i.live.players[id]
	if !ok {
		return Player{}, false
	}
	delete(i.live.players, id)
	m.publishPlayersLocked(i)
	if i.knownCompanyLocked(p.CompanyID) {
		m.publishCompaniesLocked(i)
	}
	return p, true
}
