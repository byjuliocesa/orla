-- The Claude Code account a session runs on; empty follows the one in use for all of Orla. Only
-- its id: the logins stay in files of their own, outside the database.
ALTER TABLE sessions ADD COLUMN account TEXT NOT NULL DEFAULT '';
