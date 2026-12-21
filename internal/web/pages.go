package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gnarayyan/coursetrack/internal/store"
)

// CourseCard is a course summary with its pace-based finish estimate.
type CourseCard struct {
	store.CourseSummary
	PaceMs int64
	ETA    *time.Time
}

func (s *Server) cards(cs []store.CourseSummary) ([]CourseCard, error) {
	paces, err := s.st.CoursePaces()
	if err != nil {
		return nil, err
	}
	today := s.st.Now()
	out := make([]CourseCard, 0, len(cs))
	for _, c := range cs {
		card := CourseCard{CourseSummary: c, PaceMs: paces[c.ID]}
		if !c.Complete() {
			if t, ok := store.ETA(c.RemainingMs(), card.PaceMs, today); ok {
				card.ETA = &t
			}
		}
		out = append(out, card)
	}
	return out, nil
}

// today returns today's watch time, the goal and the current streak.
func (s *Server) today() (todayMs, goalMs int64, streak int, err error) {
	set, err := s.st.Settings()
	if err != nil {
		return
	}
	now := s.st.Now()
	days, err := s.st.DailyMs(now.AddDate(-1, 0, 0), now, 0)
	if err != nil {
		return
	}
	goalMs = int64(set.GoalMin) * 60_000
	streak, _ = store.Streaks(days, now, goalMs)
	return days[store.DayKey(now)], goalMs, streak, nil
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	cs, err := s.st.Courses()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cards, err := s.cards(cs)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var all store.Progress
	for _, c := range cs {
		all.Lectures += c.Lectures
		all.Done += c.Done
		all.TotalMs += c.TotalMs
		all.WatchedMs += c.WatchedMs
	}
	todayMs, goalMs, streak, err := s.today()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	data := map[string]any{"Cards": cards, "All": all, "TodayMs": todayMs, "GoalMs": goalMs, "Streak": streak, "GoalPct": 0.0}
	if goalMs > 0 {
		data["GoalPct"] = float64(todayMs) * 100 / float64(goalMs)
	}
	if cont, err := s.st.ContinueCourse(); err == nil && cont.Next != nil {
		data["Continue"] = cont
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "index", "Home", "home", data)
}

func (s *Server) addCourse(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSpace(r.FormValue("path"))
	id, c, err := s.st.ScanAndSave(path, nil)
	if err != nil {
		redirectMsg(w, r, "/", "err", "Could not add course: "+err.Error())
		return
	}
	n := 0
	for _, sec := range c.Sections {
		n += len(sec.Lectures)
	}
	redirectMsg(w, r, fmt.Sprintf("/courses/%d", id), "msg", fmt.Sprintf("Added: %d sections, %d lectures.", len(c.Sections), n))
}

func (s *Server) course(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	d, err := s.st.Course(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cards, err := s.cards([]store.CourseSummary{d.CourseSummary})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "course", d.Title, strconv.FormatInt(id, 10), map[string]any{"C": d, "Card": cards[0]})
}

func (s *Server) courseNotes(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	d, groups, err := s.st.CourseNotes(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "notes", "Notes · "+d.Title, strconv.FormatInt(id, 10), map[string]any{"C": d, "Groups": groups})
}

func (s *Server) rescan(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	root, err := s.st.Root(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	to := fmt.Sprintf("/courses/%d", id)
	_, c, err := s.st.ScanAndSave(root, nil)
	if err != nil {
		redirectMsg(w, r, to, "err", "Rescan failed: "+err.Error())
		return
	}
	n := 0
	for _, sec := range c.Sections {
		n += len(sec.Lectures)
	}
	redirectMsg(w, r, to, "msg", fmt.Sprintf("Rescanned: %d sections, %d lectures. Progress kept.", len(c.Sections), n))
}

func (s *Server) deleteCourse(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	if err := s.st.DeleteCourse(id); err != nil {
		s.fail(w, r, err)
		return
	}
	redirectMsg(w, r, "/", "msg", "Course removed from the tracker. Video files were not touched.")
}

func (s *Server) watch(w http.ResponseWriter, r *http.Request) {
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
	d, err := s.st.Course(l.CourseID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	all := d.AllLectures()
	var cur, prev, next *store.Lecture
	var sec *store.Section
	for i, x := range all {
		if x.ID == id {
			cur = x
			if i > 0 {
				prev = all[i-1]
			}
			if i+1 < len(all) {
				next = all[i+1]
			}
		}
	}
	if cur == nil {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	for i := range d.Sections {
		if d.Sections[i].ID == cur.SectionID {
			sec = &d.Sections[i]
		}
	}
	subs, err := s.st.Subtitles(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	notes, err := s.st.LectureNotes(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	start := cur.PositionMs
	if t, err := strconv.ParseInt(r.URL.Query().Get("t"), 10, 64); err == nil && t >= 0 {
		start = t
	}
	res := append([]store.Resource{}, cur.Resources...)
	if sec != nil {
		res = append(res, sec.Resources...)
	}
	cfg := map[string]any{
		"id": cur.ID, "courseId": d.ID, "sectionId": cur.SectionID, "durationMs": cur.DurationMs,
		"startMs": start, "explicitStart": r.URL.Query().Has("t"), "done": cur.Done(),
		"title": cur.Title,
	}
	if next != nil {
		cfg["next"] = map[string]any{"id": next.ID, "title": next.Title, "url": fmt.Sprintf("/lectures/%d", next.ID)}
	}
	if prev != nil {
		cfg["prev"] = map[string]any{"url": fmt.Sprintf("/lectures/%d", prev.ID)}
	}
	s.render(w, r, "watch", cur.Title, strconv.FormatInt(d.ID, 10), map[string]any{
		"C": d, "L": cur, "Section": sec, "Prev": prev, "Next": next, "Subs": subs,
		"Notes": notes, "Resources": res, "Cfg": cfg, "Count": len(all),
	})
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	data, err := s.buildStats()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "stats", "Stats", "stats", data)
}

func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, "settings", "Settings", "settings", map[string]any{
		"DB": s.st.Path(), "Version": Version, "Speeds": []float64{0.75, 1, 1.25, 1.5, 1.75, 2},
	})
}

// saveSettingsForm is the no-JS fallback for the settings page.
func (s *Server) saveSettingsForm(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		redirectMsg(w, r, "/settings", "err", err.Error())
		return
	}
	if r.Form.Has(store.SetGoalMin) && !r.Form.Has(store.SetAutoNext) && r.FormValue("form") == "prefs" {
		r.Form.Set(store.SetAutoNext, "0") // unchecked checkbox
	}
	back := r.FormValue("back")
	if back == "" || !strings.HasPrefix(back, "/") || strings.HasPrefix(back, "//") {
		back = "/settings"
	}
	for _, k := range []string{store.SetTheme, store.SetGoalMin, store.SetSpeed, store.SetSubLang, store.SetAutoNext} {
		if r.Form.Has(k) {
			if err := s.st.SetSetting(k, r.FormValue(k)); err != nil {
				redirectMsg(w, r, back, "err", err.Error())
				return
			}
		}
	}
	redirectMsg(w, r, back, "msg", "Settings saved.")
}

func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	b, err := s.st.Export()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name := "coursetrack-" + s.st.Now().Format("2006-01-02") + ".json"
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.Encode(b)
}

func (s *Server) importBackup(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<20)
	f, _, err := r.FormFile("file")
	if err != nil {
		redirectMsg(w, r, "/settings", "err", "Choose a backup file to import.")
		return
	}
	defer f.Close()
	raw, err := io.ReadAll(f)
	if err != nil {
		redirectMsg(w, r, "/settings", "err", err.Error())
		return
	}
	var b store.Backup
	if err := json.Unmarshal(raw, &b); err != nil {
		redirectMsg(w, r, "/settings", "err", "That file is not a coursetrack backup: "+err.Error())
		return
	}
	remap := map[string]string{}
	if from, to := strings.TrimSpace(r.FormValue("from")), strings.TrimSpace(r.FormValue("to")); from != "" && to != "" {
		remap[from] = to
	}
	rep, err := s.st.Import(&b, remap, nil)
	if err != nil {
		redirectMsg(w, r, "/settings", "err", "Import failed: "+err.Error())
		return
	}
	key := "msg"
	if len(rep.Skipped) > 0 {
		key = "err"
	}
	redirectMsg(w, r, "/settings", key, "Imported "+rep.String())
}

func (s *Server) serviceWorker(w http.ResponseWriter, r *http.Request) {
	b, err := assets.ReadFile("static/sw.js")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write([]byte(strings.ReplaceAll(string(b), "__ASSETS__", "/static/"+assetVersion)))
}

func (s *Server) manifest(w http.ResponseWriter, r *http.Request) {
	b, err := assets.ReadFile("static/manifest.webmanifest")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Write(b)
}
