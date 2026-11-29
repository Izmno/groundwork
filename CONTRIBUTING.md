# Contributing to groundwork

Thanks for helping. groundwork is a small library, and the bar is a small,
predictable API with tests that fail loudly.

## What belongs here

`conf` loads environment variables into a struct. `app` starts and stops the
parts of a process. Both stay on the standard library. New infrastructure
integrations should be separate modules that depend on groundwork, not new
dependencies of this one.

## Clean room

Write original code for this repository. Do not copy or adapt source from
proprietary, employer-owned, or internal libraries. Use the public docs and
the standard library as references, and keep names generic.

## Development

Supported toolchains are the latest two Go releases (currently 1.26 and 1.27).
The `go` line in `go.mod` is the older of the two.

```bash
go test -race -count=1 ./...
go vet ./...
golangci-lint run
```

CI runs those on every pull request. Please run them locally before pushing.

## Design

- Exported names need a doc comment that starts with the name.
- Prefer a compile-time-checked option (`func(*App)`, `conf.Option`) over a
  new required argument.
- `conf` behavior flags live in the `conf` struct tag. The `env` tag is only
  the variable name. Add a flag by extending the parser and documenting it.
- Shutdown in `app` must keep going when a service fails. Startup may stop at
  the first error, but anything already started must be stopped.
- Tests should be table-driven, safe under `go test -race`, and free of
  process-global environment mutation unless the test is explicitly not
  parallel. Use `conf.FromMap` for config tests.

## Commits

Write commit messages in the imperative, and say why the change exists when
the diff does not make that obvious.
