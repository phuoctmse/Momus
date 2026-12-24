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

## Where things are

- `main.go`: flags, output, exit codes
- `internal/engine/client.go`: Docker Engine API over the unix socket
- `internal/compare/observe.go`: runs one image, collects facts
- `internal/compare/compare.go`: runs both, turns facts into checks (`judge`)
- `e2e/`: real containers built FROM scratch; one broken image per check

## Before saying it works

Run `go vet -tags e2e ./...`, `go test ./...` and `go test -tags e2e -count=1 ./e2e`.
A new check needs one image that breaks it, and `base` and `rebuilt` must stay all ok.
