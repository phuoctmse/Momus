# Momus

Compares how two container images behave. Read README.md first.

## Rules

- Never mount host folders or existing volumes. Never add a flag that does.
- Network stays off by default.
- Everything printed goes through the masker in `internal/compare/mask.go`.
- A check that did not run is `Skip` with a reason, never `OK`.
- No rule may name a product (no "if postgres"). Judge by comparing the two images.
- If the old image fails, stop with a `BaselineError`; do not blame the new one.
- Standard library only, unless a dependency is agreed on first.
- No comments in code, not even doc comments. Only `//go:build`, `//go:embed`,
  `//nolint:linter` and `#!` lines. Reasons go in `docs/DESIGN.md`.
- Follow `docs/CODING_RULES.md`. A new `//nolint` needs a row there.
- Commit messages and pull request titles follow `CONTRIBUTING.md`.

## Where things are

- `main.go`: output, exit codes
- `input.go`: flags
- `internal/engine/client.go`: Docker Engine API
- `internal/engine/host.go`, `pipe_windows.go`: `DOCKER_HOST`, unix socket, named pipe
- `internal/engine/sockets.go`, `sockets/`: the program that lists open ports;
  after a change to a `.s` file run `scripts/sockets.sh`
- `internal/compare/compare.go`: runs both images, volumes, the upgrade run
- `internal/compare/observe.go`: runs one image, collects facts
- `internal/compare/lines.go`: compares what `-read` printed, line by line
- `internal/compare/written.go`, `ports.go`: where data went, open ports
- `internal/compare/writable.go`: can the new image write to the old data
- `internal/compare/judge.go`: turns facts into checks (`judge`)
- `e2e/`: real containers built FROM scratch; one broken image per check
- `tools/nocomments`: the test that refuses comments
- `tools/commitcheck`: checks commit messages and pull request titles
- `docs/DESIGN.md`: why things are the way they are

## Before saying it works

Run all of these:

```sh
go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run
go vet -tags e2e ./...
go test ./...
go test -tags e2e -count=1 ./e2e
```

If you changed a script or a workflow, also run what the `scripts` job in
`.github/workflows/ci.yml` runs.
A new check needs one image that breaks it, and `base` and `rebuilt` must stay all ok.

## On Windows

`momus.exe` reaches Docker through its named pipe, and all tests run natively.
Only there do they test the pipe. `scripts/dev.ps1` needs Go and Docker Desktop
(Linux containers):

- `scripts/dev.ps1 test`: vet and unit tests, no Docker
- `scripts/dev.ps1 run [flags] OLD NEW`: momus, with its own flags and exit code
- `scripts/dev.ps1 e2e`: the e2e tests, in a separate Docker daemon

If scripts are blocked, put `powershell -ExecutionPolicy Bypass -File` in front.

`run` runs momus in a Linux container and gives it the Docker socket (the same as
root on Docker's VM). The images under test do not get it.
`e2e` uses a privileged container and mounts the source read-only. It removes
tool images it had to pull; `docker pull` them first to keep them.
