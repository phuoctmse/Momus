# Momus

[![CI](https://github.com/phuoctmse/Momus/actions/workflows/ci.yml/badge.svg)](https://github.com/phuoctmse/Momus/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

**The god who finds fault. Now he reviews your container images.**

Can the new image replace the old one? Momus runs two images the same way, side
by side, and reports what would break if you swapped them: data that no longer
lands in your volume, old data the new image cannot read, health commands that
stopped working, ports that closed, a shutdown that turned into a kill.

You name the two images. It compares what they do, so there is no rule to write
for each product.

> Early prototype. See [What it has been tested on](#what-it-has-been-tested-on).

## Example

Two official MySQL images. The new one starts and looks healthy, but it refuses
the data that the old one wrote:

```console
$ momus -e MYSQL_ROOT_PASSWORD=momus-only -ready 'mysqladmin ping -h 127.0.0.1' mysql:8.4 mysql:26.10

ok     start           both start
ok     data placement  both write to /var/lib/mysql
...
BREAK  old data        on data written by the old image, the new image exited with code 1; last log lines:
                       ...
                       2026-12-26T12:14:10.562586Z 1 [ERROR] [MY-014060] [Server] Invalid MySQL server upgrade: Cannot upgrade from 80413 to 261000. ...
...
ok     ports           both listen on 3306
ok     user            both run as uid 999
ok     shutdown        both stop on their own with exit code 0

1 of 6 checks found a break. Not checked: 2. (33.3s)
```

`...` marks what is cut here. Going through the version between them works:
momus finds no break from `mysql:8.4` to `mysql:9.7`, nor from there to
`mysql:26.10`.

## Install

Download the file for your system from the
[latest release](https://github.com/phuoctmse/Momus/releases/latest) and unpack
it. There are builds for Linux and macOS (amd64 and arm64) and Windows (amd64).
`checksums.txt` has their SHA-256 sums. To check that a file was built by this
repository:

```sh
gh attestation verify FILE --repo phuoctmse/Momus
```

Or with Go 1.27+. The module path is all lower case:

```sh
go install github.com/phuoctmse/momus@latest
```

## Build and run

Needs Go 1.27+ and Docker on Linux, macOS, WSL or Windows. There are no Go
dependencies.

```sh
go build -o momus .
docker pull OLD && docker pull NEW
./momus -e NAME=value OLD NEW
```

On Windows, build `momus.exe` with `go build -o momus.exe .`. It reaches Docker
through its named pipe. This was tried with Docker Desktop. `scripts/dev.ps1` runs
momus in a Linux container instead:

```powershell
scripts/dev.ps1 run <momus arguments>
scripts/dev.ps1 test
scripts/dev.ps1 e2e
```

`DOCKER_HOST` can name another unix socket (`unix:///path`) or, on Windows,
another pipe on the same machine (`npipe:////./pipe/NAME`).

`scripts/postgres.sh OLD NEW` runs every check on two PostgreSQL images.

`momus -version` prints the version, the commit and the Go version.

Exit code: `0` nothing broke, `1` something broke, `2` could not compare (for
example, the old image itself does not start).

## Checks

| Check | Breaks when | Needs |
| --- | --- | --- |
| start | the new image exits, also while it is being checked, or never becomes ready | |
| data placement | the old image writes to the volume, the new one does not | a volume |
| recreate | data is gone once the container is recreated, or never shows | `-write`, `-read` |
| old data | the new image cannot start on, read or write to the old image's data | `-write` and `-read` to be sure |
| health command | your Compose health command fails on the new image | `-health` |
| ports | a port that was reachable is closed or loopback-only | an amd64 or arm64 image |
| user | never breaks; notes that the uid changed | a `ps` that can print `uid` on the Docker host |
| shutdown | the new image ignores the stop signal and is killed | |

When the new image prints the lines of `-read` in another order, that is a note, not
a break.

A check that could not run is printed as `-` with the reason. It is never
counted as passed.

`-command` replaces the `CMD` of both images, like `command` in a Compose file:
an `ENTRYPOINT` still runs and gets it as arguments. Without it, or when it is
empty, each image runs its own command. momus splits it into arguments, so
nothing expands variables in it.

`-ready`, `-write` and `-read` run without a shell, so they work on images that
have none. `-health` runs through `/bin/sh`, as Docker does for `CMD-SHELL`.
The `-ready` command must be in both images; otherwise momus stops with exit
code 2.

The new image runs `-write` up to three times: once from empty, once after its
container is recreated, and once on the old image's data.

Volumes default to the `VOLUME`s of the old image, or of the new one if the old one
has none. If neither has any, `-write` and `-read` need `-v`.

If you run your image with limits, pass the same ones. They apply to both
images, so a new image that breaks only under them is found:

```sh
momus -read-only -cap-drop ALL -memory 512m OLD NEW
```

## Safety

- **Your data is never mounted.** Only temporary volumes are used; `-v` refuses
  host folders and existing volumes.
- **No network by default.** The containers cannot send mail, run migrations or
  read a queue. `-allow-network` turns that off.
- **Environment values are hidden** in every line momus prints. Short or
  numeric values are shown unless the variable's name looks sensitive.
  A secret written in `-command` is not hidden if an image prints it; use `-e`.
- **Nothing is collected or sent.**
- Access to Docker is equivalent to root on the machine. Do not run images from
  untrusted pull requests on a shared runner.
- If momus itself is killed, `momus clean` removes what it left behind.
  It removes only resources with momus's label, including those of a run
  that is still going.

## Limits

- One container at a time: no Compose files, no dependencies between services.
- `-read-only` makes `/tmp` read-only too, unless a volume is mounted there.
- `ports` is skipped for images that are neither amd64 nor arm64.
- Some data folders are expected to be thrown away and are ignored: `/tmp`,
  `/run`, `/var/cache`, `/var/log`.
- "No break found" means these checks found none. It does not prove the swap is safe.

## What it has been tested on

- Twenty-five small images built `FROM scratch`: twelve broken in one way each,
  three that break only under a limit, two for `-command`, one that only warns,
  one that only changes the order of lines, one without a `VOLUME`, two with data
  that all may read,
  three that behave alike and must raise nothing (`e2e/`).
- Real PostgreSQL 16 binaries in images that imitate the paths and user IDs of
  the official and the hardened image.
- Images pulled from a registry, on Docker Desktop: PostgreSQL 16 to 16, 16 on
  Alpine and 17, PostgreSQL 17 to 18, Redis 7 to 7 and Valkey 8, and nginx to
  nginx-unprivileged.
- Docker Official Images in their newest releases of December 2026, on Docker
  Desktop: PostgreSQL 17 and 18 to 19, MySQL 8.4 and 9.7 to 26.10, MySQL 26.10 to
  MariaDB 13.1, MariaDB 11.8 to 13.1, MongoDB 8.0 and 8.3 to 9.0, Redis 7 to 8 and
  back, RabbitMQ 3.13 and 4.2 to 4.4, InfluxDB 1.8 to 2.10, and nginx 1.30 to 1.31.

## Tests

```sh
go test ./...                       # fast, no Docker
go test -tags e2e -count=1 ./e2e    # about a minute, needs Docker, no registry
```

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md), the [code of conduct](CODE_OF_CONDUCT.md),
[SECURITY.md](SECURITY.md) and the [changelog](CHANGELOG.md).

## The name

In a fable of Aesop, Momus judged what Zeus, Poseidon and Athena had made, and
found fault with all three. He was later thrown out of Olympus.

## License

Apache-2.0. Not affiliated with Docker, Inc.
