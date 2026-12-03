-- Persistent activity log. Timestamps are RFC 3339 strings in UTC.
-- server_id is empty for manager-wide entries. It deliberately has no foreign
-- key, so the history of a server can outlive it.

CREATE TABLE activity_log (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    server_id  TEXT NOT NULL DEFAULT '',
    actor      TEXT NOT NULL DEFAULT 'system',
    action     TEXT NOT NULL,
    summary    TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE INDEX idx_activity_log_server_id_id ON activity_log(server_id, id DESC);
