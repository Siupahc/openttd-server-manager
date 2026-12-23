package stats

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	// commandRetention is how long the commands of players are kept, which is
	// also the longest Range.
	commandRetention = 30 * 24 * time.Hour
	// maxPlayers bounds the players an Activity tells about.
	maxPlayers = 50
)

// Category groups the commands of OpenTTD by what players do with them.
type Category string

// Categories.
const (
	CategoryBuild     Category = "build"     // tracks, stations, signals, ...
	CategoryVehicles  Category = "vehicles"  // buying, moving and grouping them
	CategoryOrders    Category = "orders"    // orders and timetables
	CategoryLandscape Category = "landscape" // terraforming and trees
	CategoryDemolish  Category = "demolish"
	CategoryOther     Category = "other" // money, names, towns, ...
)

// Categorize returns the category of a command, given its name in OpenTTD. It
// reports false for commands that are no action of a player in the game.
//
// The names differ between releases, and JGRPP has many more of them, so it goes
// by the words in them rather than by a list.
func Categorize(command string) (Category, bool) {
	name := strings.ToLower(strings.TrimPrefix(command, "Cmd"))
	has := func(words ...string) bool {
		return slices.ContainsFunc(words, func(word string) bool { return strings.Contains(name, word) })
	}
	switch {
	case has("orderbackup", "companyctrl", "allowlist", "desync", "scrollviewport") || name == "pause":
		return "", false
	// Signal programs and the slots they use mention vehicles.
	case has("tracerestrict", "progsig", "progpresig", "programpresignal"):
		return CategoryBuild, true
	case has("order", "timetable", "dispatch", "setvehicleontime"):
		return CategoryOrders, true
	case has("tree", "terraform", "levelland"):
		return CategoryLandscape, true
	case strings.HasPrefix(name, "build") && has("depot"):
		return CategoryBuild, true
	case has("vehicle", "train", "template", "group", "autoreplace", "roadveh", "serviceint", "depot"):
		return CategoryVehicles, true
	case has("landscapeclear", "cleararea"),
		strings.HasPrefix(name, "remove") && has("rail", "road", "signal", "station", "waypoint"):
		return CategoryDemolish, true
	case strings.HasPrefix(name, "build"), strings.HasPrefix(name, "convert"),
		has("foundtown", "placehouse", "purchaseland"):
		return CategoryBuild, true
	}
	return CategoryOther, true
}

// Actor is who gave a command. Colour is -1 if the company is not known.
type Actor struct {
	Player    string
	CompanyID uint8
	Company   string
	Colour    int
}

type commandKey struct {
	minute   int64
	player   string
	category Category
}

type commandCount struct {
	actor Actor // of the last command
	count int
}

// RecordCommand counts a command a player gave.
func (r *Recorder) RecordCommand(serverID string, actor Actor, command string) {
	category, ok := Categorize(command)
	if !ok || actor.Player == "" {
		return
	}
	key := commandKey{r.now().Unix() / 60, actor.Player, category}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	b := r.batchLocked(serverID)
	old, known := b.commands[key]
	if !known && len(b.commands) >= maxPendingCommands {
		return
	}
	b.commands[key] = commandCount{actor, old.count + 1}
}

func (w *writer) writeCommands(ctx context.Context, commands map[commandKey]commandCount) error {
	for key, c := range commands {
		if _, err := w.exec(ctx, "write commands", `INSERT INTO stats_commands
			(server_id, minute, player, category, company_id, company, colour, count) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (server_id, minute, player, category) DO UPDATE SET count = count + excluded.count,
				company_id = excluded.company_id, company = excluded.company, colour = excluded.colour`,
			w.serverID, key.minute, key.player, string(key.category),
			c.actor.CompanyID, c.actor.Company, c.actor.Colour, c.count); err != nil {
			return err
		}
	}
	return nil
}

// pruneIfDue removes outdated commands every now and then.
func (r *Recorder) pruneIfDue(ctx context.Context) error {
	r.flushMu.Lock()
	defer r.flushMu.Unlock()
	now := r.now()
	if r.isClosed() || now.Sub(r.lastPrune) < pruneInterval {
		return nil
	}
	if _, err := r.db.ExecContext(ctx, `DELETE FROM stats_commands WHERE minute < ?`,
		now.Add(-commandRetention).Unix()/60); err != nil {
		return fmt.Errorf("delete outdated commands: %w", err)
	}
	r.lastPrune = now
	return nil
}

// Range is a period up to now that Activity covers.
type Range string

// Ranges. The empty one selects RangeDay.
const (
	RangeHour  Range = "1h"
	RangeDay   Range = "24h"
	RangeWeek  Range = "7d"
	RangeMonth Range = "30d"
)

// span returns the length of a range and of the buckets it is divided into, in
// minutes.
func (r Range) span() (length, bucket int64, ok bool) {
	switch r {
	case RangeHour:
		return 60, 1, true
	case RangeDay, "":
		return 24 * 60, 15, true
	case RangeWeek:
		return 7 * 24 * 60, 2 * 60, true
	case RangeMonth:
		return 30 * 24 * 60, 12 * 60, true
	}
	return 0, 0, false
}

// Valid reports whether r is a known range.
func (r Range) Valid() bool {
	_, _, ok := r.span()
	return ok
}

// PlayerActivity is what a player did within a range.
type PlayerActivity struct {
	Player string `json:"player"`
	// CompanyID, Company and Colour describe the company of the last action.
	// Colour is -1 if unknown.
	CompanyID uint8  `json:"companyId"`
	Company   string `json:"company"`
	Colour    int    `json:"colour"`
	Actions   int    `json:"actions"`
	// ActiveMinutes counts the minutes with at least one action: the average
	// number of actions per minute is Actions / ActiveMinutes.
	ActiveMinutes int `json:"activeMinutes"`
	// Peak is the number of actions in the busiest minute.
	Peak       int              `json:"peak"`
	LastAt     time.Time        `json:"lastAt"` // start of the minute
	Categories map[Category]int `json:"categories"`
}

// ActivityBucket is what a player did in one step of a range.
type ActivityBucket struct {
	Index      int              `json:"index"` // counted from Activity.From
	Player     string           `json:"player"`
	Categories map[Category]int `json:"categories"`
}

// Activity is what the players of a server did within a range.
type Activity struct {
	Range         Range            `json:"range"`
	From          time.Time        `json:"from"` // start of the first bucket
	BucketMinutes int64            `json:"bucketMinutes"`
	BucketCount   int              `json:"bucketCount"`
	Players       []PlayerActivity `json:"players"` // most actions first, never nil
	Buckets       []ActivityBucket `json:"buckets"` // without empty ones, by index, never nil
}

// Activity returns what the players of a server did. The range must be valid.
func (r *Recorder) Activity(ctx context.Context, serverID string, period Range) (Activity, error) {
	length, bucket, ok := period.span()
	if !ok {
		return Activity{}, fmt.Errorf("unknown range %q", period)
	}
	r.flushMu.Lock()
	defer r.flushMu.Unlock()
	r.flushToRead(ctx, serverID)

	// The last bucket is the one under way.
	buckets := length / bucket
	from := (r.now().Unix()/60/bucket - buckets + 1) * bucket
	a := Activity{
		Range: cmp.Or(period, RangeDay), From: time.Unix(from*60, 0).UTC(),
		BucketMinutes: bucket, BucketCount: int(buckets),
		Players: []PlayerActivity{}, Buckets: []ActivityBucket{},
	}
	// SQLite takes the columns of c that are not aggregated from the row that has
	// the MAX.
	players, err := collect(ctx, r.db, func(rows *sql.Rows) (PlayerActivity, error) {
		p := PlayerActivity{Categories: map[Category]int{}}
		var last int64
		err := rows.Scan(&p.Player, &p.CompanyID, &p.Company, &p.Colour, &last, &p.Actions, &p.ActiveMinutes, &p.Peak)
		p.LastAt = time.Unix(last*60, 0).UTC()
		return p, err
	}, `SELECT c.player, c.company_id, c.company, c.colour, MAX(c.minute), t.actions, t.active, t.peak
		FROM stats_commands c JOIN (
			SELECT player, SUM(n) AS actions, COUNT(*) AS active, MAX(n) AS peak
			FROM (SELECT player, minute, SUM(count) AS n FROM stats_commands
				WHERE server_id = ?1 AND minute >= ?2 GROUP BY player, minute)
			GROUP BY player ORDER BY actions DESC, player LIMIT ?3
		) t ON t.player = c.player
		WHERE c.server_id = ?1 AND c.minute >= ?2
		GROUP BY c.player ORDER BY t.actions DESC, c.player`, serverID, from, maxPlayers)
	if err != nil {
		return Activity{}, fmt.Errorf("players of server %s: %w", serverID, err)
	}
	a.Players = append(a.Players, players...)
	byName := make(map[string]*PlayerActivity, len(a.Players))
	for n := range a.Players {
		byName[a.Players[n].Player] = &a.Players[n]
	}

	type row struct {
		index    int
		player   string
		category Category
		count    int
	}
	rows, err := collect(ctx, r.db, func(rows *sql.Rows) (row, error) {
		var v row
		err := rows.Scan(&v.index, &v.player, &v.category, &v.count)
		return v, err
	}, `SELECT (minute - ?2) / ?3 AS bucket, player, category, SUM(count) FROM stats_commands
		WHERE server_id = ?1 AND minute >= ?2 GROUP BY bucket, player, category ORDER BY bucket, player`,
		serverID, from, bucket)
	if err != nil {
		return Activity{}, fmt.Errorf("activity of server %s: %w", serverID, err)
	}
	for _, v := range rows {
		player := byName[v.player]
		if player == nil {
			continue
		}
		player.Categories[v.category] += v.count
		if v.index >= a.BucketCount { // the clock was set back
			continue
		}
		if n := len(a.Buckets); n == 0 || a.Buckets[n-1].Index != v.index || a.Buckets[n-1].Player != v.player {
			a.Buckets = append(a.Buckets, ActivityBucket{Index: v.index, Player: v.player, Categories: map[Category]int{}})
		}
		a.Buckets[len(a.Buckets)-1].Categories[v.category] = v.count
	}
	return a, nil
}
