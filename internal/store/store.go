// Package store keeps courses and progress in a local SQLite database.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gnarayyan/coursetrack/internal/scan"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

type Store struct {
	db   *sql.DB
	path string
	// Now is the clock; tests replace it.
	Now func() time.Time
}

// DefaultPath returns $CT_DB, else $XDG_DATA_HOME/coursetrack/ct.db (or ~/.local/share/...).
func DefaultPath() string {
	if p := os.Getenv("CT_DB"); p != "" {
		return p
	}
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "coursetrack", "ct.db")
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("init schema: %w", err)
	}
	abs, _ := filepath.Abs(path)
	return &Store{db: db, path: abs, Now: time.Now}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Path is the database file in use.
func (s *Store) Path() string { return s.path }

// CourseIDByRoot returns the id of the course rooted at path, or ErrNotFound.
func (s *Store) CourseIDByRoot(root string) (int64, error) {
	var id int64
	err := s.db.QueryRow(`SELECT id FROM courses WHERE root_path = ?`, root).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

// Root returns a course's folder.
func (s *Store) Root(courseID int64) (string, error) {
	var root string
	err := s.db.QueryRow(`SELECT root_path FROM courses WHERE id = ?`, courseID).Scan(&root)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return root, err
}

// CourseIDs returns every course id.
func (s *Store) CourseIDs() ([]int64, error) {
	rows, err := s.db.Query(`SELECT id FROM courses ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Known returns what the last scan recorded per file, for reuse by scan.Scan.
func (s *Store) Known(courseID int64) (map[string]scan.Prev, error) {
	rows, err := s.db.Query(`SELECT rel_path, size, mtime, duration_ms FROM lectures WHERE course_id = ?`, courseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]scan.Prev{}
	for rows.Next() {
		var rel string
		var p scan.Prev
		if err := rows.Scan(&rel, &p.Size, &p.Mtime, &p.DurationMs); err != nil {
			return nil, err
		}
		m[rel] = p
	}
	return m, rows.Err()
}

// SaveScan inserts or updates a course from a scan. Progress and notes of
// lectures that still exist are kept; vanished ones are flagged missing and
// come back if the file returns. Subtitles and resources are rewritten.
func (s *Store) SaveScan(c *scan.Course) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := s.Now().Unix()

	var id int64
	err = tx.QueryRow(`SELECT id FROM courses WHERE root_path = ?`, c.Root).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		res, err := tx.Exec(`INSERT INTO courses(title, root_path, added_at, scanned_at) VALUES(?,?,?,?)`, c.Title, c.Root, now, now)
		if err != nil {
			return 0, err
		}
		id, _ = res.LastInsertId()
	case err != nil:
		return 0, err
	default:
		if _, err := tx.Exec(`UPDATE courses SET scanned_at = ? WHERE id = ?`, now, id); err != nil {
			return 0, err
		}
	}

	for _, q := range []string{
		`UPDATE sections SET missing = 1 WHERE course_id = ?`,
		`UPDATE lectures SET missing = 1 WHERE course_id = ?`,
		`DELETE FROM subtitles WHERE lecture_id IN (SELECT id FROM lectures WHERE course_id = ?)`,
		`DELETE FROM resources WHERE course_id = ?`,
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return 0, err
		}
	}

	lectureIDs := map[string]int64{}
	type pendingRes struct {
		sectionID sql.NullInt64
		r         scan.Resource
	}
	var res []pendingRes
	for _, r := range c.Resources {
		res = append(res, pendingRes{r: r})
	}
	for _, sec := range c.Sections {
		var sid int64
		err := tx.QueryRow(`
			INSERT INTO sections(course_id, position, title, rel_path, missing) VALUES(?,?,?,?,0)
			ON CONFLICT(course_id, rel_path) DO UPDATE SET position = excluded.position, title = excluded.title, missing = 0
			RETURNING id`, id, sec.Position, sec.Title, sec.RelPath).Scan(&sid)
		if err != nil {
			return 0, fmt.Errorf("section %q: %w", sec.RelPath, err)
		}
		for _, l := range sec.Lectures {
			var lid int64
			err := tx.QueryRow(`
				INSERT INTO lectures(course_id, section_id, position, title, rel_path, duration_ms, size, mtime, missing)
				VALUES(?,?,?,?,?,?,?,?,0)
				ON CONFLICT(course_id, rel_path) DO UPDATE SET
				  section_id = excluded.section_id, position = excluded.position, title = excluded.title,
				  duration_ms = excluded.duration_ms, size = excluded.size, mtime = excluded.mtime, missing = 0
				RETURNING id`,
				id, sid, l.Position, l.Title, l.RelPath, l.DurationMs, l.Size, l.Mtime).Scan(&lid)
			if err != nil {
				return 0, fmt.Errorf("lecture %q: %w", l.RelPath, err)
			}
			lectureIDs[l.RelPath] = lid
			for _, sub := range l.Subtitles {
				if _, err := tx.Exec(`INSERT INTO subtitles(lecture_id, lang, label, rel_path) VALUES(?,?,?,?)`,
					lid, sub.Lang, sub.Label, sub.RelPath); err != nil {
					return 0, err
				}
			}
		}
		for _, r := range sec.Resources {
			res = append(res, pendingRes{sectionID: sql.NullInt64{Int64: sid, Valid: true}, r: r})
		}
	}
	for i, p := range res {
		var lid sql.NullInt64
		if id, ok := lectureIDs[p.r.LectureRel]; ok {
			lid = sql.NullInt64{Int64: id, Valid: true}
		}
		if _, err := tx.Exec(`INSERT INTO resources(course_id, section_id, lecture_id, position, title, rel_path, kind) VALUES(?,?,?,?,?,?,?)`,
			id, p.sectionID, lid, i+1, p.r.Title, p.r.RelPath, p.r.Kind); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit()
}

// ScanAndSave scans the folder at path and adds or updates its course.
// Durations of files unchanged since the last scan are reused.
func (s *Store) ScanAndSave(path string, warn func(string, ...any)) (int64, *scan.Course, error) {
	if strings.TrimSpace(path) == "" {
		return 0, nil, errors.New("empty path")
	}
	if strings.HasPrefix(path, "~/") {
		home, _ := os.UserHomeDir()
		path = filepath.Join(home, path[2:])
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return 0, nil, err
	}
	var prev map[string]scan.Prev
	if id, err := s.CourseIDByRoot(abs); err == nil {
		if prev, err = s.Known(id); err != nil {
			return 0, nil, err
		}
	} else if !errors.Is(err, ErrNotFound) {
		return 0, nil, err
	}
	c, err := scan.Scan(abs, scan.Options{Prev: prev, Warn: warn})
	if err != nil {
		return 0, nil, err
	}
	videos := 0
	for _, sec := range c.Sections {
		videos += len(sec.Lectures)
	}
	if videos == 0 {
		return 0, nil, fmt.Errorf("no video files found in %s", abs)
	}
	id, err := s.SaveScan(c)
	return id, c, err
}

// DeleteCourse removes a course and its progress (never touches files).
func (s *Store) DeleteCourse(id int64) error {
	return s.exec1(`DELETE FROM courses WHERE id = ?`, id)
}

func (s *Store) exec1(q string, args ...any) error {
	res, err := s.db.Exec(q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func unixPtr(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.Unix(v.Int64, 0)
	return &t
}
