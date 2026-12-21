package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// BackupVersion is the export format version.
const BackupVersion = 1

type Backup struct {
	Version    int               `json:"version"`
	App        string            `json:"app"`
	ExportedAt time.Time         `json:"exportedAt"`
	Settings   map[string]string `json:"settings"`
	Courses    []BackupCourse    `json:"courses"`
	WatchLog   []BackupLog       `json:"watchLog"`
}

type BackupCourse struct {
	Title    string          `json:"title"`
	Root     string          `json:"root"`
	AddedAt  int64           `json:"addedAt"`
	Lectures []BackupLecture `json:"lectures"`
}

type BackupLecture struct {
	RelPath     string       `json:"relPath"`
	CompletedAt *int64       `json:"completedAt,omitempty"`
	WatchedMs   int64        `json:"watchedMs,omitempty"`
	PositionMs  int64        `json:"positionMs,omitempty"`
	LastWatched *int64       `json:"lastWatchedAt,omitempty"`
	Notes       []BackupNote `json:"notes,omitempty"`
}

type BackupNote struct {
	AtMs      int64  `json:"atMs"`
	Body      string `json:"body"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

type BackupLog struct {
	Day     string `json:"day"`
	Root    string `json:"root"`
	RelPath string `json:"relPath"`
	Ms      int64  `json:"ms"`
}

func nullPtr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	return &v.Int64
}

// Export collects all progress, notes, history and settings.
func (s *Store) Export() (*Backup, error) {
	b := &Backup{Version: BackupVersion, App: "coursetrack", ExportedAt: s.Now().UTC(), Courses: []BackupCourse{}, WatchLog: []BackupLog{}}
	var err error
	if b.Settings, err = s.rawSettings(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id, title, root_path, added_at FROM courses ORDER BY id`)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		var c BackupCourse
		if err := rows.Scan(&id, &c.Title, &c.Root, &c.AddedAt); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
		b.Courses = append(b.Courses, c)
	}
	rows.Close()

	for i, id := range ids {
		lrows, err := s.db.Query(`SELECT id, rel_path, completed_at, watched_ms, position_ms, last_watched_at FROM lectures
			WHERE course_id = ? ORDER BY rel_path`, id)
		if err != nil {
			return nil, err
		}
		idx := map[int64]int{}
		for lrows.Next() {
			var lid int64
			var l BackupLecture
			var done, last sql.NullInt64
			if err := lrows.Scan(&lid, &l.RelPath, &done, &l.WatchedMs, &l.PositionMs, &last); err != nil {
				lrows.Close()
				return nil, err
			}
			l.CompletedAt, l.LastWatched = nullPtr(done), nullPtr(last)
			idx[lid] = len(b.Courses[i].Lectures)
			b.Courses[i].Lectures = append(b.Courses[i].Lectures, l)
		}
		lrows.Close()
		nrows, err := s.db.Query(`SELECT n.lecture_id, n.at_ms, n.body, n.created_at, n.updated_at FROM notes n
			JOIN lectures l ON l.id = n.lecture_id WHERE l.course_id = ? ORDER BY n.id`, id)
		if err != nil {
			return nil, err
		}
		for nrows.Next() {
			var lid int64
			var n BackupNote
			if err := nrows.Scan(&lid, &n.AtMs, &n.Body, &n.CreatedAt, &n.UpdatedAt); err != nil {
				nrows.Close()
				return nil, err
			}
			if j, ok := idx[lid]; ok {
				b.Courses[i].Lectures[j].Notes = append(b.Courses[i].Lectures[j].Notes, n)
			}
		}
		nrows.Close()
	}

	wrows, err := s.db.Query(`SELECT w.day, c.root_path, l.rel_path, w.ms FROM watch_log w
		JOIN lectures l ON l.id = w.lecture_id JOIN courses c ON c.id = w.course_id ORDER BY w.day, l.rel_path`)
	if err != nil {
		return nil, err
	}
	defer wrows.Close()
	for wrows.Next() {
		var w BackupLog
		if err := wrows.Scan(&w.Day, &w.Root, &w.RelPath, &w.Ms); err != nil {
			return nil, err
		}
		b.WatchLog = append(b.WatchLog, w)
	}
	return b, wrows.Err()
}

// ImportReport summarises what Import changed.
type ImportReport struct {
	Courses, Lectures, Notes, LogDays int
	Skipped                           []string
}

func (r ImportReport) String() string {
	s := fmt.Sprintf("%d courses, %d lectures, %d notes, %d history entries imported", r.Courses, r.Lectures, r.Notes, r.LogDays)
	for _, k := range r.Skipped {
		s += "\n  skipped: " + k
	}
	return s
}

// Import merges a backup into this database. Course folders are matched by
// path after applying remap (old prefix → new prefix); a course not tracked
// yet is scanned first if its folder exists. Merging keeps the later
// completion, the larger watched time, the newer resume position, notes not
// already present, and the larger history value per day and lecture. It is
// safe to import the same file twice.
func (s *Store) Import(b *Backup, remap map[string]string, warn func(string, ...any)) (ImportReport, error) {
	var rep ImportReport
	if b.Version < 1 || b.Version > BackupVersion {
		return rep, fmt.Errorf("unsupported backup version %d", b.Version)
	}
	mapRoot := func(root string) string {
		for from, to := range remap {
			from = strings.TrimRight(from, "/")
			if root == from || strings.HasPrefix(root, from+"/") {
				return filepath.Clean(to + strings.TrimPrefix(root, from))
			}
		}
		return root
	}

	courseIDs := map[string]int64{} // original root → id
	for _, c := range b.Courses {
		root := mapRoot(c.Root)
		id, err := s.CourseIDByRoot(root)
		if errors.Is(err, ErrNotFound) {
			if st, serr := os.Stat(root); serr != nil || !st.IsDir() {
				rep.Skipped = append(rep.Skipped, root+" (folder not found; use -map old=new)")
				continue
			}
			if id, _, err = s.ScanAndSave(root, warn); err != nil {
				rep.Skipped = append(rep.Skipped, root+": "+err.Error())
				continue
			}
		} else if err != nil {
			return rep, err
		}
		courseIDs[c.Root] = id
		rep.Courses++
	}

	tx, err := s.db.Begin()
	if err != nil {
		return rep, err
	}
	defer tx.Rollback()

	lectureID := func(courseID int64, rel string) (int64, bool) {
		var id int64
		err := tx.QueryRow(`SELECT id FROM lectures WHERE course_id = ? AND rel_path = ?`, courseID, rel).Scan(&id)
		return id, err == nil
	}
	for _, c := range b.Courses {
		cid, ok := courseIDs[c.Root]
		if !ok {
			continue
		}
		for _, l := range c.Lectures {
			lid, ok := lectureID(cid, l.RelPath)
			if !ok {
				continue
			}
			_, err := tx.Exec(`UPDATE lectures SET
				completed_at = CASE WHEN ?1 IS NULL THEN completed_at WHEN completed_at IS NULL OR ?1 > completed_at THEN ?1 ELSE completed_at END,
				watched_ms = MAX(watched_ms, ?2),
				position_ms = CASE WHEN ?4 IS NOT NULL AND (last_watched_at IS NULL OR ?4 > last_watched_at) THEN ?3 ELSE position_ms END,
				last_watched_at = CASE WHEN ?4 IS NOT NULL AND (last_watched_at IS NULL OR ?4 > last_watched_at) THEN ?4 ELSE last_watched_at END
				WHERE id = ?5`, l.CompletedAt, l.WatchedMs, l.PositionMs, l.LastWatched, lid)
			if err != nil {
				return rep, err
			}
			rep.Lectures++
			for _, n := range l.Notes {
				res, err := tx.Exec(`INSERT INTO notes(lecture_id, at_ms, body, created_at, updated_at)
					SELECT ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM notes WHERE lecture_id = ? AND at_ms = ? AND body = ?)`,
					lid, n.AtMs, n.Body, n.CreatedAt, n.UpdatedAt, lid, n.AtMs, n.Body)
				if err != nil {
					return rep, err
				}
				if k, _ := res.RowsAffected(); k > 0 {
					rep.Notes++
				}
			}
		}
	}
	for _, w := range b.WatchLog {
		cid, ok := courseIDs[w.Root]
		if !ok {
			continue
		}
		lid, ok := lectureID(cid, w.RelPath)
		if !ok {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO watch_log(day, course_id, lecture_id, ms) VALUES(?,?,?,?)
			ON CONFLICT(day, lecture_id) DO UPDATE SET ms = MAX(ms, excluded.ms)`, w.Day, cid, lid, w.Ms); err != nil {
			return rep, err
		}
		rep.LogDays++
	}
	for k, v := range b.Settings {
		if !ValidSetting(k, v) {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO settings(key, value) VALUES(?,?) ON CONFLICT(key) DO NOTHING`, k, v); err != nil {
			return rep, err
		}
	}
	return rep, tx.Commit()
}
