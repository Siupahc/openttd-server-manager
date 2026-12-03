-- Optional pinned OpenTTD version per server. Empty uses the manager's default
-- OpenTTD binary (OPENTTD_BIN).

ALTER TABLE servers ADD COLUMN openttd_version TEXT NOT NULL DEFAULT '';
