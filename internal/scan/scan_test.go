package scan

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func TestNaturalLess(t *testing.T) {
	in := []string{"10. Next", "2. Code", "1. Intro", "9. Adv", "11. End", "Bonus.txt"}
	sort.Slice(in, func(i, j int) bool { return NaturalLess(in[i], in[j]) })
	want := []string{"1. Intro", "2. Code", "9. Adv", "10. Next", "11. End", "Bonus.txt"}
	for i := range want {
		if in[i] != want[i] {
			t.Fatalf("got %v, want %v", in, want)
		}
	}
}

func TestCleanTitle(t *testing.T) {
	cases := map[string]string{
		"10. [Hands-On] CRUD API": "[Hands-On] CRUD API",
		"03 - Setup":              "Setup",
		"1.Intro":                 "Intro",
		"Bonus":                   "Bonus",
		"42":                      "42",
		"4 Types of gRPC APIs":    "Types of gRPC APIs",
		"2. HTTP2":                "HTTP2",
	}
	for in, want := range cases {
		if got := CleanTitle(in); got != want {
			t.Errorf("CleanTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanLayout(t *testing.T) {
	root := t.TempDir()
	touch(t, filepath.Join(root, "10. Last", "1. a.mp4"))
	touch(t, filepath.Join(root, "2. Resources", "Code.html"))
	touch(t, filepath.Join(root, "1. First", "10. ten.mp4"))
	touch(t, filepath.Join(root, "1. First", "2. two.mkv"))
	touch(t, filepath.Join(root, "1. First", "2. two.srt"))
	touch(t, filepath.Join(root, "Empty", ".hidden"))
	touch(t, filepath.Join(root, "intro.mp4"))

	probes := 0
	c, err := Scan(root, Options{Probe: func(string) (int64, error) { probes++; return 1000, nil }})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range c.Sections {
		got = append(got, s.Title)
	}
	want := []string{UnsectionedTitle, "First", "Resources", "Last"}
	if len(got) != len(want) {
		t.Fatalf("sections = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sections = %v, want %v", got, want)
		}
	}
	first := c.Sections[1].Lectures
	if len(first) != 2 || first[0].Title != "two" || first[1].Title != "ten" {
		t.Fatalf("first section lectures = %+v", first)
	}
	if len(c.Sections[2].Lectures) != 0 {
		t.Fatalf("resource-only section should have no lectures")
	}
	if subs := first[0].Subtitles; len(subs) != 1 || subs[0].Lang != "" || subs[0].Label != "Default" {
		t.Fatalf("subtitles of two = %+v", subs)
	}
	if rs := c.Sections[2].Resources; len(rs) != 1 || rs[0].Kind != "html" {
		t.Fatalf("resources = %+v", rs)
	}
	if probes != 4 {
		t.Fatalf("probes = %d, want 4", probes)
	}

	// Unchanged files reuse the previous duration instead of probing again.
	prev := map[string]Prev{}
	for _, s := range c.Sections {
		for _, l := range s.Lectures {
			prev[l.RelPath] = Prev{Size: l.Size, Mtime: l.Mtime, DurationMs: 7}
		}
	}
	probes = 0
	c2, err := Scan(root, Options{Prev: prev, Probe: func(string) (int64, error) { probes++; return 1000, nil }})
	if err != nil {
		t.Fatal(err)
	}
	if probes != 0 || c2.Sections[1].Lectures[0].DurationMs != 7 {
		t.Fatalf("expected cached durations, probes=%d", probes)
	}
}

func TestSubtitleMatching(t *testing.T) {
	lectures, resources := classify([]string{
		"s/1. Intro.mp4", "s/1. Intro-id_ID.srt", "s/1. Intro.en.vtt", "s/1. Intro_it_IT.srt",
		"s/2. Next.mp4", "s/2. External URLs.txt", "s/orphan.srt", "s/notes.md",
	})
	if len(lectures) != 2 {
		t.Fatalf("lectures = %+v", lectures)
	}
	var labels []string
	for _, s := range lectures[0].Subtitles {
		labels = append(labels, s.Label)
	}
	if len(labels) != 3 || labels[0] != "Indonesian" || labels[1] != "English" || labels[2] != "Italian" {
		t.Fatalf("subtitle labels = %v", labels)
	}
	if len(resources) != 3 {
		t.Fatalf("resources = %+v", resources)
	}
	if resources[0].LectureRel != "s/2. Next.mp4" || resources[0].Kind != "text" {
		t.Fatalf("numbered resource should attach to lecture 2: %+v", resources[0])
	}
	if resources[1].Title != "orphan" || resources[1].LectureRel != "" {
		t.Fatalf("orphan subtitle should be a resource: %+v", resources[1])
	}
}
