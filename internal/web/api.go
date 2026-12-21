package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/gnarayyan/coursetrack/internal/store"
)

type progressJSON struct {
	Percent   float64 `json:"percent"`
	Label     string  `json:"label"`
	Done      int     `json:"done"`
	Lectures  int     `json:"lectures"`
	Watched   string  `json:"watched"`
	Total     string  `json:"total"`
	Remaining string  `json:"remaining"`
	Complete  bool    `json:"complete"`
}

func toJSON(p store.Progress) progressJSON {
	pc := math.Round(p.Percent()*100) / 100
	return progressJSON{
		Percent: pc, Label: strconv.Itoa(int(math.Floor(pc))) + "%", Done: p.Done, Lectures: p.Lectures,
		Watched: FormatDuration(p.WatchedMs), Total: FormatDuration(p.TotalMs), Remaining: FormatDuration(p.RemainingMs()),
		Complete: p.Complete(),
	}
}

// progressPayload is returned by every endpoint that changes progress so the
// page can repaint rings, bars and counters in place.
func (s *Server) progressPayload(courseID, sectionID int64) (map[string]any, error) {
	cp, err := s.st.Summary(courseID)
	if err != nil {
		return nil, err
	}
	sp, err := s.st.SectionProgress(sectionID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"courseId": courseID, "sectionId": sectionID, "course": toJSON(cp.Progress), "section": toJSON(sp)}, nil
}

// readDone accepts {"done": bool} JSON or a done=1/0 form field.
func readDone(r *http.Request) (bool, error) {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var body struct {
			Done *bool `json:"done"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil || body.Done == nil {
			return false, errors.New(`expected {"done": true|false}`)
		}
		return *body.Done, nil
	}
	return r.FormValue("done") != "0", nil
}

func (s *Server) lectureDone(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	done, err := readDone(r)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := s.st.SetLectureDone(id, done); err != nil {
		s.fail(w, r, err)
		return
	}
	l, _, err := s.st.Lecture(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondProgress(w, r, l.CourseID, l.SectionID, map[string]any{"lectureId": id, "done": done})
}

func (s *Server) sectionDone(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	done, err := readDone(r)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	cid, err := s.st.SectionCourse(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.st.SetSectionDone(id, done); err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondProgress(w, r, cid, id, map[string]any{"done": done})
}

// respondProgress answers fetch() calls with fresh progress and plain form
// posts with a redirect back to where they came from.
func (s *Server) respondProgress(w http.ResponseWriter, r *http.Request, courseID, sectionID int64, extra map[string]any) {
	if !wantsJSON(r) {
		back := r.Header.Get("Referer")
		if back == "" {
			back = fmt.Sprintf("/courses/%d", courseID)
		}
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	p, err := s.progressPayload(courseID, sectionID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for k, v := range extra {
		p[k] = v
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) apiLecture(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	l, _, err := s.st.Lecture(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	notes, err := s.st.LectureNotes(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": l.ID, "courseId": l.CourseID, "sectionId": l.SectionID, "title": l.Title,
		"durationMs": l.DurationMs, "positionMs": l.PositionMs, "watchedMs": l.WatchedMs, "done": l.Done(), "notes": notes,
	})
}

func decode(r *http.Request, v any) error {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return errors.New("expected a JSON body")
	}
	return json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(v)
}

func (s *Server) apiHeartbeat(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	var body struct {
		PositionMs int64 `json:"positionMs"`
		MediaMs    int64 `json:"mediaMs"`
		WallMs     int64 `json:"wallMs"`
	}
	if err := decode(r, &body); err != nil {
		badRequest(w, err.Error())
		return
	}
	res, err := s.st.Heartbeat(id, body.PositionMs, body.MediaMs, body.WallMs)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	l, _, err := s.st.Lecture(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p, err := s.progressPayload(l.CourseID, l.SectionID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p["lectureId"], p["done"], p["justCompleted"], p["watchedMs"] = id, res.Done, res.JustCompleted, res.WatchedMs
	if l.DurationMs > 0 && !res.Done {
		p["partial"] = math.Min(100, float64(res.WatchedMs)*100/float64(l.DurationMs))
	}
	writeJSON(w, http.StatusOK, p)
}

type noteJSON struct {
	store.Note
	Clock string `json:"clock"`
	HTML  string `json:"html"`
}

func noteOut(n store.Note) noteJSON {
	return noteJSON{Note: n, Clock: FormatClock(n.AtMs), HTML: string(Linkify(n.Body))}
}

func (s *Server) apiAddNote(w http.ResponseWriter, r *http.Request) {
	var body struct {
		LectureID int64  `json:"lectureId"`
		AtMs      int64  `json:"atMs"`
		Body      string `json:"body"`
	}
	if err := decode(r, &body); err != nil {
		badRequest(w, err.Error())
		return
	}
	n, err := s.st.AddNote(body.LectureID, body.AtMs, body.Body)
	if errors.Is(err, store.ErrEmptyNote) {
		badRequest(w, err.Error())
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, noteOut(n))
}

func (s *Server) apiUpdateNote(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	var body struct {
		Body string `json:"body"`
	}
	if err := decode(r, &body); err != nil {
		badRequest(w, err.Error())
		return
	}
	n, err := s.st.UpdateNote(id, body.Body)
	if errors.Is(err, store.ErrEmptyNote) {
		badRequest(w, err.Error())
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, noteOut(n))
}

func (s *Server) apiDeleteNote(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	if err := s.st.DeleteNote(id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) apiSettings(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := decode(r, &body); err != nil {
		badRequest(w, err.Error())
		return
	}
	for k, v := range body {
		var sv string
		switch t := v.(type) {
		case string:
			sv = t
		case bool:
			sv = map[bool]string{true: "1", false: "0"}[t]
		case float64:
			sv = strconv.FormatFloat(t, 'f', -1, 64)
		default:
			badRequest(w, "bad value for "+k)
			return
		}
		if !store.ValidSetting(k, sv) {
			badRequest(w, "invalid setting "+k+"="+sv)
			return
		}
		if err := s.st.SetSetting(k, sv); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	set, err := s.st.Settings()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, set)
}
