-- SQLite
-- Upstream 5de2f9fe (#223) as a fork change: Home shows its cards in one or two columns (web; the phone always shows
-- one), and Orbit opens on the person's start page (home, tasks, docs, chat, mail or inbox). Both are kept in the
-- person's Home layout row; a person who never saved one has the defaults.
ALTER TABLE home_layouts ADD COLUMN column_count INTEGER NOT NULL DEFAULT 2 CHECK (column_count IN (1, 2));
ALTER TABLE home_layouts ADD COLUMN start_page TEXT NOT NULL DEFAULT 'home';
