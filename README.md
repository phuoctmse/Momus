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

A PostgreSQL image that keeps its data in another folder looks healthy after the
swap, then loses everything when the container is recreated:

```console
$ momus -e POSTGRES_PASSWORD=... pg-sim:official pg-sim:hardened

ok     start           both start
BREAK  data placement  the old image wrote 969 files to /var/lib/postgresql/data, the new one wrote none there; it wrote to /var/lib/postgresql/16/data (969 files, 38.4 MB) instead, which is deleted with the container
...
note   user            uid 999 became 70; files owned by the old uid may not be writable
```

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
| old data | the new image cannot start on, or read, the old image's data | `-read` to be sure |
| health command | your Compose health command fails on the new image | `-health` |
| ports | a port that was reachable is closed or loopback-only | an amd64 or arm64 image |
| user | never breaks; notes that the uid changed | a `ps` that can print `uid` on the Docker host |
| shutdown | the new image ignores the stop signal and is killed | |

A check that could not run is printed as `-` with the reason. It is never
counted as passed.

`-command` replaces the `CMD` of both images, like `command` in a Compose file:
an `ENTRYPOINT` still runs and gets it as arguments. Without it, or when it is
empty, each image runs its own command. momus splits it into arguments, so
nothing expands variables in it.

`-ready`, `-write` and `-read` run without a shell, so they work on images that
have none. `-health` runs through `/bin/sh`, as Docker does for `CMD-SHELL`.
Volumes default to the `VOLUME`s of the old image.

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

- Seventeen small images built `FROM scratch`: nine broken in one way each,
  three that break only under a limit, two for `-command`, one that only warns,
  two that behave alike and must raise nothing (`e2e/`).
- Real PostgreSQL 16 binaries in images that imitate the paths and user IDs of
  the official and the hardened image.
- Images pulled from a registry, on Docker Desktop: PostgreSQL 16 to 16, 16 on
  Alpine and 17, PostgreSQL 17 to 18, Redis 7 to 7 and Valkey 8, and nginx to
  nginx-unprivileged.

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
