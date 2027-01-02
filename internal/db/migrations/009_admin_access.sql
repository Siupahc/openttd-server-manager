-- Whether the admin port of a server is meant to be used by tools other than
-- the manager, such as a metrics exporter: the manager then tells its port and
-- password to signed in users.
ALTER TABLE servers ADD COLUMN admin_access INTEGER NOT NULL DEFAULT 0;
