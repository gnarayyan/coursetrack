// Package web serves the responsive tracking UI, its JSON API and the
// course files (videos, subtitles, resources).
package web

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gnarayyan/coursetrack/internal/store"
)

//go:embed templates/*.html static/*
var assets embed.FS

// Version is shown on the settings page; main sets it.
var Version = "dev"

// assetVersion is a content hash of the static files. Pages reference
// /static/<assetVersion>/... so browsers and the service worker can cache
// them forever and still pick up a new release immediately.
var assetVersion = func() string {
	h := sha256.New()
	fs.WalkDir(assets, "static", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := assets.ReadFile(p)
			h.Write([]byte(p))
			h.Write(b)
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:10]
}()

func asset(name string) string { return "/static/" + assetVersion + "/" + name }

type Server struct {
	st    *store.Store
	pages map[string]*template.Template
	mux   *http.ServeMux
}

func New(st *store.Store) (*Server, error) {
	s := &Server{st: st, pages: map[string]*template.Template{}, mux: http.NewServeMux()}
	for _, page := range []string{"index", "course", "watch", "stats", "settings", "notes", "resource", "error"} {
		t, err := template.New("").Funcs(funcs).ParseFS(assets, "templates/layout.html", "templates/partials.html", "templates/"+page+".html")
		if err != nil {
			return nil, fmt.Errorf("template %s: %w", page, err)
		}
		s.pages[page] = t
	}
	static, _ := fs.Sub(assets, "static")
	m := s.mux
	m.Handle("GET /static/", cacheFor(0, http.StripPrefix("/static/", http.FileServerFS(static))))
	m.Handle("GET /static/"+assetVersion+"/", immutable(http.StripPrefix("/static/"+assetVersion+"/", http.FileServerFS(static))))
	m.HandleFunc("GET /sw.js", s.serviceWorker)
	m.HandleFunc("GET /manifest.webmanifest", s.manifest)

	m.HandleFunc("GET /{$}", s.index)
	m.HandleFunc("POST /courses", s.addCourse)
	m.HandleFunc("GET /courses/{id}", s.course)
	m.HandleFunc("GET /courses/{id}/notes", s.courseNotes)
	m.HandleFunc("POST /courses/{id}/rescan", s.rescan)
	m.HandleFunc("POST /courses/{id}/delete", s.deleteCourse)
	m.HandleFunc("GET /lectures/{id}", s.watch)
	m.HandleFunc("GET /stats", s.stats)
	m.HandleFunc("GET /settings", s.settings)
	m.HandleFunc("POST /settings", s.saveSettingsForm)
	m.HandleFunc("GET /export.json", s.export)
	m.HandleFunc("POST /import", s.importBackup)

	m.HandleFunc("POST /lectures/{id}/done", s.lectureDone)
	m.HandleFunc("POST /sections/{id}/done", s.sectionDone)
	m.HandleFunc("GET /api/lectures/{id}", s.apiLecture)
	m.HandleFunc("POST /api/lectures/{id}/heartbeat", s.apiHeartbeat)
	m.HandleFunc("POST /api/notes", s.apiAddNote)
	m.HandleFunc("PATCH /api/notes/{id}", s.apiUpdateNote)
	m.HandleFunc("DELETE /api/notes/{id}", s.apiDeleteNote)
	m.HandleFunc("POST /api/settings", s.apiSettings)

	m.HandleFunc("GET /media/{id}", s.media)
	m.HandleFunc("GET /subs/{file}", s.subtitle)
	m.HandleFunc("GET /resources/{id}", s.resource)
	m.HandleFunc("GET /resources/{id}/raw", s.resourceRaw)
	return s, nil
}

func cacheFor(d time.Duration, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if d == 0 {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			w.Header().Set("Cache-Control", fmt.Sprintf("public, max-age=%d", int(d.Seconds())))
		}
		h.ServeHTTP(w, r)
	})
}

func immutable(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		h.ServeHTTP(w, r)
	})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Refuse cross-site writes: the UI only ever writes to its own origin.
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if o := r.Header.Get("Origin"); o != "" && o != "null" {
			if u, err := url.Parse(o); err != nil || u.Host != r.Host {
				http.Error(w, "cross-origin request refused", http.StatusForbidden)
				return
			}
		}
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	s.mux.ServeHTTP(w, r)
}

// view is what every page template receives.
type view struct {
	Title    string
	Active   string // nav item: home, stats, settings, or course id
	Nav      []store.CourseSummary
	S        store.Settings
	Flash    string
	FlashErr bool
	D        map[string]any
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, page, title, active string, data map[string]any) {
	nav, err := s.st.Courses()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	set, err := s.st.Settings()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v := view{Title: title, Active: active, Nav: nav, S: set, D: data}
	if m := r.URL.Query().Get("msg"); m != "" {
		v.Flash = m
	}
	if m := r.URL.Query().Get("err"); m != "" {
		v.Flash, v.FlashErr = m, true
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := s.pages[page].ExecuteTemplate(w, "layout", v); err != nil {
		log.Printf("render %s: %v", page, err)
	}
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusInternalServerError
	msg := err.Error()
	if errors.Is(err, store.ErrNotFound) {
		status, msg = http.StatusNotFound, "Not found. It may have been removed or rescanned away."
	} else {
		log.Print(err)
	}
	if wantsJSON(r) {
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	w.WriteHeader(status)
	if t := s.pages["error"]; t != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		t.ExecuteTemplate(w, "layout", view{Title: "Error", D: map[string]any{"Status": status, "Msg": msg}})
		return
	}
	fmt.Fprintln(w, msg)
}

func wantsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json") ||
		strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") ||
		strings.HasPrefix(r.URL.Path, "/api/")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func badRequest(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func redirectMsg(w http.ResponseWriter, r *http.Request, to, key, msg string) {
	sep := "?"
	if strings.Contains(to, "?") {
		sep = "&"
	}
	http.Redirect(w, r, to+sep+key+"="+url.QueryEscape(msg), http.StatusSeeOther)
}

// ---- template helpers ----

var funcs = template.FuncMap{
	"dur":      FormatDuration,
	"asset":    asset,
	"clock":    FormatClock,
	"pct":      func(p float64) string { return strconv.Itoa(int(math.Floor(p))) + "%" },
	"w":        func(p float64) string { return strconv.FormatFloat(math.Min(100, math.Max(0, p)), 'f', 2, 64) },
	"ring":     ring,
	"ago":      ago,
	"date":     fmtDate,
	"datetime": func(t time.Time) string { return t.Format("Jan 2, 2006 15:04") },
	"linkify":  Linkify,
	"json": func(v any) (template.JS, error) {
		b, err := json.Marshal(v)
		return template.JS(b), err
	},
	"icon":     icon,
	"kindIcon": kindIcon,
	"minutes":  func(ms int64) int64 { return (ms + 30_000) / 60_000 },
	"add":      func(a, b int) int { return a + b },
	"eqi":      func(a int64, b any) bool { return fmt.Sprint(a) == fmt.Sprint(b) },
	"plural": func(n int, one, many string) string {
		if n == 1 {
			return one
		}
		return many
	},
	"greeting": func() string {
		switch h := time.Now().Hour(); {
		case h < 5:
			return "Burning the midnight oil"
		case h < 12:
			return "Good morning"
		case h < 18:
			return "Good afternoon"
		}
		return "Good evening"
	},
	"resumePct": func(l *store.Lecture) float64 {
		if l == nil || l.DurationMs == 0 {
			return 0
		}
		return float64(l.PositionMs) * 100 / float64(l.DurationMs)
	},
	"sub":   func(a, b int64) int64 { return a - b },
	"div":   func(a, b int64) int64 { return a / b },
	"sub64": func(a, b float64) float64 { return a - b },
	"add64": func(a, b float64) float64 { return a + b },
	"div64": func(a, b float64) float64 { return a / b },
	"subLangs": func() []struct{ V, L string } {
		return []struct{ V, L string }{{"off", "Off"}, {"en", "English"}, {"es", "Spanish"}, {"fr", "French"}, {"de", "German"},
			{"pt", "Portuguese"}, {"it", "Italian"}, {"id", "Indonesian"}, {"hi", "Hindi"}, {"ne", "Nepali"}, {"ja", "Japanese"},
			{"ko", "Korean"}, {"zh", "Chinese"}, {"ru", "Russian"}, {"ar", "Arabic"}, {"tr", "Turkish"}}
	},
	"speeds":     func() []float64 { return []float64{0.75, 1, 1.25, 1.5, 1.75, 2} },
	"speedLabel": func(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) + "×" },
}

func fmtDate(v any) string {
	switch t := v.(type) {
	case time.Time:
		return t.Format("Mon, Jan 2")
	case *time.Time:
		if t != nil {
			return t.Format("Mon, Jan 2")
		}
	}
	return ""
}

func icon(name string) template.HTML {
	return template.HTML(`<svg class="i" aria-hidden="true"><use href="#i-` + template.HTMLEscapeString(name) + `"/></svg>`)
}

func kindIcon(kind string) string {
	switch kind {
	case "text", "html":
		return "link"
	case "archive":
		return "download"
	}
	return "file"
}

// ring draws a progress ring; the arc can be updated from JS via --p.
func ring(p float64, size int) template.HTML {
	p = math.Min(100, math.Max(0, p))
	stroke := 4
	if size >= 72 {
		stroke = 7
	} else if size <= 24 {
		stroke = 3
	}
	r := float64(size-stroke) / 2
	c := float64(size) / 2
	cls := "ring"
	if p >= 100 {
		cls += " full"
	}
	return template.HTML(fmt.Sprintf(`<svg class="%s" width="%d" height="%d" viewBox="0 0 %d %d" role="img" aria-label="%d%% complete">`+
		`<circle class="ring-bg" cx="%g" cy="%g" r="%g" stroke-width="%d"/>`+
		`<circle class="ring-fg" data-ring cx="%g" cy="%g" r="%g" stroke-width="%d" pathLength="100" stroke-dasharray="100" stroke-dashoffset="%.2f" transform="rotate(-90 %g %g)"/>`+
		`</svg>`, cls, size, size, size, size, int(math.Floor(p)), c, c, r, stroke, c, c, r, stroke, 100-p, c, c))
}

func ago(t *time.Time) string {
	if t == nil {
		return "never"
	}
	d := time.Since(*t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 48*time.Hour:
		return "yesterday"
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%d days ago", int(d.Hours()/24))
	}
	return t.Format("Jan 2, 2006")
}

var urlRe = regexp.MustCompile(`https?://[^\s<>"']+[^\s<>"'.,;:!?)\]]`)

// Linkify escapes text and turns URLs into links that open in a new tab.
func Linkify(s string) template.HTML {
	var b strings.Builder
	last := 0
	for _, m := range urlRe.FindAllStringIndex(s, -1) {
		b.WriteString(template.HTMLEscapeString(s[last:m[0]]))
		u := s[m[0]:m[1]]
		esc := template.HTMLEscapeString(u)
		b.WriteString(`<a href="` + esc + `" target="_blank" rel="noopener noreferrer">` + esc + `</a>`)
		last = m[1]
	}
	b.WriteString(template.HTMLEscapeString(s[last:]))
	return template.HTML(b.String())
}

// FormatDuration renders milliseconds as "1h 05m" or "4m 32s".
func FormatDuration(ms int64) string {
	sec := (ms + 500) / 1000
	h, m, s := sec/3600, sec/60%60, sec%60
	switch {
	case h > 0:
		return fmt.Sprintf("%dh %02dm", h, m)
	case m > 0:
		return fmt.Sprintf("%dm %02ds", m, s)
	default:
		return fmt.Sprintf("%ds", s)
	}
}

// FormatClock renders milliseconds as "4:32" or "1:04:32".
func FormatClock(ms int64) string {
	sec := (ms + 500) / 1000
	h, m, s := sec/3600, sec/60%60, sec%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}
