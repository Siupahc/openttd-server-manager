-- Language of the UI the user chose ("en", "cs"). Empty means none was chosen:
-- the UI then follows the language of the browser.
ALTER TABLE users ADD COLUMN language TEXT NOT NULL DEFAULT '';
