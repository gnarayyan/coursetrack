# Contributing

Thanks for helping improve coursetrack! Bug reports, ideas and pull requests
are all welcome.

## Getting started

You need Go 1.27 or newer. Everything else is fetched by Go.

```sh
git clone https://github.com/gnarayyan/coursetrack
cd coursetrack
make check          # gofmt check, go vet, tests
make serve DB=/tmp/ct-dev.db   # run the UI against a throwaway database
```

Use a throwaway database (`DB=…` or `CT_DB=…`) while developing so your real
progress is never touched. `make help` lists every target.

## Project layout

| Path | What lives there |
|---|---|
| `cmd/ct` | the command-line tool |
| `internal/scan` | turns a course folder into sections, lectures, subtitles and resources |
| `internal/store` | SQLite schema and migrations, progress, notes, stats, backup |
| `internal/web` | HTTP server, templates, and the static JS/CSS (no build step) |
| `packaging` | `.deb`/`.rpm` definitions |

## Pull requests

- Keep each pull request focused on one change, and add tests for behaviour
  changes (`go test ./...`).
- Run `make check` before pushing; CI runs the same checks plus the race
  detector.
- Changing the database schema? Add a new step to the end of the migrations
  list in `internal/store/migrate.go`; never edit an existing step.
- Add a line under `## [Unreleased]` in `CHANGELOG.md` describing the change
  from a user's point of view.
- The UI must keep working without a network connection: no CDNs, external
  fonts or trackers.

## Releasing (maintainers)

1. Move the `[Unreleased]` entries in `CHANGELOG.md` into a new
   `## [X.Y.Z] - YYYY-MM-DD` section, update the compare links at the bottom,
   and bump `defaultVersion` in `cmd/ct/main.go`.
2. Commit, then run `make tag VERSION=X.Y.Z` (checks the changelog and a clean
   tree, then creates the tag) and `git push origin master vX.Y.Z`.
3. The Release workflow builds every package and publishes the GitHub Release
   using that changelog section as its notes.

By contributing you agree that your contributions are licensed under the
[MIT License](LICENSE).
