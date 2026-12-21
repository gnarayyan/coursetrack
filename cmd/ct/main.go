// Command ct tracks progress through video courses stored on disk.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/gnarayyan/coursetrack/internal/store"
	"github.com/gnarayyan/coursetrack/internal/web"
)

const usage = `ct — track video courses on disk

Usage:
  ct add <folder>...           scan course folders and add them
  ct rescan [<id>... | all]    rescan courses (default: all), keeping progress
  ct list                      show courses and progress
  ct show <id>                 show a course's sections and lectures
  ct remove <id>               forget a course (video files are untouched)
  ct serve [-addr host:port] [-open]
                               start the web UI (default 127.0.0.1:8080)
  ct export [-o file]          write a JSON backup (progress, notes, history)
  ct import [-map old=new] <file>
                               merge a backup into this database
  ct service install [-addr host:port]
                               start the web UI at login (systemd user service)
  ct service uninstall|status
  ct version

Global flags (before the command):
  -db <path>   database file (default $CT_DB or ~/.local/share/coursetrack/ct.db)
`

// version is overridden at build time: -ldflags "-X main.version=..."
var version = defaultVersion

const defaultVersion = "0.2.0"

func init() {
	// `go install …@v1.2.3` builds carry the module version; use it when
	// the release ldflags did not set one.
	if bi, ok := debug.ReadBuildInfo(); ok && version == defaultVersion {
		if v := bi.Main.Version; v != "" && v != "(devel)" {
			version = strings.TrimPrefix(v, "v")
		}
	}
}

func main() {
	web.Version = version
	log.SetFlags(0)
	fs := flag.NewFlagSet("ct", flag.ExitOnError)
	dbPath := fs.String("db", store.DefaultPath(), "database file")
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	fs.Parse(os.Args[1:])
	args := fs.Args()
	if len(args) == 0 {
		fs.Usage()
		os.Exit(2)
	}

	st, err := store.Open(*dbPath)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer st.Close()

	cmd, rest := args[0], args[1:]
	switch cmd {
	case "add":
		err = cmdAdd(st, rest)
	case "rescan":
		err = cmdRescan(st, rest)
	case "list", "ls":
		err = cmdList(st)
	case "show":
		err = cmdShow(st, rest)
	case "remove", "rm":
		err = cmdRemove(st, rest)
	case "serve":
		err = cmdServe(st, rest)
	case "export":
		err = cmdExport(st, rest)
	case "import":
		err = cmdImport(st, rest)
	case "service":
		err = cmdService(st, rest)
	case "version", "--version":
		fmt.Println("ct", web.Version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		err = fmt.Errorf("unknown command %q\n\n%s", cmd, usage)
	}
	if err != nil {
		log.Fatal("ct: ", err)
	}
}

func warn(format string, a ...any) { fmt.Fprintf(os.Stderr, "  warning: "+format+"\n", a...) }

func scanOne(st *store.Store, path string) error {
	id, c, err := st.ScanAndSave(path, warn)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	n, zero := 0, 0
	var total int64
	for _, s := range c.Sections {
		n += len(s.Lectures)
		for _, l := range s.Lectures {
			total += l.DurationMs
			if l.DurationMs == 0 {
				zero++
			}
		}
	}
	fmt.Printf("[%d] %s\n    %d sections, %d lectures, %s\n", id, c.Title, len(c.Sections), n, web.FormatDuration(total))
	if zero > 0 {
		fmt.Printf("    %d lecture(s) without a known duration\n", zero)
	}
	return nil
}

func cmdAdd(st *store.Store, paths []string) error {
	if len(paths) == 0 {
		return errors.New("add: give at least one course folder")
	}
	var errs []error
	for _, p := range paths {
		if err := scanOne(st, p); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func parseIDs(args []string) ([]int64, error) {
	var ids []int64
	for _, a := range args {
		id, err := strconv.ParseInt(a, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%q is not a course id (see `ct list`)", a)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func cmdRescan(st *store.Store, args []string) error {
	var ids []int64
	var err error
	if len(args) == 0 || (len(args) == 1 && args[0] == "all") {
		ids, err = st.CourseIDs()
	} else {
		ids, err = parseIDs(args)
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		root, err := st.Root(id)
		if err != nil {
			errs = append(errs, fmt.Errorf("course %d: %w", id, err))
			continue
		}
		if err := scanOne(st, root); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func cmdList(st *store.Store) error {
	cs, err := st.Courses()
	if err != nil {
		return err
	}
	if len(cs) == 0 {
		fmt.Println("No courses yet. Add one with: ct add <folder>")
		return nil
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tDONE\tWATCHED\tTOTAL\tLECTURES\tSECTIONS\tTITLE")
	for _, c := range cs {
		fmt.Fprintf(tw, "%d\t%d%%\t%s\t%s\t%d/%d\t%d\t%s\n", c.ID, int(c.Percent()),
			web.FormatDuration(c.WatchedMs), web.FormatDuration(c.TotalMs), c.Done, c.Lectures, c.SectionCount, c.Title)
	}
	return tw.Flush()
}

func cmdShow(st *store.Store, args []string) error {
	ids, err := parseIDs(args)
	if err != nil {
		return err
	}
	if len(ids) != 1 {
		return errors.New("show: give one course id")
	}
	d, err := st.Course(ids[0])
	if err != nil {
		return err
	}
	fmt.Printf("%s\n%d%% · %s of %s · %d/%d lectures · %d sections\n\n", d.Title, int(d.Percent()),
		web.FormatDuration(d.WatchedMs), web.FormatDuration(d.TotalMs), d.Done, d.Lectures, d.SectionCount)
	for _, s := range d.Sections {
		fmt.Printf("%2d. %s  (%d/%d, %s)\n", s.Position, s.Title, s.Done, s.Progress.Lectures, web.FormatDuration(s.TotalMs))
		for _, l := range s.Lectures {
			mark := " "
			if l.Done() {
				mark = "x"
			}
			fmt.Printf("    [%s] %-60s %8s\n", mark, l.Title, web.FormatClock(l.DurationMs))
		}
	}
	return nil
}

func cmdRemove(st *store.Store, args []string) error {
	ids, err := parseIDs(args)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := st.DeleteCourse(id); err != nil {
			return err
		}
		fmt.Printf("removed course %d\n", id)
	}
	return nil
}

func cmdServe(st *store.Store, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:8080", "listen address (use 0.0.0.0:8080 to reach it from your phone on the same network)")
	open := fs.Bool("open", false, "open the UI in the default browser")
	fs.Parse(args)

	h, err := web.New(st)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	if host == "0.0.0.0" || host == "::" || host == "" {
		host = "localhost"
	}
	u := fmt.Sprintf("http://%s/", net.JoinHostPort(host, port))
	fmt.Printf("Course Tracker on %s  (Ctrl+C to stop)\n", u)
	if *open {
		go openBrowser(u)
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	return srv.Serve(ln)
}

func openBrowser(u string) {
	var cmd string
	switch runtime.GOOS {
	case "darwin":
		cmd = "open"
	case "windows":
		exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
		return
	default:
		cmd = "xdg-open"
	}
	exec.Command(cmd, u).Start()
}
