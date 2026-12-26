# Changelog

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Changed

- `-write` runs two more times on the new image: on its own data after the
  container is recreated, and on the old data.
- `-write` and `-read` are refused with exit code 2 when there is no volume to keep
  the data in. They were ignored before.

### Fixed

- A `-ready` command that one image does not have stops the run with exit code 2 and
  names the image. It was reported as a break of the new image or a failed
  baseline.
- When the old image has no `VOLUME`, momus uses the ones of the new image. The
  checks about data were skipped before, so a break could be missed.
- The report shows up to 25 log lines of a container that exits, not 6, and says
  when earlier ones are left out. The reason was cut off when an image prints
  advice after it.
- `data placement` counts a volume that is mounted inside another one on its own.
  Data that the new image put in an anonymous volume below the volume under test
  was only a note, not a break. Data in a volume under test below an anonymous
  one was noted as written outside.
- `old data` is a break when the new image can read the data of the old one but not
  write to it, for example after a change from root to another user. It was ok
  before. An image that is killed only when it stops on the old data gets a note.
- When the old image wrote nothing to the volumes, `data placement` says where it
  wrote instead.
- The same lines of `-read` in another order are a note, not a break. `old data`
  said that the new image does not see the data, and `recreate` said that data was
  lost when the new image changed the order after a restart. An old image that
  changes its own order no longer makes both checks a skip.
- Lines of `-read` that differ only in the white space at their ends, such as the
  indent, are a note too, not a break.
- When the new image does not read the old data, `old data` names a line that is
  missing, or one that is too many. It showed only the first line of the new answer.

## [0.1.0] - 2026-12-26

### Added

- `momus OLD NEW` runs two images side by side on temporary volumes and reports
  what would break if the new one replaced the old one.
- Checks: start, data placement, recreate, old data, health command, ports,
  user and shutdown. A check that could not run is reported as skipped, with
  the reason.
- Flags: `-e`, `-v`, `-user`, `-ready`, `-write`, `-read`, `-health`,
  `-timeout`, `-settle`, `-stop-timeout`, `-allow-network` and `-json`.
- `-command` replaces the command of both images, like `command` in Compose.
- `-read-only`, `-cap-drop` and `-memory` run both images with a read-only root
  file system, fewer capabilities and a memory limit.
- `momus -version` prints the version, the commit and the Go version.
- `momus clean` removes containers and volumes left by interrupted runs.
- `momus.exe` reaches Docker on Windows through its named pipe, by default
  `npipe:////./pipe/docker_engine`.
- Releases have a zip file with `momus.exe` for Windows on amd64.
- `ports` works wherever Docker runs, also in a VM as with Docker Desktop, on
  amd64 and arm64. It needs no access to the host's processes.
- Exit codes: 0 nothing broke, 1 something broke, 2 could not compare.
- Containers have no network by default.
- Environment values are masked in what momus prints.
- Host folders and existing volumes are refused.
- `scripts/postgres.sh` runs every check on two PostgreSQL images.
- End-to-end tests with images built `FROM scratch`.

### Fixed

- A `-v` path given twice is used once instead of stopping the run.
- When the Docker host's `ps` cannot print the uid, as with BusyBox, only the
  `user` check is skipped instead of stopping the run.
- Each line of an environment value with several lines is masked, so a cut log no
  longer shows part of a private key.
- `old data` no longer blames the new image when the old image cannot use its own
  data after a restart either. The check is skipped.
- An image that exits after it became ready, for example during `-write`, is a
  break of the new image or a failed baseline, instead of an unexplained error.
- `recreate` is no longer ok when `-read` prints nothing on the new image (a
  break) or something else than on the old one (a note).
- Data that `-read` prints together with a warning on standard error no longer
  counts as lost. `old data` shows a new warning as a note.
- `data placement` no longer says that both images write to a volume that the old
  image did not use.
- `shutdown` says so when only the old image ignores the stop signal.

[Unreleased]: https://github.com/phuoctmse/Momus/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/phuoctmse/Momus/releases/tag/v0.1.0
