package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gnarayyan/coursetrack/internal/scan"
)

func newCourse(t *testing.T) (*Store, int64, *CourseDetail, string) {
	t.Helper()
	root := t.TempDir()
	write(t, filepath.Join(root, "1. A", "1. one.mp4"))
	write(t, filepath.Join(root, "1. A", "1. one-id_ID.srt"))
	write(t, filepath.Join(root, "1. A", "1. External URLs.txt"))
	write(t, filepath.Join(root, "1. A", "2. two.mp4"))
	write(t, filepath.Join(root, "2. B", "1. three.mp4"))
	write(t, filepath.Join(root, "2. B", "slides.pdf"))
	write(t, filepath.Join(root, "Bonus.txt"))
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	id, err := st.SaveScan(scanFixed(t, root))
	if err != nil {
		t.Fatal(err)
	}
	d, err := st.Course(id)
	if err != nil {
		t.Fatal(err)
	}
	return st, id, d, root
}

func TestMigrateFromV1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(migrations[0]); err != nil { // a pre-migration DB: tables, user_version 0
		t.Fatal(err)
	}
	db.Exec(`INSERT INTO courses VALUES (1,'C','/x',1,1); INSERT INTO sections VALUES (1,1,1,'S','s',0);
		INSERT INTO lectures(id,course_id,section_id,position,title,rel_path,duration_ms,completed_at) VALUES (1,1,1,1,'L','s/l.mp4',1000,5)`)
	db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var v int
	st.db.QueryRow(`PRAGMA user_version`).Scan(&v)
	if v != SchemaVersion {
		t.Fatalf("user_version = %d, want %d", v, SchemaVersion)
	}
	d, err := st.Course(1)
	if err != nil || d.Done != 1 || d.WatchedMs != 1000 {
		t.Fatalf("old data after migration: %+v %v", d, err)
	}
}

func TestScanSavesSubtitlesAndResources(t *testing.T) {
	st, _, d, _ := newCourse(t)
	one := d.Sections[0].Lectures[0]
	if len(one.Resources) != 1 || one.Resources[0].Title != "External URLs" {
		t.Fatalf("lecture resources = %+v", one.Resources)
	}
	if len(d.Sections[1].Resources) != 1 || d.Sections[1].Resources[0].Kind != "pdf" {
		t.Fatalf("section resources = %+v", d.Sections[1].Resources)
	}
	if len(d.Resources) != 1 || d.Resources[0].Title != "Bonus" {
		t.Fatalf("course resources = %+v", d.Resources)
	}
	subs, _ := st.Subtitles(one.ID)
	if len(subs) != 1 || subs[0].Label != "Indonesian" {
		t.Fatalf("subtitles = %+v", subs)
	}
	if p, err := st.SubtitlePath(subs[0].ID); err != nil || filepath.Base(p) != "1. one-id_ID.srt" {
		t.Fatalf("subtitle path %q %v", p, err)
	}
}

func TestHeartbeatPartialAndAutoComplete(t *testing.T) {
	st, id, d, _ := newCourse(t)
	day := time.Date(2026, 3, 10, 20, 0, 0, 0, time.Local)
	st.Now = func() time.Time { return day }
	one := d.Sections[0].Lectures[0] // 60s long

	r, err := st.Heartbeat(one.ID, 30_000, 30_000, 30_000)
	if err != nil || r.Done || r.WatchedMs != 30_000 {
		t.Fatalf("first beat: %+v %v", r, err)
	}
	sum, _ := st.Summary(id)
	if sum.WatchedMs != 30_000 || sum.Done != 0 {
		t.Fatalf("partial progress: %+v", sum.Progress)
	}
	// Oversized deltas are capped: wall 30s max.
	if _, err := st.Heartbeat(one.ID, 40_000, 0, 10*60_000); err != nil {
		t.Fatal(err)
	}
	r, _ = st.Heartbeat(one.ID, 55_000, 25_000, 1_000)
	if !r.Done || !r.JustCompleted {
		t.Fatalf("expected auto-complete at 55/60s: %+v", r)
	}
	days, _ := st.DailyMs(day, day, 0)
	if got := days[DayKey(day)]; got != 61_000 {
		t.Fatalf("watch log = %d, want 61000 (30+30 capped+1)", got)
	}
	l, _, _ := st.Lecture(one.ID)
	if l.PositionMs != 55_000 || l.LastWatched == nil {
		t.Fatalf("resume state: %+v", l)
	}
	d2, _ := st.Course(id)
	if d2.Next == nil || d2.Next.Title != "two" {
		t.Fatalf("next after watching one: %+v", d2.Next)
	}
	// Un-marking clears partial credit.
	st.SetLectureDone(one.ID, false)
	sum, _ = st.Summary(id)
	if sum.WatchedMs != 0 {
		t.Fatalf("undone should clear credit: %+v", sum.Progress)
	}
	if _, err := st.Heartbeat(999, 0, 0, 0); err != ErrNotFound {
		t.Fatalf("unknown lecture: %v", err)
	}
}

func TestStreaksAndETA(t *testing.T) {
	today := time.Date(2026, 3, 10, 9, 0, 0, 0, time.Local)
	k := func(off int) string { return DayKey(today.AddDate(0, 0, off)) }
	days := map[string]int64{
		k(-1): 40 * 60_000, k(-2): 30 * 60_000, k(-3): 5 * 60_000, // yesterday, -2 meet a 30m goal; -3 doesn't
		k(-10): 60 * 60_000, k(-11): 60 * 60_000, k(-12): 60 * 60_000, k(-13): 60 * 60_000,
	}
	cur, best := Streaks(days, today, 30*60_000)
	if cur != 2 || best != 4 {
		t.Fatalf("goal streaks = %d/%d, want 2/4", cur, best)
	}
	cur, _ = Streaks(days, today, 0)
	if cur != 3 {
		t.Fatalf("any-activity streak = %d, want 3", cur)
	}
	days[k(0)] = 31 * 60_000
	if cur, _ = Streaks(days, today, 30*60_000); cur != 3 {
		t.Fatalf("streak incl. today = %d, want 3", cur)
	}

	avg := AvgDailyMs(map[string]int64{k(0): 14 * 60_000}, today, 14)
	if avg != 60_000 {
		t.Fatalf("avg = %d", avg)
	}
	if eta, ok := ETA(150_000, 60_000, today); !ok || DayKey(eta) != k(2) {
		t.Fatalf("eta = %v %v, want %s", eta, ok, k(2))
	}
	if _, ok := ETA(1, 0, today); ok {
		t.Fatal("no pace should give no ETA")
	}
}

func TestNotes(t *testing.T) {
	st, id, d, _ := newCourse(t)
	lid := d.Sections[0].Lectures[0].ID
	if _, err := st.AddNote(lid, 1000, "   "); err != ErrEmptyNote {
		t.Fatalf("empty note: %v", err)
	}
	n, err := st.AddNote(lid, 5000, " see https://grpc.io ")
	if err != nil || n.Body != "see https://grpc.io" {
		t.Fatalf("add: %+v %v", n, err)
	}
	st.AddNote(lid, 1000, "first")
	ns, _ := st.LectureNotes(lid)
	if len(ns) != 2 || ns[0].Body != "first" {
		t.Fatalf("order: %+v", ns)
	}
	if n, err = st.UpdateNote(n.ID, "edited"); err != nil || n.Body != "edited" {
		t.Fatalf("update: %+v %v", n, err)
	}
	_, groups, _ := st.CourseNotes(id)
	if len(groups) != 1 || len(groups[0].Lectures[0].Notes) != 2 {
		t.Fatalf("course notes: %+v", groups)
	}
	if err := st.DeleteNote(n.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddNote(999, 0, "x"); err != ErrNotFound {
		t.Fatalf("note on unknown lecture: %v", err)
	}
}

func TestSettings(t *testing.T) {
	st, _, _, _ := newCourse(t)
	s, _ := st.Settings()
	if s.Theme != "system" || s.GoalMin != 30 || s.Speed != 1 {
		t.Fatalf("defaults: %+v", s)
	}
	if err := st.SetSetting(SetSpeed, "9"); err == nil {
		t.Fatal("speed 9 accepted")
	}
	st.SetSetting(SetSpeed, "1.5")
	st.SetSetting(SetTheme, "dark")
	if s, _ = st.Settings(); s.Speed != 1.5 || s.Theme != "dark" {
		t.Fatalf("after set: %+v", s)
	}
}

func TestExportImportRoundTrip(t *testing.T) {
	st, id, d, root := newCourse(t)
	one := d.Sections[0].Lectures[0]
	st.Heartbeat(one.ID, 20_000, 20_000, 20_000)
	st.SetLectureDone(d.Sections[1].Lectures[0].ID, true)
	st.AddNote(one.ID, 3000, "remember this")
	st.SetSetting(SetGoalMin, "45")

	b, err := st.Export()
	if err != nil {
		t.Fatal(err)
	}

	// Fresh DB, folder moved: import with a remap scans and restores everything.
	moved := filepath.Join(t.TempDir(), "moved")
	if err := os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	st2, err := Open(filepath.Join(t.TempDir(), "t2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	_ = id
	rep, err := st2.Import(b, map[string]string{root: moved}, nil)
	if err != nil || rep.Courses != 1 || rep.Notes != 1 || len(rep.Skipped) != 0 {
		t.Fatalf("import: %+v %v", rep, err)
	}
	// Import is idempotent.
	if rep, _ = st2.Import(b, map[string]string{root: moved}, nil); rep.Notes != 0 {
		t.Fatalf("second import added notes: %+v", rep)
	}
	cid, err := st2.CourseIDByRoot(moved)
	if err != nil {
		t.Fatal(err)
	}
	d2, _ := st2.Course(cid)
	// (Durations are 0 here: import re-scans with the real prober and the
	// fixture "videos" aren't real MP4s, so check raw values.)
	if d2.Done != 1 || d2.NoteCount != 1 {
		t.Fatalf("restored progress: %+v notes=%d", d2.Progress, d2.NoteCount)
	}
	l, _, _ := st2.Lecture(d2.Sections[0].Lectures[0].ID)
	if l.PositionMs != 20_000 || l.WatchedMs != 20_000 {
		t.Fatalf("resume position = %d", l.PositionMs)
	}
	if s, _ := st2.Settings(); s.GoalMin != 45 {
		t.Fatalf("settings not imported: %+v", s)
	}
	all, _ := st2.AllDailyMs()
	if len(all) != 1 {
		t.Fatalf("watch log: %v", all)
	}
	// Missing folder is reported, not fatal.
	st3, _ := Open(filepath.Join(t.TempDir(), "t3.db"))
	defer st3.Close()
	if rep, err := st3.Import(b, nil, nil); err != nil || len(rep.Skipped) != 1 {
		t.Fatalf("missing folder: %+v %v", rep, err)
	}
}

var _ = scan.Prev{}
