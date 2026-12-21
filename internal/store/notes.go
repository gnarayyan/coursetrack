package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

type Note struct {
	ID        int64     `json:"id"`
	LectureID int64     `json:"lectureId"`
	AtMs      int64     `json:"atMs"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// MaxNoteLen bounds a note's size in bytes.
const MaxNoteLen = 20_000

var ErrEmptyNote = errors.New("note is empty")

func cleanBody(body string) (string, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return "", ErrEmptyNote
	}
	if len(body) > MaxNoteLen {
		return "", errors.New("note is too long")
	}
	return body, nil
}

func (s *Store) AddNote(lectureID, atMs int64, body string) (Note, error) {
	body, err := cleanBody(body)
	if err != nil {
		return Note{}, err
	}
	now := s.Now().Unix()
	res, err := s.db.Exec(`INSERT INTO notes(lecture_id, at_ms, body, created_at, updated_at)
		SELECT id, ?, ?, ?, ? FROM lectures WHERE id = ?`, max(atMs, 0), body, now, now, lectureID)
	if err != nil {
		return Note{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Note{}, ErrNotFound
	}
	id, _ := res.LastInsertId()
	return s.Note(id)
}

func (s *Store) UpdateNote(id int64, body string) (Note, error) {
	body, err := cleanBody(body)
	if err != nil {
		return Note{}, err
	}
	if err := s.exec1(`UPDATE notes SET body = ?, updated_at = ? WHERE id = ?`, body, s.Now().Unix(), id); err != nil {
		return Note{}, err
	}
	return s.Note(id)
}

func (s *Store) DeleteNote(id int64) error { return s.exec1(`DELETE FROM notes WHERE id = ?`, id) }

func scanNote(r interface{ Scan(...any) error }) (Note, error) {
	var n Note
	var c, u int64
	err := r.Scan(&n.ID, &n.LectureID, &n.AtMs, &n.Body, &c, &u)
	n.CreatedAt, n.UpdatedAt = time.Unix(c, 0), time.Unix(u, 0)
	return n, err
}

const noteCols = `n.id, n.lecture_id, n.at_ms, n.body, n.created_at, n.updated_at`

func (s *Store) Note(id int64) (Note, error) {
	n, err := scanNote(s.db.QueryRow(`SELECT `+noteCols+` FROM notes n WHERE n.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return n, ErrNotFound
	}
	return n, err
}

// LectureNotes lists a lecture's notes by timestamp.
func (s *Store) LectureNotes(lectureID int64) ([]Note, error) {
	rows, err := s.db.Query(`SELECT `+noteCols+` FROM notes n WHERE n.lecture_id = ? ORDER BY n.at_ms, n.id`, lectureID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Note{}
	for rows.Next() {
		n, err := scanNote(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// LectureNotes groups one lecture's notes for the course notes page.
type LectureNotes struct {
	Lecture Lecture
	Notes   []Note
}

type SectionNotes struct {
	Section  Section
	Lectures []LectureNotes
}

// CourseNotes returns all notes of a course, grouped by section and lecture
// in course order.
func (s *Store) CourseNotes(courseID int64) (*CourseDetail, []SectionNotes, error) {
	d, err := s.Course(courseID)
	if err != nil {
		return nil, nil, err
	}
	rows, err := s.db.Query(`SELECT `+noteCols+` FROM notes n JOIN lectures l ON l.id = n.lecture_id
		WHERE l.course_id = ? ORDER BY n.at_ms, n.id`, courseID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	byLecture := map[int64][]Note{}
	for rows.Next() {
		n, err := scanNote(rows)
		if err != nil {
			return nil, nil, err
		}
		byLecture[n.LectureID] = append(byLecture[n.LectureID], n)
	}
	var out []SectionNotes
	for _, sec := range d.Sections {
		var sn SectionNotes
		for _, l := range sec.Lectures {
			if ns := byLecture[l.ID]; len(ns) > 0 {
				sn.Lectures = append(sn.Lectures, LectureNotes{Lecture: l, Notes: ns})
			}
		}
		if len(sn.Lectures) > 0 {
			sn.Section = sec
			out = append(out, sn)
		}
	}
	return d, out, rows.Err()
}
