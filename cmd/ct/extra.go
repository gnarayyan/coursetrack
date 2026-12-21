package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/gnarayyan/coursetrack/internal/store"
)

func cmdExport(st *store.Store, args []string) error {
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	out := fs.String("o", "", "output file (default: stdout)")
	fs.Parse(args)
	b, err := st.Export()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if *out == "" || *out == "-" {
		_, err = os.Stdout.Write(data)
		return err
	}
	if err := os.WriteFile(*out, data, 0o644); err != nil {
		return err
	}
	notes := 0
	for _, c := range b.Courses {
		for _, l := range c.Lectures {
			notes += len(l.Notes)
		}
	}
	fmt.Fprintf(os.Stderr, "wrote %s: %d courses, %d notes, %d history entries\n", *out, len(b.Courses), notes, len(b.WatchLog))
	return nil
}

type mapFlag map[string]string

func (m mapFlag) String() string { return fmt.Sprint(map[string]string(m)) }
func (m mapFlag) Set(v string) error {
	from, to, ok := strings.Cut(v, "=")
	if !ok || from == "" || to == "" {
		return errors.New("use -map /old/prefix=/new/prefix")
	}
	m[from] = to
	return nil
}

func cmdImport(st *store.Store, args []string) error {
	fs := flag.NewFlagSet("import", flag.ExitOnError)
	remap := mapFlag{}
	fs.Var(remap, "map", "rewrite course folder prefix old=new (repeatable)")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return errors.New("import: give one backup file")
	}
	raw, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	var b store.Backup
	if err := json.Unmarshal(raw, &b); err != nil {
		return fmt.Errorf("%s is not a coursetrack backup: %w", fs.Arg(0), err)
	}
	rep, err := st.Import(&b, remap, warn)
	if err != nil {
		return err
	}
	fmt.Println(rep)
	return nil
}

const unitName = "coursetrack.service"

func userPaths() (unit, desktop string, err error) {
	cfg, err := os.UserConfigDir()
	if err != nil {
		return "", "", err
	}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		home, _ := os.UserHomeDir()
		data = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(cfg, "systemd", "user", unitName), filepath.Join(data, "applications", "coursetrack.desktop"), nil
}

func systemctl(args ...string) error {
	cmd := exec.Command("systemctl", append([]string{"--user"}, args...)...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// quoteExec quotes an argument for a systemd ExecStart line.
func quoteExec(s string) string {
	if !strings.ContainsAny(s, " \t\"'\\$%") {
		return s
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `$$`, `%`, `%%`)
	return `"` + r.Replace(s) + `"`
}

func cmdService(st *store.Store, args []string) error {
	if len(args) == 0 {
		return errors.New("service: use install, uninstall or status")
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return errors.New("service: systemd (systemctl) not found; run `ct serve` from your session's autostart instead")
	}
	unit, desktop, err := userPaths()
	if err != nil {
		return err
	}
	switch args[0] {
	case "install":
		fs := flag.NewFlagSet("service install", flag.ExitOnError)
		addr := fs.String("addr", "127.0.0.1:8080", "listen address")
		fs.Parse(args[1:])
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if exe, err = filepath.EvalSymlinks(exe); err != nil {
			return err
		}
		if strings.Contains(exe, "go-build") {
			return errors.New("service: install from a built binary (go install ./cmd/ct), not `go run`")
		}
		content := fmt.Sprintf(`[Unit]
Description=Course Tracker web UI
After=default.target

[Service]
ExecStart=%s -db %s serve -addr %s
Restart=on-failure
RestartSec=3

[Install]
WantedBy=default.target
`, quoteExec(exe), quoteExec(st.Path()), quoteExec(*addr))
		if err := os.MkdirAll(filepath.Dir(unit), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(unit, []byte(content), 0o644); err != nil {
			return err
		}
		host := *addr
		if strings.HasPrefix(host, "0.0.0.0:") || strings.HasPrefix(host, ":") {
			host = "localhost:" + host[strings.LastIndex(host, ":")+1:]
		}
		url := "http://" + host + "/"
		entry := fmt.Sprintf("[Desktop Entry]\nType=Application\nName=Course Tracker\nComment=Track your video course progress\nExec=xdg-open %s\nIcon=video-x-generic\nCategories=Education;\nTerminal=false\n", url)
		if err := os.MkdirAll(filepath.Dir(desktop), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(desktop, []byte(entry), 0o644); err != nil {
			return err
		}
		if err := systemctl("daemon-reload"); err != nil {
			return err
		}
		if err := systemctl("enable", "--now", unitName); err != nil {
			return err
		}
		fmt.Printf("installed %s\n          %s\nCourse Tracker now starts at login on %s\n", unit, desktop, url)
		return nil
	case "uninstall":
		systemctl("disable", "--now", unitName)
		for _, p := range []string{unit, desktop} {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		systemctl("daemon-reload")
		fmt.Println("removed the Course Tracker service and launcher entry")
		return nil
	case "status":
		return systemctl("status", "--no-pager", unitName)
	}
	return fmt.Errorf("service: unknown action %q", args[0])
}
