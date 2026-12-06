-- Optional public, read-only status page per server (off by default) and the
-- hostname or IP shown in invites and on that page. Empty falls back to the
-- hostname the panel is reached on.

ALTER TABLE servers ADD COLUMN public_status INTEGER NOT NULL DEFAULT 0;
ALTER TABLE servers ADD COLUMN public_host TEXT NOT NULL DEFAULT '';
