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

### Fixed

- `StopTimeouter` is spelled correctly. The previous spelling, `StopTimouter`,
  is still exported as a deprecated alias (#11).
- `conf.DotEnv` comments out an optional variable that has nothing to write,
  so a generated dotenv file can be loaded. An empty assignment would count
  as set and would not parse for types such as `time.Duration` and
  `slog.Level` (#10).
- `WithStartTimeout` no longer cancels a `RunFunc` worker when `Start`
  returns. A `Start` that returns nil after the deadline is stopped (#2, #5).
- A signal or a canceled context during startup stops services that already
  started and returns `ErrStartupAborted`. The same events after the app is
  running are a clean shutdown. A cancel or a signal during the drain delay
  ends that wait early (#3, #7).
- A `Validate` method promoted through an embedded struct runs once. An outer
  type that declares its own `Validate` still runs as well (#9).

### Limitations

- A failure reported with `Fail` or `Go` while the app is already stopping is
  logged and does not become the error from `Run`, so `Main` can exit 0 (#4).
- A `Stop` that does not return by its deadline is left running, and the next
  service starts stopping. There is no single budget for the whole shutdown.
  Each service and each stop hook has its own deadline, 15 seconds by default
  (#8).
- A `Start` that ignores its context and never returns cannot be stopped. A
  second signal exits the process with status 1 and skips the stops that have
  not run yet.
- Slices and maps have no escape syntax. `sep` and `kv` are how a value
  contains the default separator. `time.Time` is RFC3339. An unset
  `slog.Level` is `INFO`, because that is the zero value.
- `required` means the variable is present. An empty value counts, and a
  default does not. A zero stored in Go before `LoadInto` or `ApplyDefaults`
  is kept. There is no way to tell that zero from an unset field.
- Variable names are a compatibility contract. Camel case is split, a run of
  capitals is split only when it is made of well-known acronyms, and `Prefix`
  is not split on camel case. Pass `ORDERS`, not `orderService`.
- `Strict` with `FromLookup` cannot see unknown variables, because a lookup
  function does not list keys. `Strict` against the process environment
  requires a prefix. `Markdown` and `DotEnv` do not yet mention the
  `NAME_FILE` input that `secret` reads (#30).
- `app/apptest.Start` waits up to 3 seconds for `StateRunning` and up to 5
  seconds for shutdown. The test builds the app with `WithoutSignals`.
