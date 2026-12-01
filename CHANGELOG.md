# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.0] - Unreleased

First public release of groundwork, a standard-library-only module for Go
services. `conf` and `app` are the two packages. `app/apptest` is the helper
for tests that need a running app.

`conf` loads environment variables into a struct. The struct is the schema:
field names and struct tags name every variable, and there is no separate
config file format. `app` starts the parts of a process in registration order
and stops them in reverse, including when startup fails. `main` stays a short
function that loads config, registers services, and calls `Run` or `Main`.

Supported Go versions are the two most recent releases, 1.26 and 1.27. The
`go` line in `go.mod` is 1.26, the older of the two. The module imports only
the standard library.

### Added

- `conf` reads configuration with `Load`, `LoadInto`, and `MustLoad`.
  `Prefix` adds a shared name segment. `FromMap` and `FromLookup` replace the
  process environment, which is what tests use so they can run in parallel.
  `ApplyDefaults` fills `default` tags without reading the environment.
  `Strict` reports variables under the prefix that match no field.
  `Describe`, `Inspect`, `Explain`, `Markdown`, and `DotEnv` use the same
  names as `Load`.
- Struct tags are `env` (the variable name, including `/NAME` for an absolute
  name, `-` to skip, and `,inline` to flatten), `default`, `conf`
  (`required` and `secret`), `desc`, `sep`, and `kv`. `required` means the
  variable is present. `secret` masks the value and also reads `NAME_FILE`.
  Supported values include the basic kinds, `time.Duration`, `time.Time`
  (RFC3339), `url.URL`, `slog.Level`, slices, maps, pointers,
  `encoding.TextUnmarshaler`, and decoders registered with `WithDecoder`.
  Nested values that declare `Validate() error` are checked, and every
  problem is returned in one `*Error`.
- `app` runs `Service` values. `New` and `Main` build the process. `Run`
  blocks until the context is canceled, `SIGINT` or `SIGTERM` arrives, or a
  service fails. `WithLogger`, `WithStartTimeout`, `WithStopTimeout`,
  `WithDrainDelay`, `WithSignals`, `WithoutSignals`, and `WithService`
  configure that run. Hooks registered with `BeforeStart`, `AfterStart`,
  `BeforeStop`, and `AfterStop` run around the services. `RunFunc` adapts a
  blocking function. `FromCloser` adapts an `io.Closer`. `Fail`, `Go`, and
  `Logger` use the context passed to `Start`. `State` reports the phase.
- `app/apptest` provides `Start`, which waits until the app reports
  `StateRunning` and shuts it down when the test ends, and a `Service` test
  double.
