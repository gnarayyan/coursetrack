// Package scan walks a course folder and turns it into sections, lectures,
// subtitles and resources.
//
// Layout convention: every top-level directory of the course root is a
// section; every video file inside it (at any depth) is a lecture. Videos
// placed directly in the root go into an "Unsectioned" section. Subtitle files
// named after a video ("1. Intro-en_US.srt") attach to it; any other file is a
// resource, attached to the lecture with the same leading number when there is
// one ("1. External URLs.txt" → "1. Errors in gRPC.mp4").
package scan

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// VideoExts lists the file extensions treated as lectures.
var VideoExts = map[string]bool{
	".mp4": true, ".m4v": true, ".mov": true, ".mkv": true,
	".webm": true, ".avi": true, ".wmv": true, ".flv": true,
}

// SubtitleExts lists the file extensions treated as subtitles.
var SubtitleExts = map[string]bool{".srt": true, ".vtt": true}

// UnsectionedTitle names the section holding videos found directly in the course root.
const UnsectionedTitle = "Unsectioned"

type Subtitle struct {
	Lang    string // e.g. "id_ID", "" when the file has no language suffix
	Label   string // e.g. "Indonesian"
	RelPath string
}

type Resource struct {
	Title      string
	RelPath    string
	Kind       string // text, html, pdf, archive, image, code, other
	LectureRel string // RelPath of the lecture it belongs to, if any
}

type Lecture struct {
	Title      string
	RelPath    string // relative to the course root, slash-separated
	Position   int
	DurationMs int64
	Size       int64
	Mtime      int64 // unix seconds
	Subtitles  []Subtitle
}

type Section struct {
	Title     string
	RelPath   string // "" for the unsectioned bucket
	Position  int
	Lectures  []Lecture
	Resources []Resource
}

type Course struct {
	Title     string
	Root      string // absolute path
	Sections  []Section
	Resources []Resource // files directly in the course root
}

// Prev is what is already known about a file from an earlier scan. When size
// and mtime are unchanged, its duration is reused instead of probing again.
type Prev struct {
	Size, Mtime, DurationMs int64
}

// Prober returns a video's duration in milliseconds.
type Prober func(path string) (int64, error)

// Options tune a scan. Zero values are fine.
type Options struct {
	Prev  map[string]Prev // keyed by RelPath
	Probe Prober          // defaults to ProbeDuration
	Warn  func(format string, args ...any)
}

// Scan reads the course folder at root.
func Scan(root string, opt Options) (*Course, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", abs)
	}
	if opt.Probe == nil {
		opt.Probe = ProbeDuration
	}
	if opt.Warn == nil {
		opt.Warn = func(string, ...any) {}
	}

	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(entries, func(i, j int) bool { return NaturalLess(entries[i].Name(), entries[j].Name()) })

	c := &Course{Title: filepath.Base(abs), Root: abs}
	var loose []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if e.IsDir() {
			files, err := filesUnder(filepath.Join(abs, name))
			if err != nil {
				return nil, err
			}
			if len(files) == 0 {
				continue // empty folder: not a section
			}
			for i := range files {
				files[i] = path.Join(name, files[i])
			}
			sec := Section{Title: CleanTitle(name), RelPath: name}
			sec.Lectures, sec.Resources = classify(files)
			c.Sections = append(c.Sections, sec)
		} else {
			loose = append(loose, name)
		}
	}
	if len(loose) > 0 {
		lectures, resources := classify(loose)
		for i := range resources {
			if resources[i].LectureRel == "" {
				c.Resources = append(c.Resources, resources[i])
			}
		}
		if len(lectures) > 0 {
			sec := Section{Title: UnsectionedTitle, RelPath: "", Lectures: lectures}
			for _, r := range resources {
				if r.LectureRel != "" {
					sec.Resources = append(sec.Resources, r)
				}
			}
			c.Sections = append([]Section{sec}, c.Sections...)
		}
	}

	for si := range c.Sections {
		s := &c.Sections[si]
		s.Position = si + 1
		for li := range s.Lectures {
			l := &s.Lectures[li]
			l.Position = li + 1
			full := filepath.Join(abs, filepath.FromSlash(l.RelPath))
			fi, err := os.Stat(full)
			if err != nil {
				return nil, err
			}
			l.Size, l.Mtime = fi.Size(), fi.ModTime().Unix()
			if p, ok := opt.Prev[l.RelPath]; ok && p.Size == l.Size && p.Mtime == l.Mtime && p.DurationMs > 0 {
				l.DurationMs = p.DurationMs
				continue
			}
			d, err := opt.Probe(full)
			if err != nil {
				opt.Warn("could not read duration of %s: %v", l.RelPath, err)
			}
			l.DurationMs = d
		}
	}
	return c, nil
}

// classify splits slash-separated relative paths (already in natural order)
// into lectures with their subtitles, and resources.
func classify(files []string) ([]Lecture, []Resource) {
	var lectures []Lecture
	byDirStem := map[string]int{} // dir + "/" + stem → index in lectures
	for _, f := range files {
		if isVideo(f) {
			byDirStem[path.Dir(f)+"/"+stripExt(path.Base(f))] = len(lectures)
			lectures = append(lectures, Lecture{RelPath: f, Title: CleanTitle(stripExt(path.Base(f)))})
		}
	}
	var resources []Resource
	for _, f := range files {
		if isVideo(f) {
			continue
		}
		dir, base := path.Dir(f), path.Base(f)
		ext := strings.ToLower(path.Ext(base))
		if SubtitleExts[ext] {
			if li, lang, ok := matchSubtitle(byDirStem, dir, stripExt(base)); ok {
				lectures[li].Subtitles = append(lectures[li].Subtitles, Subtitle{Lang: lang, Label: LangLabel(lang), RelPath: f})
				continue
			}
		}
		r := Resource{Title: CleanTitle(stripExt(base)), RelPath: f, Kind: Kind(ext)}
		if n, ok := leadingNumber(base); ok {
			for _, l := range lectures {
				if path.Dir(l.RelPath) != dir {
					continue
				}
				if m, ok := leadingNumber(path.Base(l.RelPath)); ok && m == n {
					r.LectureRel = l.RelPath
					break
				}
			}
		}
		resources = append(resources, r)
	}
	return lectures, resources
}

// matchSubtitle finds the video a subtitle stem belongs to: the stem equals
// the video's stem, or is the video's stem plus "-lang", "_lang" or ".lang".
func matchSubtitle(byDirStem map[string]int, dir, stem string) (int, string, bool) {
	if i, ok := byDirStem[dir+"/"+stem]; ok {
		return i, "", true
	}
	for k := len(stem) - 1; k > 0; k-- {
		if c := stem[k]; c == '-' || c == '_' || c == '.' {
			if i, ok := byDirStem[dir+"/"+stem[:k]]; ok {
				return i, stem[k+1:], true
			}
		}
	}
	return 0, "", false
}

var langNames = map[string]string{
	"en": "English", "id": "Indonesian", "it": "Italian", "es": "Spanish", "fr": "French",
	"de": "German", "pt": "Portuguese", "ja": "Japanese", "ko": "Korean", "zh": "Chinese",
	"ru": "Russian", "hi": "Hindi", "ar": "Arabic", "tr": "Turkish", "pl": "Polish",
	"nl": "Dutch", "vi": "Vietnamese", "th": "Thai", "ne": "Nepali", "bn": "Bengali",
}

// LangLabel turns "id_ID" into "Indonesian"; unknown codes are returned as-is.
func LangLabel(code string) string {
	if code == "" {
		return "Default"
	}
	base := strings.ToLower(strings.FieldsFunc(code, func(r rune) bool { return r == '_' || r == '-' })[0])
	if n, ok := langNames[base]; ok {
		return n
	}
	return code
}

// Kind groups resource files by how the UI should present them.
func Kind(ext string) string {
	switch strings.ToLower(ext) {
	case ".txt", ".md", ".markdown", ".csv", ".log":
		return "text"
	case ".html", ".htm":
		return "html"
	case ".pdf":
		return "pdf"
	case ".zip", ".rar", ".7z", ".tar", ".gz", ".tgz", ".bz2", ".xz":
		return "archive"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg":
		return "image"
	case ".go", ".proto", ".py", ".js", ".ts", ".java", ".rs", ".c", ".cpp", ".h", ".json", ".yaml", ".yml", ".toml", ".sh", ".sql":
		return "code"
	}
	return "other"
}

// filesUnder returns every non-hidden file below dir, relative to dir and
// slash-separated, in natural order.
func filesUnder(dir string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), ".") && p != dir {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return NaturalLess(out[i], out[j]) })
	return out, err
}

func isVideo(name string) bool { return VideoExts[strings.ToLower(path.Ext(name))] }

func stripExt(name string) string { return strings.TrimSuffix(name, path.Ext(name)) }

var numPrefix = regexp.MustCompile(`^\s*\d+\s*[.\-_)]*\s+|^\s*\d+\s*[.\-_)]+\s*`)
var leadNum = regexp.MustCompile(`^\s*(\d+)\s*[.\-_)\s]`)

func leadingNumber(name string) (string, bool) {
	m := leadNum.FindStringSubmatch(name)
	if m == nil {
		return "", false
	}
	return strings.TrimLeft(m[1], "0"), true
}

// CleanTitle removes a leading ordinal such as "10. " or "03 - " from a name.
func CleanTitle(name string) string {
	t := strings.TrimSpace(numPrefix.ReplaceAllString(name, ""))
	if t == "" {
		return strings.TrimSpace(name)
	}
	return t
}

// NaturalLess compares strings so that embedded numbers sort numerically
// ("2. Foo" < "10. Bar"), ignoring case otherwise.
func NaturalLess(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		ca, cb := a[i], b[j]
		if isDigit(ca) && isDigit(cb) {
			si := i
			for i < len(a) && isDigit(a[i]) {
				i++
			}
			sj := j
			for j < len(b) && isDigit(b[j]) {
				j++
			}
			na := strings.TrimLeft(a[si:i], "0")
			nb := strings.TrimLeft(b[sj:j], "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			continue
		}
		if ca != cb {
			return ca < cb
		}
		i++
		j++
	}
	return len(a)-i < len(b)-j
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
