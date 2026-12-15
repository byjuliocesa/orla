-- The names of the library's secrets a session receives; their values stay in the library.
ALTER TABLE sessions ADD COLUMN secrets TEXT NOT NULL DEFAULT '[]';
