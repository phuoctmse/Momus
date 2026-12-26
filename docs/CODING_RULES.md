# Coding rules

Each rule names what enforces it. "review" means that only a person checks it.
The reasons behind the design are in [DESIGN.md](DESIGN.md).

## Safety

| Rule | Enforced by |
| --- | --- |
| Never mount host folders or existing volumes. Never add a flag that does. | `TestCheckVolumeRefusesRealData`, review |
| Network stays off by default. | `TestNoNetworkByDefault` (e2e) |
| Everything momus prints goes through the masker in `internal/compare/mask.go`. | `TestHidesSecretsPrintedByTheImage` (e2e), forbidigo, review |
| Only a `main.go` may use `os.Stdout` and `os.Stderr`. | forbidigo |
| A check that did not run is `Skip` with a reason, never `OK`. | review |
| No rule names a product. Judge by comparing the two images. | review |
| If the old image fails, stop with a `BaselineError`. | `TestRefusesABrokenBaseline` (e2e) |
| Standard library only. | depguard |

## Go

| Rule | Enforced by |
| --- | --- |
| No comments. Only `//go:build`, `//go:embed` and `//nolint:linter` lines. | `TestRepositoryHasNoComments` |
| A reason that the code cannot show goes in `docs/DESIGN.md`. | review |
| Format with gofumpt. Group imports: standard library, then this module. | gofumpt, gci |
| Lines have at most 120 characters. | lll |
| Names say what a thing is. One letter is only for receivers and for use close to the declaration. | varnamelen, review |
| Initialisms are in one case: `ID`, `URL`, `UIDs`. | staticcheck, revive |
| Do not name anything after a built-in, such as `new` or `print`. | predeclared, revive |
| Repeated words and unexplained numbers are constants. | goconst, mnd |
| Check every error, except from printing and from closing something that was only read. | errcheck |
| Compare errors with `errors.Is`, `errors.As` or `errors.AsType`. | errorlint |
| Error types end in `Error`. | errname |
| Error text starts in lower case and has no final period. | staticcheck, revive |
| Do not shadow a variable that is still used later. | govet |
| Pass the context on. Do not store it in a struct. | contextcheck, containedctx, noctx |
| Cleanup must also run after an interruption: use `cleanupContext`. | `TestInterruptedRunCleansUp` (e2e), review |
| Set up the cleanup before creating the thing it removes. | `TestInterruptedRunCleansUp` (e2e), review |
| Close every response body. | bodyclose |
| A function has at most 60 lines and 40 statements. | funlen |
| A function has cyclomatic and cognitive complexity of at most 15. | cyclop, gocognit |
| No named results. | nonamedreturns |
| No global variables, except compiled patterns and the version. | gochecknoglobals |
| No `init` functions. | gochecknoinits |
| No unused code. | unused, unparam |

## Tests

| Rule | Enforced by |
| --- | --- |
| Tests use only the standard library. | depguard |
| Unit tests need no Docker and run in parallel, unless they change the process. | paralleltest, review |
| A new check has one e2e image that breaks it. `base` and `rebuilt` stay all ok. | e2e tests, review |
| Helpers call `t.Helper()`. Tests use `t.Context()` and `t.TempDir()`. | thelper, usetesting |
| A behaviour change comes with a test. | review |

## Scripts

| Rule | Enforced by |
| --- | --- |
| No comments in shell, PowerShell, YAML and TOML. A `#!` first line stays. | `TestRepositoryHasNoComments` |
| Shell passes shellcheck with every check on. | shellcheck |
| PowerShell passes PSScriptAnalyzer and parses in 5.1 and 7. | PSScriptAnalyzer |
| `scripts/dev.ps1` works in Windows PowerShell 5.1 and PowerShell 7. | review |
| A script removes only what it created. | review |

## Workflows

| Rule | Enforced by |
| --- | --- |
| Workflows pass actionlint. | actionlint |
| Pin actions to a full commit SHA and tools to an exact version. | review |
| Give each job the least permissions it needs. | review |
| Pass untrusted text, such as a pull request title, through `env`, never into the script. | actionlint, review |

## Commits and pull requests

| Rule | Enforced by |
| --- | --- |
| Commit messages and pull request titles follow [CONTRIBUTING.md](../CONTRIBUTING.md). | `tools/commitcheck` |

The checker knows an imperative subject only by its first word: it refuses words
that end in `ed` or `ing`, and some common others. Merges, reverts made by git
and Dependabot's messages pass.

## Linters that are off

`.golangci.yml` turns on every linter of golangci-lint v2.16.0 except these.

| Linter | Why it is off |
| --- | --- |
| arangolint | momus does not use ArangoDB. |
| clickhouselint | momus does not use ClickHouse. |
| err113 | It wants a fixed error value for every message. Most of ours are only read by a person. |
| exhaustruct, exhaustruct_v5 | Leaving a field at its zero value is normal Go. |
| ginkgolinter | momus does not use Ginkgo. |
| gocyclo | cyclop measures the same. |
| godoclint | It checks doc comments. |
| godot | It checks comments. |
| godox | It checks comments. |
| goheader | It wants a comment at the top of each file. |
| gomodguard, gomodguard_v2 | depguard already refuses every outside module. |
| loggercheck | momus uses no logging library. |
| noinlineerr | `if err := f(); err != nil` keeps `err` in the smallest scope. |
| prealloc | It is about speed, and its documentation says to profile first. |
| promlinter | momus does not use Prometheus. |
| protogetter | momus does not use Protocol Buffers. |
| spancheck | momus does not use OpenTelemetry. |
| testifylint | momus does not use testify. |
| testpackage | The unit tests check unexported functions. |
| unqueryvet | momus has no SQL. |
| wrapcheck | Wrapping would change the messages that users see. Docker's own message is shown as it is. |
| wsl | Replaced by wsl_v5, which is on. |
| zerologlint | momus does not use zerolog. |

Parts of linters that are off:

| Rule | Why it is off |
| --- | --- |
| gosec G104, revive `unhandled-error` | errcheck does the same. |
| govet `fieldalignment` | Fields are ordered for the reader. |
| revive `exported`, `package-comments`, `comments-density`; staticcheck ST1000, ST1020, ST1021, ST1022 | They demand comments. |
| revive `add-constant` | goconst and mnd do the same. |
| revive `cognitive-complexity`, `cyclomatic`, `function-length`, `line-length-limit` | gocognit, cyclop, funlen and lll do the same. |
| revive `flag-parameter` | One boolean that picks the output format is clear. |
| revive `max-public-structs` | The Docker client has one struct for each kind of answer. |
| PSScriptAnalyzer `PSProvideCommentHelp` | It demands comments. |
| PSScriptAnalyzer `PSAvoidUsingPositionalParameters` | `Invoke-Checked docker @(...)` reads like the command it runs. |

Exclusions by path, in `.golangci.yml`:

| Path | Linter | Why |
| --- | --- | --- |
| `e2e/` | paralleltest | The tests share one Docker and check that nothing is left behind. |
| `e2e/fixture/` | gosec G204, G302, G304, G306, G702, G703 | The fixture runs the command and writes the file that its test names, sometimes open to all. |
| tests | gosec G204 | The tests build their own commands. |
| `_windows_test.go` files | gosec G103 | The tests make a pipe server with Windows calls, which take pointers. |
| tests | goconst | Repeated input is easier to read in a test table. |
| `main.go` files | forbidigo, for `os.Stdout` and `os.Stderr` | Output starts there. |

## Every `//nolint`

| Where | Linter | Why the finding is wrong |
| --- | --- | --- |
| `internal/engine/client.go`, `baseURL` | revive | The URL goes over a unix socket or a named pipe, so there is no TLS to use. |
| `internal/engine/client.go`, `New` | staticcheck | "Docker" is a name, so it keeps its capital. |
| `internal/engine/client.go`, `apiError` | errcheck | If the body breaks off, the part that arrived is still the best message. |
| `tools/commitcheck/main.go`, `readCommits` | gosec | git runs without a shell, and the range comes after `--end-of-options`. |

A new `//nolint` needs a row here.
