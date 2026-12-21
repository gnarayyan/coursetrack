# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
Each release's section here becomes its GitHub Release notes.

## [Unreleased]

## [0.2.0] - 2026-12-22

First public release.

### Added

- **Courses:** `ct add` scans a course folder into sections and lectures in
  natural order (`2.` before `10.`), with durations read natively from
  MP4/MOV/M4V and through `ffprobe` for other formats. `ct rescan` keeps your
  progress and only re-reads files that changed.
- **Subtitles and resources:** `.srt`/`.vtt` files next to a video become
  selectable subtitles (SRT is converted to WebVTT). Other files become
  resources attached to the matching lecture, section or course; text files
  render with clickable links and HTML files open in a sandbox.
- **Progress:** resume where you left off on any device, partial progress for
  half-watched lectures, automatic completion at 90% watched, and mark
  lectures or whole sections done with undo.
- **Player:** remembered playback speed and subtitle language, time left at
  the current speed, an "Up next" countdown, the course outline beside the
  video, and keyboard shortcuts (`?` lists them).
- **Notes:** timestamped notes per lecture with click-to-seek, inline edit and
  delete with undo, and a printable notes page per course.
- **Stats:** daily goal, current and best streak, a 26-week activity heatmap,
  a 30-day chart with a table view, and an estimated finish date per course.
- **Web UI:** responsive layout with a sidebar on desktop and a tab bar on
  phones, light/dark/system themes, and an installable, offline-capable PWA.
- **Backup:** `ct export` / `ct import` (and the Settings page) to move
  progress, notes, history and settings between machines; imports merge and
  are safe to repeat, with `-map` for moved folders.
- **Autostart:** `ct service install` runs the web UI at login as a systemd
  user service and adds a launcher entry.
- **Distribution:** prebuilt archives for Linux, macOS and Windows, Linux
  `.deb` and `.rpm` packages, and `SHA256SUMS` on every GitHub Release.

[Unreleased]: https://github.com/gnarayyan/coursetrack/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/gnarayyan/coursetrack/releases/tag/v0.2.0
