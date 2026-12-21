package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gnarayyan/coursetrack/internal/scan"
	"github.com/gnarayyan/coursetrack/internal/store"
)

func TestSRTToVTT(t *testing.T) {
	in := "\xef\xbb\xbf1\r\n00:00:00,240 --> 00:00:02,660\r\nHalo, 1,5 kali\r\n\r\n2\r\n00:01:02,9 --> 01:00:03,000\r\nB\r\n"
	got := string(SRTToVTT([]byte(in)))
	want := "WEBVTT\n\n1\n00:00:00.240 --> 00:00:02.660\nHalo, 1,5 kali\n\n2\n00:01:02.9 --> 01:00:03.000\nB\n\n"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestLinkify(t *testing.T) {
	got := string(Linkify(`Docs : https://grpc.io/docs/guides/error.html. <b>x</b> (http://avi.im/grpc-errors)`))
	want := `Docs : <a href="https://grpc.io/docs/guides/error.html" target="_blank" rel="noopener noreferrer">https://grpc.io/docs/guides/error.html</a>. &lt;b&gt;x&lt;/b&gt; (<a href="http://avi.im/grpc-errors" target="_blank" rel="noopener noreferrer">http://avi.im/grpc-errors</a>)`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if strings.Contains(string(Linkify(`javascript:alert(1)`)), "<a") {
		t.Fatal("non-http scheme linkified")
	}
}

func TestBarChartGeometry(t *testing.T) {
	today := time.Date(2026, 3, 10, 0, 0, 0, 0, time.Local)
	c := barChart(map[string]int64{store.DayKey(today): 45 * 60_000}, today, 30*60_000)
	if len(c.Bars) != 30 || c.Bars[29].H <= 0 || c.Bars[0].Path != "" {
		t.Fatalf("bars: %+v", c.Bars[29])
	}
	for _, b := range c.Bars {
		if b.W > 24 {
			t.Fatalf("bar wider than 24: %v", b.W)
		}
	}
	if c.GoalY <= c.Top || c.GoalY >= c.H-c.Bottom || c.GoalLabel != "Goal 30m" {
		t.Fatalf("goal line: %v %q", c.GoalY, c.GoalLabel)
	}
}

func fixture(t *testing.T) (*httptest.Server, *store.Store, *store.CourseDetail) {
	t.Helper()
	root := t.TempDir()
	for _, f := range []string{"1. Intro/1. Welcome.mp4", "1. Intro/1. Welcome-id_ID.srt", "1. Intro/1. External URLs.txt",
		"1. Intro/2. Setup.mp4", "2. Code Download/Code.html", "3. Deep/1. One.mp4", "Bonus.txt"} {
		p := filepath.Join(root, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		body := "x"
		if strings.HasSuffix(f, ".srt") {
			body = "1\n00:00:01,000 --> 00:00:02,000\nHalo\n"
		}
		if strings.HasSuffix(f, ".txt") {
			body = "See https://grpc.io <script>"
		}
		os.WriteFile(p, []byte(body), 0o644)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c, _ := scan.Scan(root, scan.Options{Probe: func(string) (int64, error) { return 120_000, nil }})
	id, err := st.SaveScan(c)
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(st)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	d, _ := st.Course(id)
	return srv, st, d
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var b strings.Builder
	buf := make([]byte, 32<<10)
	for {
		n, err := res.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return res.StatusCode, b.String()
}

func post(t *testing.T, url, body string) (*http.Response, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest("POST", url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var m map[string]any
	json.NewDecoder(res.Body).Decode(&m)
	return res, m
}

func TestPagesRender(t *testing.T) {
	srv, st, d := fixture(t)
	l := d.Sections[0].Lectures[0]
	st.AddNote(l.ID, 1500, "check https://grpc.io")
	st.Heartbeat(l.ID, 30_000, 30_000, 30_000)
	res := d.Sections[0].Lectures[0].Resources
	if len(res) != 1 {
		t.Fatalf("lecture resources: %+v", res)
	}
	pages := map[string]string{
		"/":                             "Continue watching",
		"/courses/1":                    "Mark section done",
		"/courses/1/notes":              "check <a href=\"https://grpc.io\"",
		"/lectures/" + itoa(l.ID):       `srclang="id_ID"`,
		"/stats":                        "Minutes watched, last 30 days",
		"/settings":                     "Download backup",
		"/resources/" + itoa(res[0].ID): `<a href="https://grpc.io"`,
		"/manifest.webmanifest":         "Course Tracker",
		"/sw.js":                        "ct-shell",
		"/static/app.css":               "--accent",
	}
	for path, want := range pages {
		code, body := get(t, srv.URL+path)
		if code != 200 || !strings.Contains(body, want) {
			t.Errorf("GET %s = %d, missing %q\n%.400s", path, code, want, body)
		}
		if strings.Contains(body, "<script>") && strings.HasPrefix(path, "/resources") {
			t.Errorf("unescaped script in %s", path)
		}
	}
	if code, _ := get(t, srv.URL+"/courses/999"); code != 404 {
		t.Errorf("missing course = %d", code)
	}
	code, body := get(t, srv.URL+"/subs/1.vtt")
	if code != 200 || !strings.HasPrefix(body, "WEBVTT") || !strings.Contains(body, "00:00:01.000") {
		t.Errorf("vtt: %d %q", code, body)
	}
}

func TestAPI(t *testing.T) {
	srv, _, d := fixture(t)
	l := d.Sections[0].Lectures[0]
	u := srv.URL + "/api/lectures/" + itoa(l.ID) + "/heartbeat"
	_, m := post(t, u, `{"positionMs":60000,"mediaMs":60000,"wallMs":10000}`)
	if m["done"] != false || m["course"].(map[string]any)["label"] != "16%" {
		t.Fatalf("heartbeat: %v", m)
	}
	_, m = post(t, u, `{"positionMs":110000,"mediaMs":50000,"wallMs":10000}`)
	if m["justCompleted"] != true {
		t.Fatalf("auto-complete: %v", m)
	}
	_, m = post(t, srv.URL+"/lectures/"+itoa(l.ID)+"/done", `{"done":false}`)
	if m["section"].(map[string]any)["done"].(float64) != 0 {
		t.Fatalf("undo: %v", m)
	}
	res, m := post(t, srv.URL+"/api/notes", `{"lectureId":`+itoa(l.ID)+`,"atMs":5000,"body":"see https://x.io"}`)
	if res.StatusCode != 201 || m["clock"] != "0:05" || !strings.Contains(m["html"].(string), `<a href="https://x.io"`) {
		t.Fatalf("add note: %d %v", res.StatusCode, m)
	}
	if res, _ := post(t, srv.URL+"/api/notes", `{"lectureId":`+itoa(l.ID)+`,"body":"  "}`); res.StatusCode != 400 {
		t.Fatalf("empty note = %d", res.StatusCode)
	}
	if res, _ := post(t, srv.URL+"/api/settings", `{"speed":"7"}`); res.StatusCode != 400 {
		t.Fatalf("bad speed = %d", res.StatusCode)
	}
	if _, m := post(t, srv.URL+"/api/settings", `{"speed":"1.5","autonext":false}`); m["speed"] != 1.5 || m["autonext"] != false {
		t.Fatalf("settings: %v", m)
	}
	// Cross-origin writes are refused.
	req, _ := http.NewRequest("POST", srv.URL+"/api/settings", strings.NewReader(`{"theme":"dark"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://evil.example")
	r2, _ := http.DefaultClient.Do(req)
	if r2.StatusCode != 403 {
		t.Fatalf("cross-origin = %d", r2.StatusCode)
	}
	code, body := get(t, srv.URL+"/export.json")
	var b store.Backup
	if code != 200 || json.Unmarshal([]byte(body), &b) != nil || len(b.Courses) != 1 {
		t.Fatalf("export: %d %.200s", code, body)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
