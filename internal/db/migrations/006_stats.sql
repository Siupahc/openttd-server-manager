-- Statistics that outlive the OpenTTD processes: the economy of the companies of
-- every game a server ran, and what its players did. Unlike elsewhere, times are
-- integers, as they are compared and grouped: recorded_at, created_at and
-- updated_at are Unix milliseconds, minute is a Unix time in minutes. The *_day
-- columns are OpenTTD calendar dates, days since year 0.

-- One timeline of a game. Loading an old savegame branches off a new one, so
-- that several rows may describe the same map.
CREATE TABLE stats_games (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    server_id  TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    seed       INTEGER NOT NULL,
    start_day  INTEGER NOT NULL,
    map_width  INTEGER NOT NULL,
    map_height INTEGER NOT NULL,
    landscape  TEXT NOT NULL,
    last_day   INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE INDEX idx_stats_games_server_id ON stats_games(server_id, updated_at DESC);

-- One life of a company: OpenTTD gives the ID of a removed company to the next.
CREATE TABLE stats_companies (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    game_id          INTEGER NOT NULL REFERENCES stats_games(id) ON DELETE CASCADE,
    company_id       INTEGER NOT NULL,
    name             TEXT NOT NULL,
    colour           INTEGER NOT NULL,
    inaugurated_year INTEGER NOT NULL,
    started_day      INTEGER NOT NULL,
    ended_day        INTEGER
);

CREATE INDEX idx_stats_companies_game_id ON stats_companies(game_id);

CREATE TABLE stats_snapshots (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    game_id     INTEGER NOT NULL REFERENCES stats_games(id) ON DELETE CASCADE,
    day         INTEGER NOT NULL,
    recorded_at INTEGER NOT NULL
);

CREATE INDEX idx_stats_snapshots_game_id ON stats_snapshots(game_id, id);

-- Money is in OpenTTD's base currency, cargo that of the last finished quarter.
CREATE TABLE stats_economy (
    snapshot_id   INTEGER NOT NULL REFERENCES stats_snapshots(id) ON DELETE CASCADE,
    company       INTEGER NOT NULL REFERENCES stats_companies(id) ON DELETE CASCADE,
    money         INTEGER NOT NULL,
    loan          INTEGER NOT NULL,
    income        INTEGER NOT NULL,
    value         INTEGER NOT NULL,
    performance   INTEGER NOT NULL,
    cargo         INTEGER NOT NULL,
    trains        INTEGER NOT NULL,
    trucks        INTEGER NOT NULL,
    buses         INTEGER NOT NULL,
    planes        INTEGER NOT NULL,
    ships         INTEGER NOT NULL,
    rail_stations INTEGER NOT NULL,
    truck_stops   INTEGER NOT NULL,
    bus_stops     INTEGER NOT NULL,
    airports      INTEGER NOT NULL,
    docks         INTEGER NOT NULL,
    PRIMARY KEY (snapshot_id, company)
) WITHOUT ROWID;

CREATE INDEX idx_stats_economy_company ON stats_economy(company);

-- Commands players gave, per minute. The company is the one of the last of them;
-- colour is -1 if unknown.
CREATE TABLE stats_commands (
    server_id  TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    minute     INTEGER NOT NULL,
    player     TEXT NOT NULL,
    category   TEXT NOT NULL,
    company_id INTEGER NOT NULL,
    company    TEXT NOT NULL,
    colour     INTEGER NOT NULL,
    count      INTEGER NOT NULL,
    PRIMARY KEY (server_id, minute, player, category)
) WITHOUT ROWID;
