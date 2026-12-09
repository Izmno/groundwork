# groundwork

[![CI](https://github.com/Izmno/groundwork/actions/workflows/ci.yml/badge.svg)](https://github.com/Izmno/groundwork/actions/workflows/ci.yml)

The groundwork for Go services: struct-driven environment configuration and a graceful process lifecycle.

`main` stays short. The config is a Go struct. The process is a list of parts that start in order and stop in reverse, including when something fails.

```go
func main() {
    app.Main(func(ctx context.Context, a *app.App) error {
        cfg, err := conf.Load[Config](conf.Prefix("ORDERS"))
        if err != nil {
            return err
        }
        a.Add(httpServer(cfg))
        a.Add(app.RunFunc("worker", worker))
        return a.Run(ctx)
    })
}
```

The module depends only on the standard library. It supports the two most recent Go releases.

## Install

```bash
go get github.com/Izmno/groundwork
```

## conf

`conf` loads environment variables into a struct. The struct is the schema.

```go
type Config struct {
    HTTP struct {
        Addr string `env:"ADDR" default:":8080" desc:"Listen address"`
    }
    DB struct {
        URL string `conf:"required,secret" desc:"Postgres URL"`
    }
    Region string `env:"/AWS_REGION" desc:"Absolute name, prefix ignored"`
}
```

```go
cfg, err := conf.Load[Config](conf.Prefix("ORDERS"))
```

That reads `ORDERS_HTTP_ADDR`, `ORDERS_DB_URL`, and `AWS_REGION`.

Names are the prefix plus one segment per struct level, joined with `_` and uppercased. A segment is the field name split on camel case. Acronyms stay whole: `HTTPServer` becomes `HTTP_SERVER`, `ReadHeaderTimeout` becomes `READ_HEADER_TIMEOUT`. An all-caps run is split only when it is made of well-known acronyms (`DBURL` becomes `DB_URL`). Set the `env` tag when the guess is wrong.

| Tag | Meaning |
| --- | --- |
| `env:"NAME"` | Replace this field's segment. Parents and the prefix stay. |
| `env:"/NAME"` | Use `NAME` exactly. |
| `env:"-"` | Skip the field. |
| `env:",inline"` | Nested struct adds no segment. Anonymous embedded structs already do this. |
| `default:"..."` | Used only while the field is still the zero value. |
| `conf:"required,notempty,secret"` | Behavior flags. `required` means the variable is present, including an empty value. `notempty` rejects an empty string or a slice or map with no elements. `secret` masks the value and also reads `NAME_FILE`. |
| `desc:"..."` | Text for `Describe`, `Markdown`, and `DotEnv`. |
| `sep` and `kv` | Separators for slices and maps. Defaults are `,` and `:`. |

`false`, `0`, and `""` are present when the variable is set, so they satisfy `required`. `notempty` is a separate check on the loaded value. An unset field is empty unless a default or a value set in code filled it. A non-empty default satisfies `notempty` and still does not satisfy `required`. A string of spaces is not empty. For a secret, the variable wins over `NAME_FILE` even when it is empty. A file that is empty after trailing newlines are removed fails `notempty`, and that problem does not include the value. Values you set in code before `LoadInto` survive, because defaults only fill zeros. `ApplyDefaults` fills those same defaults without reading the environment, and does not enforce `required` or `notempty`.

Supported types: basic kinds, `time.Duration`, `time.Time` (RFC3339), `url.URL`, `slog.Level`, slices, maps, pointers, `encoding.TextUnmarshaler`, and decoders registered with `WithDecoder`. A type can implement `ConfType() string` to choose the name shown in generated docs, for example `HH:MM` or `json|text`.

`Load` gathers every problem and returns one error:

```text
conf: 2 problems
  - ORDERS_HTTP_PORT (HTTP.Port): cannot parse "nope" as int: strconv.ParseInt: parsing "nope": invalid syntax
  - ORDERS_DB_URL (DB.URL): required variable is not set
```

Tests pass `conf.FromMap` so they do not touch the process environment and can run in parallel. `conf.Strict()` reports variables under the prefix that match no field. `Describe`, `Explain`, `Markdown`, and `DotEnv` use the same names as `Load`. `Markdown` and `DotEnv` list `notempty` next to `required` and `secret`, and for a secret they also name `NAME_FILE`. Type names are written for operators (`duration (e.g. 300ms)`, `list of string separated by ","`) rather than as Go types.

## app

A `Service` starts and, later, stops. `Start` returns when the service is ready; its work continues on its own goroutines. `Stop` returns when it has drained. `RunFunc` adapts a function that blocks until its context is canceled. `SimpleService` builds a service from inline functions, so a small service does not need its own type. `StartFunc` is called by `Start` and `StopFunc` by `Stop`. A nil function does nothing and returns nil, and the zero value is a valid service that does nothing. `Name` is used in log lines and in start and stop errors. An empty name is reported as `service`.

`StartFunc` receives the context passed to `Start`. With a start timeout, that context has the deadline and is canceled when `Start` returns, so it can be used to become ready (for example to connect) and not for work that continues afterwards. `StopFunc` receives this service's stop context and deadline, which is not the context passed to `Start`. A method such as `Shutdown(context.Context) error` can be passed as `StopFunc`. `StopFunc` should return when that context is canceled. A call that is still running after the deadline and the extra wait is abandoned, and shutdown continues.

Opening a client when the service starts, and closing it when the service stops:

```go
var db *sql.DB
a.Add(app.SimpleService{
    Name: "db",
    StartFunc: func(ctx context.Context) (err error) {
        if db, err = sql.Open("pgx", cfg.DB.URL); err != nil {
            return err
        }
        return db.PingContext(ctx)
    },
    StopFunc: func(context.Context) error { return db.Close() },
})

a.Add(app.SimpleService{Name: "http", StopFunc: srv.Shutdown})
```

`WithStartTimeout` limits how long each `Start` and startup hook may take. The context passed to `Start` ends with that deadline, so a goroutine that should keep running derives its own with `context.WithoutCancel`. `RunFunc` already does. A `Start` that misses the deadline and later returns nil is stopped.

Services start in registration order and stop in reverse. A start error stops the sequence and stops what already started. A stop error does not skip the rest. Each service gets its own stop deadline (15s by default, or `StopTimeout()` on the service), so one slow `Stop` cannot use up the others.

A `Stop` that is still running at its deadline is a timeout (`context.DeadlineExceeded`). The next service is not stopped yet. `Run` waits that same duration again for the call to return. `RunFunc` stays inside that wait until its function returns, so a slow flush can finish and the reverse order still holds. The worst case for one service is twice its stop deadline. If the call is still running after the extra wait, `Run` logs it, returns `ErrStopAbandoned`, and goes on to the next service. A stuck `Stop` cannot hold shutdown open forever. With no stop deadline, `Run` waits until the call returns.

`Run` returns when the context is canceled, `SIGINT`/`SIGTERM` arrives, or a service fails. Signals are watched from the start of `Run`, so a signal or a canceled context during startup cancels the in-flight `Start` or hook, stops services that already started, and returns `ErrStartupAborted`. After the app is running, those same events are a clean shutdown. Failure includes a runner's error, a recovered panic, and `app.Fail` / `app.Go`. A second signal exits the process. `WithDrainDelay` moves the state to `draining` before anything is stopped, which is the hook a readiness probe would use. Canceling the context or a signal during that wait ends it early; the request that started the shutdown does not. `State()` reports the phase. The context passed to `Stop` keeps the caller's values and is not already canceled.

```go
a := app.New(
    app.WithStopTimeout(20*time.Second),
    app.WithDrainDelay(5*time.Second),
)
a.Add(app.RunFunc("worker", func(ctx context.Context) error {
    <-ctx.Done()
    return nil
}))
return a.Run(ctx)
```

An integration package returns an `app.Option` and registers its service inside it, so `main` can enable it in one argument to `app.Main` or `app.New`.

## Layout

| Package | Role |
| --- | --- |
| `conf` | Environment configuration. |
| `app` | Start, run, and stop. |
| `app/apptest` | Test helper that waits until the app is running. |

Reflection helpers live in `internal/`.

## License

MIT. Copyright 2026 Simon De Meyere.
