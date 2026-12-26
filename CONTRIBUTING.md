# Contributing

Read [README.md](README.md) first. Work is tracked in
[issues](https://github.com/phuoctmse/Momus/issues). A small place to start is
the [good first issue](https://github.com/phuoctmse/Momus/issues?q=is%3Aissue+is%3Aopen+label%3A%22good+first+issue%22)
label. By taking part you agree to the [code of conduct](CODE_OF_CONDUCT.md).

## Issues

- Search the open and closed issues first.
- One problem per issue.
- Use the matching form: bug, wrong result, feature request or task.
- Never paste secrets. Remove them from commands, output and logs.
- Security reports do not go in issues. Use the
  [private form](https://github.com/phuoctmse/Momus/security/advisories/new).
  See [SECURITY.md](SECURITY.md).

## Build

You need Go 1.27+ and Docker. There are no Go dependencies.

```sh
go build -o momus .
```

momus talks to Docker over a unix socket, or over a named pipe on Windows.
CI tests the named pipe only against a server made by the unit tests. It was
tried by hand with Docker Desktop (Docker 29.9.3).

## Run the tests

```sh
go vet -tags e2e ./...
go test ./...
go test -tags e2e -count=1 ./e2e
```

The first two need no Docker. The unit tests also fail when code has a comment.
The last one needs Docker and no registry. It builds its own images, removes
them at the end, and fails if it leaves a container or volume behind. It ignores what momus or another test run creates on
the same Docker. Do not run `momus clean` meanwhile: it also removes what a
running test uses.

A test run that was killed leaves its images behind. When no other test run is
active, remove them with
`docker image prune --all --filter label=momus-fixture`.

The `ports` check reads the host's `/proc`. It is skipped when Docker runs in
another machine or VM, as Docker Desktop does, and the end-to-end cases that
expect every check to run then fail.

| System | Notes |
| --- | --- |
| Linux | Run the three commands above with Docker on the same machine. |
| macOS | Not tried. With Docker in a VM, expect the `ports` failures above. |
| WSL | Needs Go inside WSL. With Docker Desktop, expect the `ports` failures above. |
| Windows | Use `scripts/dev.ps1`. The three commands above also run natively, and only there test the named pipe; expect the `ports` failures above. |

The end-to-end tests also pass in a `golang:1.27` Linux container that has the
Docker CLI, the Docker socket and `--pid=host`, on Docker Desktop.

On Windows:

```powershell
scripts/dev.ps1 run <momus arguments>
scripts/dev.ps1 test
scripts/dev.ps1 e2e
```

## Run the linter

```sh
go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run
```

Use this version. Another one finds other things. CI also runs shellcheck,
PSScriptAnalyzer and actionlint, see the `scripts` job in
[ci.yml](.github/workflows/ci.yml).

## A new check

- One end-to-end image that breaks it, in `e2e/`.
- The `base` and `rebuilt` images must stay all ok.
- A check that did not run is `Skip` with a reason.
- A row in the check table in [README.md](README.md).

## Project rules

| Rule | Why |
| --- | --- |
| Never mount host folders or existing volumes. Never add a flag that does. | The new image could change or destroy real data. |
| Network stays off by default. | The containers must not send mail, run migrations or read a queue. |
| Everything printed goes through the masker in `internal/compare/mask.go`. | Environment values often hold secrets, and images print them. |
| A check that did not run is `Skip` with a reason, never `OK`. | It must never be counted as passed. |
| No rule may name a product. Judge by comparing the two images. | You name two images and there is no rule to write for each product. |
| If the old image fails, stop with a `BaselineError`. | There is nothing to compare with, and the new image is not to blame. |
| Standard library only, unless a dependency is agreed on first. | momus has no Go dependencies. |

More rules for code are in [docs/CODING_RULES.md](docs/CODING_RULES.md). Do not
write comments in code. Only lines a tool needs are allowed: `//go:build`,
`//go:embed`, `//nolint` with its linter name, and `#!` lines.

## Commit messages

Use [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/):
`type(optional scope): subject`.

- Types: `feat`, `fix`, `docs`, `test`, `refactor`, `perf`, `build`, `ci`,
  `chore`, `revert`.
- The subject is imperative, starts in lower case and has no final period.
- The whole first line is at most 72 characters.

| Good | Bad | Problem |
| --- | --- | --- |
| `fix(compare): mask passwords in URLs` | `Fixed masking.` | no type, past tense, capital, period |
| `feat: add a check for the working folder` | `feat: Added a new check` | capital, past tense |
| `docs: explain the exit codes` | `update README` | no type |

CI checks every commit and the pull request title. To check each message when
you commit, turn on the hook. It needs Go:

```sh
git config core.hooksPath .githooks
```

## Pull requests

- Name the branch `type/short-name`, for example `fix/mask-urls`.
- One purpose per pull request.
- The title has the same format as a commit message.
- Link the issue with `Closes #N`.
- All checks are green.
- Every behaviour change comes with tests.
- Add a [CHANGELOG.md](CHANGELOG.md) entry when users notice the change.
- No unrelated reformatting.
- Answer review comments before the merge.
- Pull requests are squash merged.
