package store

import (
	"database/sql"
	"fmt"
)

// migrations are applied in order; PRAGMA user_version records how many ran.
// Never edit a released step: append a new one.
var migrations = []string{
	// v1: courses, sections, lectures. IF NOT EXISTS so databases created
	// before migrations existed (user_version 0, tables present) upgrade cleanly.
	`
CREATE TABLE IF NOT EXISTS courses (
  id         INTEGER PRIMARY KEY,
  title      TEXT NOT NULL,
  root_path  TEXT NOT NULL UNIQUE,
  added_at   INTEGER NOT NULL,
  scanned_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS sections (
  id        INTEGER PRIMARY KEY,
  course_id INTEGER NOT NULL REFERENCES courses(id) ON DELETE CASCADE,
  position  INTEGER NOT NULL,
  title     TEXT NOT NULL,
  rel_path  TEXT NOT NULL,
  missing   INTEGER NOT NULL DEFAULT 0,
  UNIQUE(course_id, rel_path)
);
CREATE TABLE IF NOT EXISTS lectures (
  id           INTEGER PRIMARY KEY,
  course_id    INTEGER NOT NULL REFERENCES courses(id) ON DELETE CASCADE,
  section_id   INTEGER NOT NULL REFERENCES sections(id) ON DELETE CASCADE,
  position     INTEGER NOT NULL,
  title        TEXT NOT NULL,
  rel_path     TEXT NOT NULL,
  duration_ms  INTEGER NOT NULL DEFAULT 0,
  size         INTEGER NOT NULL DEFAULT 0,
  mtime        INTEGER NOT NULL DEFAULT 0,
  completed_at INTEGER,
  missing      INTEGER NOT NULL DEFAULT 0,
  UNIQUE(course_id, rel_path)
);
CREATE INDEX IF NOT EXISTS lectures_section ON lectures(section_id);
`,
	// v2: resume and partial progress, subtitles, resources, notes, watch log, settings.
	`
ALTER TABLE lectures ADD COLUMN position_ms INTEGER NOT NULL DEFAULT 0;
ALTER TABLE lectures ADD COLUMN watched_ms INTEGER NOT NULL DEFAULT 0;
ALTER TABLE lectures ADD COLUMN last_watched_at INTEGER;
CREATE TABLE subtitles (
  id         INTEGER PRIMARY KEY,
  lecture_id INTEGER NOT NULL REFERENCES lectures(id) ON DELETE CASCADE,
  lang       TEXT NOT NULL,
  label      TEXT NOT NULL,
  rel_path   TEXT NOT NULL
);
CREATE INDEX subtitles_lecture ON subtitles(lecture_id);
CREATE TABLE resources (
  id         INTEGER PRIMARY KEY,
  course_id  INTEGER NOT NULL REFERENCES courses(id) ON DELETE CASCADE,
  section_id INTEGER REFERENCES sections(id) ON DELETE CASCADE,
  lecture_id INTEGER REFERENCES lectures(id) ON DELETE CASCADE,
  position   INTEGER NOT NULL,
  title      TEXT NOT NULL,
  rel_path   TEXT NOT NULL,
  kind       TEXT NOT NULL
);
CREATE INDEX resources_course ON resources(course_id);
CREATE TABLE notes (
  id         INTEGER PRIMARY KEY,
  lecture_id INTEGER NOT NULL REFERENCES lectures(id) ON DELETE CASCADE,
  at_ms      INTEGER NOT NULL,
  body       TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX notes_lecture ON notes(lecture_id);
-- No foreign keys: watch history outlives removed courses.
CREATE TABLE watch_log (
  day        TEXT NOT NULL,
  course_id  INTEGER NOT NULL,
  lecture_id INTEGER NOT NULL,
  ms         INTEGER NOT NULL,
  PRIMARY KEY(day, lecture_id)
);
CREATE TABLE settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
`,
}

// SchemaVersion is the version a fully migrated database reports.
var SchemaVersion = len(migrations)

func migrate(db *sql.DB) error {
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v > len(migrations) {
		return fmt.Errorf("database schema v%d is newer than this ct (v%d); upgrade ct", v, len(migrations))
	}
	for ; v < len(migrations); v++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[v]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration to v%d: %w", v+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, v+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
