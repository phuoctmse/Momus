## What changes and why

## Linked issue

Closes #

## Type of change

feat / fix / docs / test / refactor / perf / build / ci / chore / revert

## How it was tested

Commands and results:

```
```

## Effect on users and safety

Users:

Mounts:

Network:

Masking:

## Checklist

- [ ] `go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run` finds nothing
- [ ] `go vet -tags e2e ./...` passes
- [ ] `go test ./...` passes
- [ ] `go test -tags e2e -count=1 ./e2e` passes
- [ ] A new check has an image that breaks it, and `base` and `rebuilt` stay all ok
- [ ] Behaviour changes have tests
- [ ] CHANGELOG.md has an entry if users notice the change
- [ ] The title and commits follow Conventional Commits
- [ ] One purpose, no unrelated reformatting, no new comments in code
- [ ] No new dependency that was not agreed on first
