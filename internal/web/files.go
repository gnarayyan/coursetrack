package web

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gnarayyan/coursetrack/internal/store"
)

func serveFile(w http.ResponseWriter, r *http.Request, path, missing string) {
	f, err := os.Open(path)
	if err != nil {
		http.Error(w, missing, http.StatusNotFound)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		http.Error(w, missing, http.StatusNotFound)
		return
	}
	http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
}

func (s *Server) media(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	_, path, err := s.st.Lecture(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	serveFile(w, r, path, "Video file not found. Try rescanning the course.")
}

// subtitle serves /subs/{id}.vtt, converting SRT to WebVTT on the fly.
func (s *Server) subtitle(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(strings.TrimSuffix(r.PathValue("file"), ".vtt"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	path, err := s.st.SubtitlePath(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		http.Error(w, "subtitle file not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if strings.EqualFold(filepath.Ext(path), ".vtt") {
		w.Write(raw)
		return
	}
	w.Write(SRTToVTT(raw))
}

var srtTime = regexp.MustCompile(`(\d{1,2}:\d{2}:\d{2}),(\d{1,3})`)

// SRTToVTT converts SubRip subtitles to WebVTT.
func SRTToVTT(srt []byte) []byte {
	srt = bytes.TrimPrefix(srt, []byte("\xef\xbb\xbf"))
	srt = bytes.ReplaceAll(srt, []byte("\r\n"), []byte("\n"))
	srt = bytes.ReplaceAll(srt, []byte("\r"), []byte("\n"))
	if !utf8.Valid(srt) { // legacy encodings: treat as Latin-1
		var b strings.Builder
		for _, c := range srt {
			b.WriteRune(rune(c))
		}
		srt = []byte(b.String())
	}
	var out bytes.Buffer
	out.WriteString("WEBVTT\n\n")
	for _, line := range bytes.Split(srt, []byte("\n")) {
		if bytes.Contains(line, []byte("-->")) {
			line = srtTime.ReplaceAll(line, []byte("$1.$2"))
		}
		out.Write(line)
		out.WriteByte('\n')
	}
	return out.Bytes()
}

// resource shows a resource: text files as a readable page with clickable
// links; everything else goes to the raw view.
func (s *Server) resource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	res, path, err := s.st.Resource(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if res.Kind != "text" && res.Kind != "code" {
		http.Redirect(w, r, "/resources/"+strconv.FormatInt(id, 10)+"/raw", http.StatusFound)
		return
	}
	fi, err := os.Stat(path)
	if err != nil {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	const limit = 2 << 20
	var text string
	truncated := fi.Size() > limit
	if f, err := os.Open(path); err == nil {
		buf := make([]byte, min(fi.Size(), limit))
		n, _ := f.Read(buf)
		f.Close()
		text = strings.ToValidUTF8(string(buf[:n]), "�")
	}
	cid := res.CourseID
	s.render(w, r, "resource", res.Title, strconv.FormatInt(cid, 10), map[string]any{
		"R": res, "Text": text, "Truncated": truncated, "CourseID": cid, "Name": filepath.Base(path),
	})
}

func (s *Server) resourceRaw(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	res, path, err := s.st.Resource(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	switch res.Kind {
	case "html":
		// Course-provided HTML: no scripts, no access to this app's origin.
		w.Header().Set("Content-Security-Policy", "sandbox allow-popups allow-popups-to-escape-sandbox")
	case "text", "code", "pdf", "image":
		w.Header().Set("Content-Security-Policy", "sandbox")
		if strings.EqualFold(filepath.Ext(path), ".svg") {
			w.Header().Set("Content-Disposition", "attachment")
		}
	default:
		w.Header().Set("Content-Disposition", `attachment; filename="`+strings.ReplaceAll(filepath.Base(path), `"`, "")+`"`)
	}
	serveFile(w, r, path, "Resource file not found. Try rescanning the course.")
}
