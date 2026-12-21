package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"time"
)

// Progress aggregates lecture counts and durations.
//   - DoneMs counts lectures marked done.
//   - WatchedMs also credits partially watched lectures (up to their length);
//     percentages and time left are based on it.
type Progress struct {
	Lectures, Done             int
	TotalMs, DoneMs, WatchedMs int64
}

func (p Progress) Percent() float64 {
	if p.TotalMs > 0 {
		return float64(p.WatchedMs) * 100 / float64(p.TotalMs)
	}
	if p.Lectures > 0 {
		return float64(p.Done) * 100 / float64(p.Lectures)
	}
	return 0
}

func (p Progress) RemainingMs() int64 {
	if r := p.TotalMs - p.WatchedMs; r > 0 {
		return r
	}
	return 0
}
func (p Progress) Complete() bool { return p.Lectures > 0 && p.Done == p.Lectures }

type CourseSummary struct {
	ID           int64
	Title        string
	Root         string
	SectionCount int
	ScannedAt    time.Time
	LastWatched  *time.Time
	Progress
}

type Subtitle struct {
	ID    int64
	Lang  string
	Label string
}

type Resource struct {
	ID        int64
	CourseID  int64
	SectionID int64 // 0 for course-level resources
	LectureID int64 // 0 when not tied to a lecture
	Title     string
	Kind      string
	RelPath   string
}

type Lecture struct {
	ID           int64
	CourseID     int64
	SectionID    int64
	SectionTitle string
	Position     int
	Index        int // 1-based position across the whole course
	Title        string
	RelPath      string
	DurationMs   int64
	WatchedMs    int64
	PositionMs   int64
	CompletedAt  *time.Time
	LastWatched  *time.Time
	NoteCount    int
	Resources    []Resource
}

func (l Lecture) Done() bool { return l.CompletedAt != nil }

// CreditedMs is how much of the lecture counts toward progress.
func (l Lecture) CreditedMs() int64 {
	if l.Done() {
		return l.DurationMs
	}
	return min(l.WatchedMs, l.DurationMs)
}

// PartialPercent is the watched share of an unfinished lecture (0 if done or unwatched).
func (l Lecture) PartialPercent() float64 {
	if l.Done() || l.DurationMs == 0 {
		return 0
	}
	return float64(l.CreditedMs()) * 100 / float64(l.DurationMs)
}

type Section struct {
	ID        int64
	Position  int
	Title     string
	Lectures  []Lecture
	Resources []Resource // section-level resources not tied to a lecture
	Progress
}

func (sec *Section) add(l Lecture) {
	sec.Progress.Lectures++
	sec.TotalMs += l.DurationMs
	sec.WatchedMs += l.CreditedMs()
	if l.Done() {
		sec.Done++
		sec.DoneMs += l.DurationMs
	}
}

type CourseDetail struct {
	CourseSummary
	Sections  []Section
	Resources []Resource // files in the course root
	Next      *Lecture   // where to continue; nil when every lecture is done
	NoteCount int
}

// AllLectures returns every lecture in course order.
func (d *CourseDetail) AllLectures() []*Lecture {
	var out []*Lecture
	for si := range d.Sections {
		for li := range d.Sections[si].Lectures {
			out = append(out, &d.Sections[si].Lectures[li])
		}
	}
	return out
}

const creditedSQL = `CASE WHEN l.completed_at IS NOT NULL THEN l.duration_ms ELSE MIN(l.watched_ms, l.duration_ms) END`

const summarySQL = `
SELECT c.id, c.title, c.root_path, c.scanned_at,
  (SELECT COUNT(*) FROM sections s WHERE s.course_id = c.id AND s.missing = 0),
  COUNT(l.id),
  COUNT(l.completed_at),
  COALESCE(SUM(l.duration_ms), 0),
  COALESCE(SUM(CASE WHEN l.completed_at IS NOT NULL THEN l.duration_ms END), 0),
  COALESCE(SUM(` + creditedSQL + `), 0),
  MAX(l.last_watched_at)
FROM courses c
LEFT JOIN lectures l ON l.course_id = c.id AND l.missing = 0
`

func scanSummary(r interface{ Scan(...any) error }) (CourseSummary, error) {
	var c CourseSummary
	var ts int64
	var last sql.NullInt64
	err := r.Scan(&c.ID, &c.Title, &c.Root, &ts, &c.SectionCount, &c.Lectures, &c.Done, &c.TotalMs, &c.DoneMs, &c.WatchedMs, &last)
	c.ScannedAt = time.Unix(ts, 0)
	c.LastWatched = unixPtr(last)
	return c, err
}

// Courses lists all courses with progress, most recently watched first.
func (s *Store) Courses() ([]CourseSummary, error) {
	rows, err := s.db.Query(summarySQL + ` GROUP BY c.id ORDER BY MAX(l.last_watched_at) IS NULL, MAX(l.last_watched_at) DESC, c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CourseSummary
	for rows.Next() {
		c, err := scanSummary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) Summary(id int64) (CourseSummary, error) {
	c, err := scanSummary(s.db.QueryRow(summarySQL+` WHERE c.id = ? GROUP BY c.id`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// Course returns a course with its sections, lectures and resources in order.
func (s *Store) Course(id int64) (*CourseDetail, error) {
	sum, err := s.Summary(id)
	if err != nil {
		return nil, err
	}
	d := &CourseDetail{CourseSummary: sum}

	rows, err := s.db.Query(`SELECT id, position, title FROM sections WHERE course_id = ? AND missing = 0 ORDER BY position`, id)
	if err != nil {
		return nil, err
	}
	secIdx := map[int64]int{}
	for rows.Next() {
		var sec Section
		if err := rows.Scan(&sec.ID, &sec.Position, &sec.Title); err != nil {
			rows.Close()
			return nil, err
		}
		secIdx[sec.ID] = len(d.Sections)
		d.Sections = append(d.Sections, sec)
	}
	rows.Close()

	rows, err = s.db.Query(`
		SELECT l.id, l.section_id, l.position, l.title, l.rel_path, l.duration_ms, l.watched_ms, l.position_ms,
		       l.completed_at, l.last_watched_at, (SELECT COUNT(*) FROM notes n WHERE n.lecture_id = l.id)
		FROM lectures l JOIN sections s ON s.id = l.section_id
		WHERE l.course_id = ? AND l.missing = 0
		ORDER BY s.position, l.position`, id)
	if err != nil {
		return nil, err
	}
	idx := 0
	for rows.Next() {
		var l Lecture
		var done, last sql.NullInt64
		if err := rows.Scan(&l.ID, &l.SectionID, &l.Position, &l.Title, &l.RelPath, &l.DurationMs, &l.WatchedMs, &l.PositionMs,
			&done, &last, &l.NoteCount); err != nil {
			rows.Close()
			return nil, err
		}
		si, ok := secIdx[l.SectionID]
		if !ok {
			continue
		}
		idx++
		l.CourseID, l.Index, l.SectionTitle = id, idx, d.Sections[si].Title
		l.CompletedAt, l.LastWatched = unixPtr(done), unixPtr(last)
		d.NoteCount += l.NoteCount
		d.Sections[si].Lectures = append(d.Sections[si].Lectures, l)
		d.Sections[si].add(l)
	}
	rows.Close()

	res, err := s.resources(`WHERE course_id = ?`, id)
	if err != nil {
		return nil, err
	}
	all := d.AllLectures()
	byID := map[int64]*Lecture{}
	for _, l := range all {
		byID[l.ID] = l
	}
	for _, r := range res {
		switch {
		case r.LectureID != 0 && byID[r.LectureID] != nil:
			byID[r.LectureID].Resources = append(byID[r.LectureID].Resources, r)
		case r.SectionID != 0:
			if si, ok := secIdx[r.SectionID]; ok {
				d.Sections[si].Resources = append(d.Sections[si].Resources, r)
			}
		default:
			d.Resources = append(d.Resources, r)
		}
	}
	d.Next = nextLecture(all)
	return d, nil
}

// nextLecture picks where to continue: the most recently watched lecture if
// unfinished, else the first unfinished one after it, else the first
// unfinished one overall.
func nextLecture(all []*Lecture) *Lecture {
	last := -1
	for i, l := range all {
		if l.LastWatched != nil && (last < 0 || l.LastWatched.After(*all[last].LastWatched)) {
			last = i
		}
	}
	if last >= 0 {
		for i := last; i < len(all); i++ {
			if !all[i].Done() {
				return all[i]
			}
		}
	}
	for _, l := range all {
		if !l.Done() {
			return l
		}
	}
	return nil
}

// ContinueCourse returns the most recently watched course, or ErrNotFound.
func (s *Store) ContinueCourse() (*CourseDetail, error) {
	var cid int64
	err := s.db.QueryRow(`SELECT course_id FROM lectures WHERE last_watched_at IS NOT NULL AND missing = 0
		ORDER BY last_watched_at DESC LIMIT 1`).Scan(&cid)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.Course(cid)
}

func (s *Store) resources(where string, args ...any) ([]Resource, error) {
	rows, err := s.db.Query(`SELECT id, course_id, COALESCE(section_id, 0), COALESCE(lecture_id, 0), title, kind, rel_path
		FROM resources `+where+` ORDER BY position`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Resource
	for rows.Next() {
		var r Resource
		if err := rows.Scan(&r.ID, &r.CourseID, &r.SectionID, &r.LectureID, &r.Title, &r.Kind, &r.RelPath); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Resource returns one resource and its absolute path.
func (s *Store) Resource(id int64) (Resource, string, error) {
	var root string
	err := s.db.QueryRow(`SELECT c.root_path FROM resources r JOIN courses c ON c.id = r.course_id WHERE r.id = ?`, id).Scan(&root)
	if errors.Is(err, sql.ErrNoRows) {
		return Resource{}, "", ErrNotFound
	}
	if err != nil {
		return Resource{}, "", err
	}
	rs, err := s.resources(`WHERE id = ?`, id)
	if err != nil || len(rs) == 0 {
		return Resource{}, "", ErrNotFound
	}
	return rs[0], filepath.Join(root, filepath.FromSlash(rs[0].RelPath)), nil
}

// Subtitles lists a lecture's subtitle tracks.
func (s *Store) Subtitles(lectureID int64) ([]Subtitle, error) {
	rows, err := s.db.Query(`SELECT id, lang, label FROM subtitles WHERE lecture_id = ? ORDER BY label, lang`, lectureID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Subtitle
	for rows.Next() {
		var t Subtitle
		if err := rows.Scan(&t.ID, &t.Lang, &t.Label); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SubtitlePath returns the absolute path of a subtitle file.
func (s *Store) SubtitlePath(id int64) (string, error) {
	var root, rel string
	err := s.db.QueryRow(`SELECT c.root_path, t.rel_path FROM subtitles t
		JOIN lectures l ON l.id = t.lecture_id JOIN courses c ON c.id = l.course_id WHERE t.id = ?`, id).Scan(&root, &rel)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return filepath.Join(root, filepath.FromSlash(rel)), err
}

// Lecture returns one lecture plus its absolute file path.
func (s *Store) Lecture(id int64) (Lecture, string, error) {
	var l Lecture
	var root string
	var done, last sql.NullInt64
	err := s.db.QueryRow(`
		SELECT l.id, l.course_id, l.section_id, s.title, l.position, l.title, l.rel_path, l.duration_ms,
		       l.watched_ms, l.position_ms, l.completed_at, l.last_watched_at, c.root_path
		FROM lectures l JOIN courses c ON c.id = l.course_id JOIN sections s ON s.id = l.section_id
		WHERE l.id = ? AND l.missing = 0`, id).
		Scan(&l.ID, &l.CourseID, &l.SectionID, &l.SectionTitle, &l.Position, &l.Title, &l.RelPath, &l.DurationMs,
			&l.WatchedMs, &l.PositionMs, &done, &last, &root)
	if errors.Is(err, sql.ErrNoRows) {
		return l, "", ErrNotFound
	}
	if err != nil {
		return l, "", err
	}
	l.CompletedAt, l.LastWatched = unixPtr(done), unixPtr(last)
	return l, filepath.Join(root, filepath.FromSlash(l.RelPath)), nil
}

// SetLectureDone marks a lecture done, or not done (which also clears its
// partial watch credit so it really counts as unwatched).
func (s *Store) SetLectureDone(id int64, done bool) error {
	if done {
		return s.exec1(`UPDATE lectures SET completed_at = COALESCE(completed_at, ?) WHERE id = ?`, s.Now().Unix(), id)
	}
	return s.exec1(`UPDATE lectures SET completed_at = NULL, watched_ms = 0 WHERE id = ?`, id)
}

// SetSectionDone marks every lecture of a section done or not done.
func (s *Store) SetSectionDone(id int64, done bool) error {
	var err error
	if done {
		_, err = s.db.Exec(`UPDATE lectures SET completed_at = COALESCE(completed_at, ?) WHERE section_id = ? AND missing = 0`, s.Now().Unix(), id)
	} else {
		_, err = s.db.Exec(`UPDATE lectures SET completed_at = NULL, watched_ms = 0 WHERE section_id = ? AND missing = 0`, id)
	}
	return err
}

// SectionCourse returns the course a section belongs to.
func (s *Store) SectionCourse(sectionID int64) (int64, error) {
	var id int64
	err := s.db.QueryRow(`SELECT course_id FROM sections WHERE id = ?`, sectionID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

// SectionProgress returns progress for one section.
func (s *Store) SectionProgress(sectionID int64) (Progress, error) {
	var p Progress
	err := s.db.QueryRow(`
		SELECT COUNT(*), COUNT(l.completed_at), COALESCE(SUM(l.duration_ms),0),
		       COALESCE(SUM(CASE WHEN l.completed_at IS NOT NULL THEN l.duration_ms END),0),
		       COALESCE(SUM(`+creditedSQL+`),0)
		FROM lectures l WHERE l.section_id = ? AND l.missing = 0`, sectionID).
		Scan(&p.Lectures, &p.Done, &p.TotalMs, &p.DoneMs, &p.WatchedMs)
	return p, err
}
