package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gnarayyan/coursetrack/internal/scan"
)

func write(t *testing.T, path string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func scanFixed(t *testing.T, root string) *scan.Course {
	t.Helper()
	c, err := scan.Scan(root, scan.Options{Probe: func(string) (int64, error) { return 60_000, nil }})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRescanKeepsProgress(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "1. A", "1. one.mp4"))
	write(t, filepath.Join(root, "1. A", "2. two.mp4"))
	write(t, filepath.Join(root, "2. B", "1. three.mp4"))

	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	id, err := st.SaveScan(scanFixed(t, root))
	if err != nil {
		t.Fatal(err)
	}
	d, _ := st.Course(id)
	if d.SectionCount != 2 || d.Lectures != 3 || d.TotalMs != 180_000 {
		t.Fatalf("summary = %+v", d.CourseSummary)
	}
	one := d.Sections[0].Lectures[0]
	if err := st.SetLectureDone(one.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSectionDone(d.Sections[1].ID, true); err != nil {
		t.Fatal(err)
	}

	// Files change: one removed, one added.
	os.Remove(filepath.Join(root, "1. A", "2. two.mp4"))
	write(t, filepath.Join(root, "2. B", "2. four.mp4"))
	if id2, err := st.SaveScan(scanFixed(t, root)); err != nil || id2 != id {
		t.Fatalf("rescan id=%d err=%v", id2, err)
	}

	d, _ = st.Course(id)
	if d.Lectures != 3 || d.Done != 2 || d.DoneMs != 120_000 {
		t.Fatalf("after rescan: %+v", d.CourseSummary)
	}
	if d.Next == nil || d.Next.Title != "four" {
		t.Fatalf("next = %+v", d.Next)
	}
	if p := d.Percent(); p < 66 || p > 67 {
		t.Fatalf("percent = %v", p)
	}

	// The removed file reappearing restores its old record.
	write(t, filepath.Join(root, "1. A", "2. two.mp4"))
	st.SaveScan(scanFixed(t, root))
	d, _ = st.Course(id)
	if d.Lectures != 4 || len(d.Sections[0].Lectures) != 2 {
		t.Fatalf("restore failed: %+v", d.CourseSummary)
	}
}

func TestProgressEmpty(t *testing.T) {
	var p Progress
	if p.Percent() != 0 || p.Complete() {
		t.Fatal("empty progress should be 0% and not complete")
	}
}
