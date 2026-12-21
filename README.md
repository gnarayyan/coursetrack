# coursetrack (`ct`)

[![CI](https://github.com/gnarayyan/coursetrack/actions/workflows/ci.yml/badge.svg)](https://github.com/gnarayyan/coursetrack/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/gnarayyan/coursetrack?sort=semver)](https://github.com/gnarayyan/coursetrack/releases/latest)
[![Go Reference](https://pkg.go.dev/badge/github.com/gnarayyan/coursetrack.svg)](https://pkg.go.dev/github.com/gnarayyan/coursetrack)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Track your progress through video courses stored on disk: sections, lecture
lengths, resume positions, notes, daily stats and streaks. It is a single Go
binary with a local SQLite database and a responsive web UI. It works fully
offline, with no account and no cloud.

## Install

Download a build from the [latest release](https://github.com/gnarayyan/coursetrack/releases/latest):

| Platform | File |
|---|---|
| Debian / Ubuntu | `coursetrack_<version>_amd64.deb` (or `_arm64`): `sudo apt install ./coursetrack_*.deb` |
| Fedora / RHEL | `coursetrack-<version>-1.x86_64.rpm` (or `.aarch64`): `sudo dnf install ./coursetrack-*.rpm` |
| Linux, macOS | `ct_<version>_<os>_<arch>.tar.gz`: extract and put `ct` on your PATH |
| Windows | `ct_<version>_windows_amd64.zip` |

Check downloads with `sha256sum -c SHA256SUMS --ignore-missing`.

Or install with Go (1.27+):

```sh
go install github.com/gnarayyan/coursetrack/cmd/ct@latest
```

Or build from a clone with `make install`.

It is pure Go (no cgo). MP4/MOV/M4V durations are read natively. For
MKV/WebM/AVI, `ct` uses `ffprobe` if it's installed.

## Use

```sh
ct add "~/Videos/gRPC [Golang] Master Class - Build Modern API _ Microservices"
ct serve -open                # web UI at http://127.0.0.1:8080
ct serve -addr 0.0.0.0:8080   # also reachable from your phone on the same Wi-Fi
ct list                       # courses with % done, watched/total time
ct show 1                     # sections and lectures of course 1
ct rescan                     # re-read every course folder; progress is kept
ct remove 1                   # forget a course (never deletes video files)
ct export -o backup.json      # progress, notes, history, settings
ct import [-map /old=/new] backup.json
ct service install            # start the UI at login (systemd user service)
ct service uninstall | status
```

The database is `~/.local/share/coursetrack/ct.db`. Override it with `CT_DB=...` or `ct -db path ...`.
Databases from older versions are upgraded automatically.

## Folder layout it understands

```
Course Name/
  1. Intro/                    ← section (numbered folders sort numerically)
    1. Welcome.mp4             ← lecture
    1. Welcome-id_ID.srt       ← subtitles for "1. Welcome" (Indonesian)
    1. External URLs.txt       ← resource, attached to lecture 1 (same number)
  2. Code Download/            ← folder without videos: a "resources" section
    Code Download.html
  10. Advanced/
  Bonus Resources.txt          ← course-level resource
  bonus.mp4                    ← videos in the root go to an "Unsectioned" section
```

Subtitles named `<video>.srt`, `<video>-<lang>.srt`, `<video>_<lang>.vtt` and
similar attach to that video. SRT is converted to WebVTT on the fly.

## Web UI

- **Home:** a "Continue watching" card that resumes where you stopped, today's minutes against your daily goal, your streak, and course cards with progress rings and an estimated finish date.
- **Course page:** a header with progress, a filter box (press `/`) and a "Hide completed" switch. Sections are collapsible and each has its own progress. Tick a lecture to mark it done, or mark a whole section done or reset it; every action can be undone. Lectures show how much of them you've watched, plus their notes and resources.
- **Player:**
  - It resumes where you left off on any device and remembers your speed and subtitle choice.
  - It shows the time left at your current speed.
  - When a lecture ends, an "Up next" card counts down to the next one.
  - The course outline sits beside the video.
  - A lecture counts as **done once 90% of it has been played**. Partially watched lectures count toward progress.
- **Notes:** timestamped notes on each lecture (press `M`). Click a timestamp to seek. Notes can be edited, deleted (with undo) and printed per course.
- **Stats:** today vs goal, current and best streak, the last 7 days and all time, a 26-week activity heatmap, a 30-day bar chart (with a table view) and your pace and finish date per course.
- **Settings:** theme (system, light or dark), daily goal, default speed, subtitle language, auto-play next, backup download and restore.

### Keyboard shortcuts (player)

| Key | Action | Key | Action |
|---|---|---|---|
| Space / K | play / pause | N / P | next / previous lecture |
| ← → | seek 5 s | D | toggle done |
| J / L | seek 10 s | M | note at current time |
| , / . | slower / faster | C | cycle subtitles |
| F | fullscreen | ? | help |

## How progress is counted

- **Progress %** = (time of completed lectures + time played in unfinished ones) ÷ total course length.
- **Watch time** for stats is real time spent playing, logged per day.
- **Pace** is your average daily watch time for a course over the last 14 days. The finish estimate is the time left divided by that pace.
- **Streak:** consecutive days that reach your daily goal (or that have any watching at all, if the goal is 0). Today doesn't break a streak until it's over.

## Install as an app, start at login

`ct serve` is an installable web app (PWA). On the desktop, open
`http://localhost:8080` and choose *Install* in the browser. Phones reaching
it over plain `http://` on your LAN can only *Add to Home screen*, because
browsers require HTTPS for a full install.

`ct service install` writes `~/.config/systemd/user/coursetrack.service` (and
a launcher entry) so the server starts when you log in. Run it from an
installed binary, not `go run`.

## Rescanning

`ct rescan` (or the button on a course page) matches lectures by their path
inside the course folder:

- New files are added.
- Files that vanished are hidden. Their progress and notes come back if the file returns.
- Durations are only re-read for files whose size or mtime changed.
- Subtitles and resources are refreshed.

## Backup

`ct export` (or Settings → Download backup) writes a JSON file containing:

- progress and resume positions
- notes
- daily watch history
- settings

`ct import` merges a backup into the current database:

- It keeps the later completion and the larger watched time.
- It adds notes that aren't already there.
- Importing the same file twice is safe.
- If your course folders moved, add `-map /old/prefix=/new/prefix`.

## Security note

`ct serve` binds to `127.0.0.1` by default. With `-addr 0.0.0.0:...`, anyone on
your network can:

- see your courses and notes
- play the videos
- add folders from your disk by path

Only do this on a trusted network. Cross-site requests are refused. HTML
files that come with a course are served in a sandbox: no scripts, and no
access to the app.

## Development

```sh
make help                # list all targets
make check               # gofmt check, go vet, tests: what CI runs
make serve               # build and open the UI against your database
make release             # archives, .deb/.rpm and SHA256SUMS in dist/
make icons               # regenerate PWA PNG icons
```

## CI and releases

GitHub Actions runs two workflows:

- **CI** (`.github/workflows/ci.yml`) runs on every push to `master`/`main` and on every pull request. It runs the lint checks, the tests with the race detector and a build, on Linux and macOS.
- **Release** (`.github/workflows/release.yml`) runs when you push a `v*` tag. It runs `make check` and then `make release`, and publishes a GitHub Release with:
  - archives for Linux, macOS and Windows (amd64/arm64)
  - Linux `.deb` and `.rpm` packages
  - `SHA256SUMS`

  The release notes include download instructions and an automatic changelog. Tags with a hyphen (such as `v0.3.0-rc.1`) are published as pre-releases.

The release notes are the version's section of [CHANGELOG.md](CHANGELOG.md),
followed by a download table. The workflow fails if that section is missing,
or if the tag doesn't match `defaultVersion` in `cmd/ct/main.go`.

To cut a release:

1. Move the `[Unreleased]` entries in `CHANGELOG.md` under `## [X.Y.Z] - date`
   and set `defaultVersion` to `X.Y.Z`. Commit.
2. Run `make tag VERSION=X.Y.Z`, then `git push origin HEAD vX.Y.Z`.

Preview the notes with `make release-notes VERSION=X.Y.Z`.

To rebuild an existing tag, open *Actions → Release → Run workflow* and enter the tag.

Static files are embedded in the binary and served from a content-hashed path
(`/static/<hash>/…`). Browsers and the service worker can cache them
indefinitely and still pick up new versions immediately.

## Contributing

Issues and pull requests are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md),
and report security problems privately as described in [SECURITY.md](SECURITY.md).
Notable changes are listed in [CHANGELOG.md](CHANGELOG.md).

## License

[MIT](LICENSE)
