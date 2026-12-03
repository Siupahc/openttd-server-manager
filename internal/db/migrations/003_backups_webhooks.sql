-- Per-server scheduled backup policies and outgoing webhooks.
-- Timestamps are RFC 3339 strings in UTC.

CREATE TABLE backup_schedules (
    server_id         TEXT PRIMARY KEY REFERENCES servers(id) ON DELETE CASCADE,
    enabled           INTEGER NOT NULL DEFAULT 0,
    interval_minutes  INTEGER NOT NULL DEFAULT 360,
    keep_count        INTEGER NOT NULL DEFAULT 10,
    include_autosaves INTEGER NOT NULL DEFAULT 0,
    last_run_at       TEXT NOT NULL DEFAULT '',
    last_error        TEXT NOT NULL DEFAULT '',
    updated_at        TEXT NOT NULL
);

CREATE TABLE webhooks (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    url          TEXT NOT NULL,
    secret       TEXT NOT NULL DEFAULT '',
    format       TEXT NOT NULL DEFAULT 'generic',
    events       TEXT NOT NULL DEFAULT '[]',
    server_id    TEXT NOT NULL DEFAULT '',
    enabled      INTEGER NOT NULL DEFAULT 1,
    last_status  INTEGER NOT NULL DEFAULT 0,
    last_error   TEXT NOT NULL DEFAULT '',
    last_sent_at TEXT NOT NULL DEFAULT '',
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL
);

CREATE INDEX idx_webhooks_enabled ON webhooks(enabled);
