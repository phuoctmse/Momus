# Changelog

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Added

- `momus OLD NEW` runs two images side by side on temporary volumes and reports
  what would break if the new one replaced the old one.
- Checks: start, data placement, recreate, old data, health command, ports,
  user and shutdown. A check that could not run is reported as skipped, with
  the reason.
- Flags: `-e`, `-v`, `-user`, `-ready`, `-write`, `-read`, `-health`,
  `-timeout`, `-settle`, `-stop-timeout`, `-allow-network` and `-json`.
- `momus -version` prints the version, the commit and the Go version.
- `momus clean` removes containers and volumes left by interrupted runs.
- `momus.exe` reaches Docker on Windows through its named pipe, by default
  `npipe:////./pipe/docker_engine`. It skips the `ports` check. Not yet tried
  with a real Docker.
- Exit codes: 0 nothing broke, 1 something broke, 2 could not compare.
- Containers have no network by default.
- Environment values are masked in what momus prints.
- Host folders and existing volumes are refused.
- `scripts/postgres.sh` runs every check on two PostgreSQL images.
- End-to-end tests with images built `FROM scratch`.
