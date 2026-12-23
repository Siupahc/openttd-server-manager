package stats

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"openttd-server-manager/internal/openttd/admin"
)

const (
	// maxSnapshots is the number of snapshots kept per game. Beyond it, every
	// other one of the older half goes: the whole game stays covered, the more
	// coarsely the longer ago, while the last 25 years keep every month.
	maxSnapshots = 600
	// maxGames is the number of games kept per server.
	maxGames = 20
	// maxRewind is how many days a savegame may lie behind what was recorded and
	// still replace it: that is a restart from an autosave. Going back further is
	// a deliberate return to an old savegame, whose future is worth keeping.
	maxRewind = 2 * 365
	// newSnapshotAfter is how old the latest snapshot has to be for a report to
	// start a new one although the game date has not moved. With a standing
	// calendar every monthly report would else overwrite the only snapshot. It is
	// well above the time between the reports of one burst, and of the polls of a
	// reconnect.
	newSnapshotAfter = 5 * time.Second
)

// EconomyPoint is the economy of one company in a Snapshot.
type EconomyPoint struct {
	// LifeID tells the companies of a game apart that had the same CompanyID one
	// after the other.
	LifeID      int64               `json:"lifeId"`
	CompanyID   uint8               `json:"companyId"`
	Name        string              `json:"name"`
	Colour      uint8               `json:"colour"`
	Money       int64               `json:"money"`
	Loan        int64               `json:"loan"`
	Income      int64               `json:"income"` // of the current year
	Value       int64               `json:"value"`
	Performance uint16              `json:"performance"`
	Cargo       uint16              `json:"cargo"` // of the last finished quarter, saturates at 65535
	Vehicles    admin.VehicleCounts `json:"vehicles"`
	Stations    admin.VehicleCounts `json:"stations"`
}

// Snapshot is the economy of the companies at one game date.
type Snapshot struct {
	ID         int64          `json:"id"`
	GameDate   string         `json:"gameDate"` // YYYY-MM-DD
	RecordedAt time.Time      `json:"recordedAt"`
	Companies  []EconomyPoint `json:"companies"` // never nil, sorted by company ID
}

// GameInfo describes a recorded game.
type GameInfo struct {
	ID        int64     `json:"id"`
	FirstDate string    `json:"firstDate"` // of the snapshots, YYYY-MM-DD
	LastDate  string    `json:"lastDate"`
	Landscape string    `json:"landscape"`
	MapWidth  uint32    `json:"mapWidth"`
	MapHeight uint32    `json:"mapHeight"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Economy is the recorded economy of one game of a server.
type Economy struct {
	// GameID is 0 for a game nothing has been recorded of yet.
	GameID int64
	// CurrentID is the game played now, or played last: that of GameID, unless
	// another one was asked for.
	CurrentID int64
	Games     []GameInfo // with snapshots, last played first, never nil
	// Snapshots are those of the game GameID, oldest first, never nil.
	Snapshots []Snapshot
}

// EconomyUpdate tells what a write changed.
type EconomyUpdate struct {
	GameID int64 `json:"gameId"`
	// Reset is set if more changed than Snapshots tells, such as the game: what
	// was read before is out of date. Snapshots is empty then.
	Reset bool `json:"reset"`
	// Snapshots are the new and changed ones, oldest first, never nil.
	Snapshots []Snapshot `json:"snapshots"`
}

// OpenGame tells that a server runs a game that has reached a day. It has to be
// called for every new or loaded game, before anything else about it, and may be
// repeated. A game that was recorded before is continued. What was recorded of it
// after that day is replaced or, if that is a lot, kept as a game of its own.
func (r *Recorder) OpenGame(serverID string, game Game, day uint32) {
	r.enqueue(serverID, openOp{game, day})
}

// RecordEconomy records the economy of a company. A standing calendar is one that
// does not move, or so slowly that the reports of several months may be about the
// same day, see newSnapshotAfter.
func (r *Recorder) RecordEconomy(serverID string, day uint32, standing bool, c Company) {
	r.enqueue(serverID, economyOp{c, day, r.now(), standing})
}

// RefreshCompany updates a company that is part of the snapshot of that day.
func (r *Recorder) RefreshCompany(serverID string, day uint32, c Company) {
	r.enqueue(serverID, refreshOp{c, day})
}

// EndCompany tells that a company is gone. The next one with its ID is another.
func (r *Recorder) EndCompany(serverID string, day uint32, companyID uint8) {
	r.enqueue(serverID, endOp{companyID, day})
}

// cursor is where the recording of a server stands. It mirrors rows of the
// database, so it only changes together with them.
type cursor struct {
	open   bool // OpenGame was called
	game   Game
	gameID int64          // 0 until there is something to record
	day    uint32         // the latest one known
	lives  map[uint8]life // of the companies that exist, by company ID
	last   lastSnapshot
	count  int // snapshots of the game
}

type life struct {
	id     int64
	name   string
	colour uint8
	year   uint32
}

type lastSnapshot struct {
	id    int64 // 0: none
	day   uint32
	at    time.Time
	lives map[int64]bool // companies in it
}

func (c cursor) clone() cursor {
	c.lives = maps.Clone(c.lives)
	c.last.lives = maps.Clone(c.last.lives)
	return c
}

// writer applies one batch within a transaction.
type writer struct {
	tx       *sql.Tx
	serverID string
	now      time.Time
	cur      cursor

	touched int64 // the oldest snapshot written of the game; 0: none
	reset   bool
	added   bool          // a game, so that others may have to go
	update  EconomyUpdate // set by finish
}

type op interface {
	apply(ctx context.Context, w *writer) error
}

type (
	openOp struct {
		game Game
		day  uint32
	}
	economyOp struct {
		company  Company
		day      uint32
		at       time.Time
		standing bool
	}
	refreshOp struct {
		company Company
		day     uint32
	}
	endOp struct {
		companyID uint8
		day       uint32
	}
)

func (w *writer) exec(ctx context.Context, what, query string, args ...any) (sql.Result, error) {
	result, err := w.tx.ExecContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return result, nil
}

func (w *writer) insert(ctx context.Context, what, query string, args ...any) (int64, error) {
	result, err := w.exec(ctx, what, query, args...)
	if err != nil {
		return 0, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("%s: %w", what, err)
	}
	return id, nil
}

// querier is a database or a transaction.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// collect returns the rows of a query, which are closed before it returns.
func collect[T any](ctx context.Context, q querier, scan func(*sql.Rows) (T, error), query string, args ...any) (all []T, err error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		all = append(all, v)
	}
	return all, rows.Err()
}

func scanID(rows *sql.Rows) (int64, error) {
	var id int64
	err := rows.Scan(&id)
	return id, err
}

func (o openOp) apply(ctx context.Context, w *writer) error {
	if err := w.saveGame(ctx); err != nil {
		return err
	}
	previous := w.cur.gameID
	w.cur = cursor{open: true, game: o.game, day: o.day, lives: map[uint8]life{}}
	id, lastDay, err := w.findGame(ctx, o)
	if err != nil {
		return err
	}
	if id != 0 && lastDay > o.day {
		w.reset = true
		if lastDay-o.day > maxRewind {
			id, err = w.branch(ctx, id, o.day)
		} else {
			err = w.rewind(ctx, id, o.day)
		}
		if err != nil {
			return err
		}
	}
	if id == 0 || id != previous {
		w.reset = true
	}
	if w.reset {
		w.touched = 0 // of another game, or perhaps removed
	}
	w.cur.gameID = id
	if id == 0 {
		return nil
	}
	return w.loadCursor(ctx)
}

// findGame returns the timeline a game continues, 0 if there is none: the one
// played last, unless the day is far from where that one is and nearer to where
// another one ended.
func (w *writer) findGame(ctx context.Context, o openOp) (id int64, lastDay uint32, err error) {
	type timeline struct {
		id  int64
		day uint32
	}
	all, err := collect(ctx, w.tx, func(rows *sql.Rows) (timeline, error) {
		var t timeline
		err := rows.Scan(&t.id, &t.day)
		return t, err
	}, `SELECT id, last_day FROM stats_games
		WHERE server_id = ? AND seed = ? AND start_day = ? AND map_width = ? AND map_height = ? AND landscape = ?
		ORDER BY updated_at DESC, id DESC`,
		w.serverID, o.game.Seed, o.game.StartDay, o.game.MapWidth, o.game.MapHeight, o.game.Landscape)
	if err != nil {
		return 0, 0, fmt.Errorf("find game: %w", err)
	}
	if len(all) == 0 {
		return 0, 0, nil
	}
	distance := func(t timeline) uint32 { return max(t.day, o.day) - min(t.day, o.day) }
	found := all[0]
	if distance(found) > maxRewind {
		found = slices.MinFunc(all, func(a, b timeline) int { return cmp.Compare(distance(a), distance(b)) })
	}
	return found.id, found.day, nil
}

// rewind removes what a game recorded after a day.
func (w *writer) rewind(ctx context.Context, id int64, day uint32) error {
	for _, query := range []string{
		`DELETE FROM stats_snapshots WHERE game_id = ? AND day > ?`,
		`DELETE FROM stats_companies WHERE game_id = ? AND started_day > ?`,
		`UPDATE stats_companies SET ended_day = NULL WHERE game_id = ? AND ended_day > ?`,
	} {
		if _, err := w.exec(ctx, "rewind game", query, id, day); err != nil {
			return err
		}
	}
	_, err := w.exec(ctx, "rewind game", `UPDATE stats_games SET last_day = ? WHERE id = ?`, day, id)
	return err
}

// branch copies a game up to a day and returns the copy, 0 if there is nothing to
// copy.
func (w *writer) branch(ctx context.Context, from int64, day uint32) (int64, error) {
	snapshots, err := collect(ctx, w.tx, scanID,
		`SELECT id FROM stats_snapshots WHERE game_id = ? AND day <= ? ORDER BY id`, from, day)
	if err != nil {
		return 0, fmt.Errorf("branch game: %w", err)
	}
	if len(snapshots) == 0 {
		return 0, nil
	}
	id, err := w.insertGame(ctx, day)
	if err != nil {
		return 0, err
	}
	companies, err := collect(ctx, w.tx, scanID,
		`SELECT id FROM stats_companies WHERE game_id = ? AND started_day <= ? ORDER BY id`, from, day)
	if err != nil {
		return 0, fmt.Errorf("branch game: %w", err)
	}
	copies := make(map[int64]int64, len(companies))
	for _, old := range companies {
		if copies[old], err = w.insert(ctx, "branch company", `INSERT INTO stats_companies
			(game_id, company_id, name, colour, inaugurated_year, started_day, ended_day)
			SELECT ?, company_id, name, colour, inaugurated_year, started_day, CASE WHEN ended_day <= ? THEN ended_day END
			FROM stats_companies WHERE id = ?`, id, day, old); err != nil {
			return 0, err
		}
	}
	for _, old := range snapshots {
		snapshot, err := w.insert(ctx, "branch snapshot", `INSERT INTO stats_snapshots (game_id, day, recorded_at)
			SELECT ?, day, recorded_at FROM stats_snapshots WHERE id = ?`, id, old)
		if err != nil {
			return 0, err
		}
		inside, err := collect(ctx, w.tx, scanID, `SELECT company FROM stats_economy WHERE snapshot_id = ?`, old)
		if err != nil {
			return 0, fmt.Errorf("branch snapshot: %w", err)
		}
		for _, company := range inside {
			if _, err := w.exec(ctx, "branch economy", `INSERT INTO stats_economy
				(snapshot_id, company, money, loan, income, value, performance, cargo, trains, trucks, buses, planes, ships,
					rail_stations, truck_stops, bus_stops, airports, docks)
				SELECT ?, ?, money, loan, income, value, performance, cargo, trains, trucks, buses, planes, ships,
					rail_stations, truck_stops, bus_stops, airports, docks
				FROM stats_economy WHERE snapshot_id = ? AND company = ?`,
				snapshot, copies[company], old, company); err != nil {
				return 0, err
			}
		}
	}
	return id, nil
}

// insertGame adds the game of the cursor.
func (w *writer) insertGame(ctx context.Context, day uint32) (int64, error) {
	g, now := w.cur.game, w.now.UnixMilli()
	id, err := w.insert(ctx, "insert game", `INSERT INTO stats_games
		(server_id, seed, start_day, map_width, map_height, landscape, last_day, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		w.serverID, g.Seed, g.StartDay, g.MapWidth, g.MapHeight, g.Landscape, day, now, now)
	w.added = w.added || err == nil
	return id, err
}

// pruneGames removes the games played longest ago. It has to wait for the end of
// a batch, which may still read them.
func (w *writer) pruneGames(ctx context.Context) error {
	if !w.added {
		return nil
	}
	// The current one is spared whatever the clock says.
	_, err := w.exec(ctx, "prune games", `DELETE FROM stats_games WHERE server_id = ? AND id <> ? AND id NOT IN
		(SELECT id FROM stats_games WHERE server_id = ? ORDER BY updated_at DESC, id DESC LIMIT ?)`,
		w.serverID, w.cur.gameID, w.serverID, maxGames)
	return err
}

// loadCursor reads where the recording of an existing game stands.
func (w *writer) loadCursor(ctx context.Context) error {
	cur := &w.cur
	type row struct {
		company uint8
		life    life
	}
	open, err := collect(ctx, w.tx, func(rows *sql.Rows) (row, error) {
		var v row
		err := rows.Scan(&v.company, &v.life.id, &v.life.name, &v.life.colour, &v.life.year)
		return v, err
	}, `SELECT company_id, id, name, colour, inaugurated_year FROM stats_companies
		WHERE game_id = ? AND ended_day IS NULL ORDER BY id`, cur.gameID)
	if err != nil {
		return fmt.Errorf("load companies: %w", err)
	}
	for _, v := range open {
		cur.lives[v.company] = v.life
	}

	if err := w.tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM stats_snapshots WHERE game_id = ?`,
		cur.gameID).Scan(&cur.count); err != nil {
		return fmt.Errorf("count snapshots: %w", err)
	}
	if cur.count == 0 {
		return nil
	}
	var at int64
	if err := w.tx.QueryRowContext(ctx, `SELECT id, day, recorded_at FROM stats_snapshots
		WHERE game_id = ? ORDER BY id DESC LIMIT 1`, cur.gameID).Scan(&cur.last.id, &cur.last.day, &at); err != nil {
		return fmt.Errorf("load snapshot: %w", err)
	}
	cur.last.at = time.UnixMilli(at)
	inside, err := collect(ctx, w.tx, scanID, `SELECT company FROM stats_economy WHERE snapshot_id = ?`, cur.last.id)
	if err != nil {
		return fmt.Errorf("load snapshot: %w", err)
	}
	cur.last.lives = make(map[int64]bool, len(inside))
	for _, id := range inside {
		cur.last.lives[id] = true
	}
	return nil
}

func (o economyOp) apply(ctx context.Context, w *writer) error {
	if !w.cur.open {
		return nil
	}
	if w.cur.gameID == 0 {
		id, err := w.insertGame(ctx, o.day)
		if err != nil {
			return err
		}
		w.cur.gameID = id
	}
	w.cur.day = max(w.cur.day, o.day)
	l, err := w.liveCompany(ctx, o.company, o.day)
	if err != nil {
		return err
	}
	last := w.cur.last
	if last.id == 0 || last.day != o.day || o.standing && o.at.Sub(last.at) >= newSnapshotAfter {
		id, err := w.insert(ctx, "insert snapshot",
			`INSERT INTO stats_snapshots (game_id, day, recorded_at) VALUES (?, ?, ?)`,
			w.cur.gameID, o.day, o.at.UnixMilli())
		if err != nil {
			return err
		}
		w.cur.last = lastSnapshot{id: id, day: o.day, at: o.at, lives: map[int64]bool{}}
		w.cur.count++
	}
	return w.putPoint(ctx, l.id, o.company)
}

// liveCompany returns the life a company is in, starting one if needed.
func (w *writer) liveCompany(ctx context.Context, c Company, day uint32) (life, error) {
	l, known := w.cur.lives[c.ID]
	if known && l.name != "" && c.Name != "" && l.year != c.InauguratedYear {
		// It was replaced while nobody was watching.
		if err := (endOp{c.ID, day}).apply(ctx, w); err != nil {
			return life{}, err
		}
		known = false
	}
	if known {
		return w.describeCompany(ctx, l, c)
	}
	l = life{name: c.Name, colour: c.Colour, year: c.InauguratedYear}
	var err error
	l.id, err = w.insert(ctx, "insert company", `INSERT INTO stats_companies
		(game_id, company_id, name, colour, inaugurated_year, started_day) VALUES (?, ?, ?, ?, ?, ?)`,
		w.cur.gameID, c.ID, l.name, l.colour, l.year, day)
	if err != nil {
		return life{}, err
	}
	w.cur.lives[c.ID] = l
	return l, nil
}

// describeCompany keeps the description of a company up to date. A report of its
// economy may come before the description, and must not blank a known one.
func (w *writer) describeCompany(ctx context.Context, l life, c Company) (life, error) {
	described := life{id: l.id, name: c.Name, colour: c.Colour, year: c.InauguratedYear}
	if c.Name == "" || described == l {
		return l, nil
	}
	if _, err := w.exec(ctx, "update company",
		`UPDATE stats_companies SET name = ?, colour = ?, inaugurated_year = ? WHERE id = ?`,
		described.name, described.colour, described.year, described.id); err != nil {
		return life{}, err
	}
	w.cur.lives[c.ID] = described
	return described, nil
}

// putPoint sets the point of a company in the last snapshot.
func (w *writer) putPoint(ctx context.Context, company int64, c Company) error {
	v, s := c.Vehicles, c.Stations
	if _, err := w.exec(ctx, "write economy", `INSERT OR REPLACE INTO stats_economy
		(snapshot_id, company, money, loan, income, value, performance, cargo, trains, trucks, buses, planes, ships,
			rail_stations, truck_stops, bus_stops, airports, docks)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		w.cur.last.id, company, c.Money, c.Loan, c.Income, c.Value, c.Performance, c.Cargo,
		v.Trains, v.Trucks, v.Buses, v.Planes, v.Ships, s.Trains, s.Trucks, s.Buses, s.Planes, s.Ships); err != nil {
		return err
	}
	w.cur.last.lives[company] = true
	if w.touched == 0 {
		w.touched = w.cur.last.id
	}
	return nil
}

func (o refreshOp) apply(ctx context.Context, w *writer) error {
	l, known := w.cur.lives[o.company.ID]
	if !known {
		return nil
	}
	l, err := w.describeCompany(ctx, l, o.company)
	if err != nil {
		return err
	}
	if last := w.cur.last; last.id == 0 || last.day != o.day || !last.lives[l.id] {
		return nil
	}
	return w.putPoint(ctx, l.id, o.company)
}

func (o endOp) apply(ctx context.Context, w *writer) error {
	l, known := w.cur.lives[o.companyID]
	if !known {
		return nil
	}
	delete(w.cur.lives, o.companyID)
	_, err := w.exec(ctx, "end company", `UPDATE stats_companies SET ended_day = ? WHERE id = ?`, o.day, l.id)
	return err
}

// saveGame completes the game of the cursor, if anything was written: it notes how
// far it got, and bounds its history.
func (w *writer) saveGame(ctx context.Context) error {
	if w.touched == 0 {
		return nil
	}
	if _, err := w.exec(ctx, "update game", `UPDATE stats_games SET last_day = ?, updated_at = ? WHERE id = ?`,
		w.cur.day, w.now.UnixMilli(), w.cur.gameID); err != nil {
		return err
	}
	for w.cur.count > maxSnapshots {
		result, err := w.exec(ctx, "thin out snapshots", `DELETE FROM stats_snapshots WHERE id IN (
			SELECT id FROM (SELECT id, ROW_NUMBER() OVER (ORDER BY id) AS n FROM stats_snapshots WHERE game_id = ?)
			WHERE n <= ? AND n % 2 = 0)`, w.cur.gameID, w.cur.count/2)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("thin out snapshots: %w", err)
		}
		if n == 0 {
			break
		}
		w.cur.count -= int(n)
		w.reset = true
	}
	return nil
}

// finish completes a batch: it writes the commands and collects what changed.
func (w *writer) finish(ctx context.Context, commands map[commandKey]commandCount) error {
	if err := w.writeCommands(ctx, commands); err != nil {
		return err
	}
	if err := w.saveGame(ctx); err != nil {
		return err
	}
	if err := w.pruneGames(ctx); err != nil {
		return err
	}
	w.update = EconomyUpdate{GameID: w.cur.gameID, Reset: w.reset, Snapshots: []Snapshot{}}
	if w.touched == 0 || w.reset {
		return nil
	}
	var err error
	w.update.Snapshots, err = readSnapshots(ctx, w.tx, w.cur.gameID, w.touched)
	return err
}

// Economy returns the recorded economy of a game of a server. gameID 0 selects
// the current game or, if none was opened since the recorder was created, the one
// played last.
func (r *Recorder) Economy(ctx context.Context, serverID string, gameID int64) (Economy, error) {
	r.flushMu.Lock()
	defer r.flushMu.Unlock()
	r.flushToRead(ctx, serverID)

	games, err := collect(ctx, r.db, func(rows *sql.Rows) (GameInfo, error) {
		var g GameInfo
		var first, last uint32
		var updated int64
		err := rows.Scan(&g.ID, &g.Landscape, &g.MapWidth, &g.MapHeight, &updated, &first, &last)
		g.FirstDate, g.LastDate = admin.FormatDate(first), admin.FormatDate(last)
		g.UpdatedAt = time.UnixMilli(updated).UTC()
		return g, err
	}, `SELECT g.id, g.landscape, g.map_width, g.map_height, g.updated_at, MIN(s.day), MAX(s.day)
		FROM stats_games g JOIN stats_snapshots s ON s.game_id = g.id
		WHERE g.server_id = ? GROUP BY g.id ORDER BY g.updated_at DESC, g.id DESC`, serverID)
	if err != nil {
		return Economy{}, fmt.Errorf("list games of server %s: %w", serverID, err)
	}
	e := Economy{GameID: gameID, Games: append([]GameInfo{}, games...), Snapshots: []Snapshot{}}
	if cur := r.cursors[serverID]; cur.open {
		e.CurrentID = cur.gameID
	} else if len(games) > 0 {
		e.CurrentID = games[0].ID
	}
	if gameID == 0 {
		if e.GameID = e.CurrentID; e.GameID == 0 {
			return e, nil
		}
	} else if !slices.ContainsFunc(games, func(g GameInfo) bool { return g.ID == gameID }) {
		return Economy{}, fmt.Errorf("%w: %d", ErrNotFound, gameID)
	}
	if e.Snapshots, err = readSnapshots(ctx, r.db, e.GameID, 0); err != nil {
		return Economy{}, fmt.Errorf("economy of server %s: %w", serverID, err)
	}
	return e, nil
}

// readSnapshots returns the snapshots of a game starting with the ID from.
func readSnapshots(ctx context.Context, q querier, gameID, from int64) ([]Snapshot, error) {
	type row struct {
		snapshot, at int64
		day          uint32
		point        EconomyPoint
	}
	rows, err := collect(ctx, q, func(rows *sql.Rows) (row, error) {
		var v row
		p := &v.point
		err := rows.Scan(&v.snapshot, &v.day, &v.at, &p.LifeID, &p.CompanyID, &p.Name, &p.Colour,
			&p.Money, &p.Loan, &p.Income, &p.Value, &p.Performance, &p.Cargo,
			&p.Vehicles.Trains, &p.Vehicles.Trucks, &p.Vehicles.Buses, &p.Vehicles.Planes, &p.Vehicles.Ships,
			&p.Stations.Trains, &p.Stations.Trucks, &p.Stations.Buses, &p.Stations.Planes, &p.Stations.Ships)
		return v, err
	}, `SELECT s.id, s.day, s.recorded_at, c.id, c.company_id, c.name, c.colour,
			e.money, e.loan, e.income, e.value, e.performance, e.cargo,
			e.trains, e.trucks, e.buses, e.planes, e.ships,
			e.rail_stations, e.truck_stops, e.bus_stops, e.airports, e.docks
		FROM stats_snapshots s
		JOIN stats_economy e ON e.snapshot_id = s.id
		JOIN stats_companies c ON c.id = e.company
		WHERE s.game_id = ? AND s.id >= ? ORDER BY s.id, c.company_id, c.id`, gameID, from)
	if err != nil {
		return nil, fmt.Errorf("read snapshots: %w", err)
	}
	snapshots := []Snapshot{}
	for _, v := range rows {
		if n := len(snapshots); n == 0 || snapshots[n-1].ID != v.snapshot {
			snapshots = append(snapshots, Snapshot{
				ID: v.snapshot, GameDate: admin.FormatDate(v.day), RecordedAt: time.UnixMilli(v.at).UTC(),
			})
		}
		s := &snapshots[len(snapshots)-1]
		s.Companies = append(s.Companies, v.point)
	}
	return snapshots, nil
}
