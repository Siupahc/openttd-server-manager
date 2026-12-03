package server

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"openttd-server-manager/internal/events"
	"openttd-server-manager/internal/openttd/admin"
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

	if err := subscribe(x.ctx, client); err != nil {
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
		m.onAdminEvent(i, x, event)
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
func subscribe(ctx context.Context, client AdminClient) error {
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	for _, s := range []struct {
		typ  admin.UpdateType
		freq admin.UpdateFrequency
	}{
		{admin.UpdateConsole, admin.FrequencyAutomatic},
		{admin.UpdateClientInfo, admin.FrequencyAutomatic},
		{admin.UpdateDate, admin.FrequencyDaily},
	} {
		if err := client.Subscribe(ctx, s.typ, s.freq); err != nil {
			return err
		}
	}
	return client.Ping(ctx, 1)
}

// poll asks for the current players and date.
func (m *Manager) poll(ctx context.Context, i *instance, client AdminClient) {
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	if err := errors.Join(
		client.Poll(ctx, admin.UpdateClientInfo, admin.PollAll),
		client.Poll(ctx, admin.UpdateDate, 0),
	); err != nil {
		// The session is most likely ending, which the event stream tells.
		m.logger.Debug("poll admin port", "serverId", i.id, "error", err)
	}
}

func (i *instance) applyWelcomeLocked(w admin.WelcomeInfo) {
	i.live.version = w.Version
	i.live.mapWidth, i.live.mapHeight = w.MapWidth, w.MapHeight
	i.live.landscape = w.Landscape.String()
	i.live.gameDate = admin.FormatDate(w.StartDate)
	i.live.players = map[uint32]Player{}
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
}

func (m *Manager) onAdminEvent(i *instance, x *execution, event admin.Event) {
	if e, ok := event.(admin.ConsoleEvent); ok {
		line := strings.TrimLeft(e.Message, directionMarks)
		m.appendLog(i, events.TypeServerConsole, SourceConsole, e.Origin, line)
		m.reportSaved(i, line)
		return
	}

	i.mu.Lock()
	defer i.mu.Unlock()
	if i.run != x {
		return
	}
	switch e := event.(type) {
	case admin.DateEvent:
		if date := e.String(); date != i.live.gameDate {
			i.live.gameDate = date
			m.publish(i, events.TypeServerDateChanged, DateData{GameDate: date})
		}
	case admin.ClientInfoEvent:
		m.setPlayerLocked(i, Player{
			ClientID:  e.ClientID,
			Name:      e.Name,
			CompanyID: e.CompanyID,
			JoinDate:  admin.FormatDate(e.JoinDate),
		})
	case admin.ClientUpdateEvent:
		p := i.live.players[e.ClientID]
		p.ClientID, p.Name, p.CompanyID = e.ClientID, e.Name, e.CompanyID
		m.setPlayerLocked(i, p)
	case admin.ClientQuitEvent:
		m.removePlayerLocked(i, e.ClientID)
	case admin.ClientErrorEvent:
		m.removePlayerLocked(i, e.ClientID)
	case admin.NewGameEvent:
		clear(i.live.players)
		m.publishPlayersLocked(i)
	}
}

func (m *Manager) setPlayerLocked(i *instance, p Player) {
	// The dedicated server lists itself as a client; it is not a player.
	if p.ClientID == admin.ServerClientID {
		return
	}
	if old, ok := i.live.players[p.ClientID]; ok && old == p {
		return
	}
	i.live.players[p.ClientID] = p
	m.publishPlayersLocked(i)
}

func (m *Manager) removePlayerLocked(i *instance, id uint32) {
	if _, ok := i.live.players[id]; !ok {
		return
	}
	delete(i.live.players, id)
	m.publishPlayersLocked(i)
}
