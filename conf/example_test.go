package conf_test

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/Izmno/groundwork/conf"
)

// Example loads Config with Prefix("orders").
// A map stands in for the process environment. The second load omits
// ORDERS_DB_URL and prints the error.
func Example() {
	type Config struct {
		Port     int           `default:"8080"`
		LogLevel slog.Level    `default:"info"`
		Timeout  time.Duration `default:"5s"`
		DB       struct {
			URL string `conf:"required,secret"`
		}
	}

	cfg, err := conf.Load[Config](conf.Prefix("orders"), conf.FromMap(map[string]string{
		"ORDERS_DB_URL": "postgres://db/orders",
		"ORDERS_PORT":   "9090",
	}))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("Port", cfg.Port)
	fmt.Println("LogLevel", cfg.LogLevel)
	fmt.Println("Timeout", cfg.Timeout)
	fmt.Println("DB URL", cfg.DB.URL)

	_, err = conf.Load[Config](conf.Prefix("orders"), conf.FromMap(nil))
	fmt.Println(err)
	// Output:
	// Port 9090
	// LogLevel INFO
	// Timeout 5s
	// DB URL postgres://db/orders
	// conf: 1 problem
	//   - ORDERS_DB_URL (DB.URL): required variable is not set
}

// ExampleLoad_testing loads Config from FromMap.
// The process environment is not read or written.
func ExampleLoad_testing() {
	type Config struct {
		Port     int           `default:"8080"`
		LogLevel slog.Level    `default:"info"`
		Timeout  time.Duration `default:"5s"`
		DB       struct {
			URL string `conf:"required,secret"`
		}
	}
	before := strings.Join(os.Environ(), "\n")
	cfg, err := conf.Load[Config](conf.Prefix("orders"), conf.FromMap(map[string]string{
		"ORDERS_PORT":   "9090",
		"ORDERS_DB_URL": "postgres://db/orders",
	}))
	fmt.Println(err)
	fmt.Println(cfg.Port, cfg.LogLevel, cfg.Timeout, cfg.DB.URL)
	fmt.Println(before == strings.Join(os.Environ(), "\n"))
	// Output:
	// <nil>
	// 9090 INFO 5s postgres://db/orders
	// true
}

// ExampleDescribe lists the variables for Config under Prefix("orders").
func ExampleDescribe() {
	type Config struct {
		Port     int           `default:"8080"`
		LogLevel slog.Level    `default:"info"`
		Timeout  time.Duration `default:"5s"`
		DB       struct {
			URL string `conf:"required,secret"`
		}
	}
	fields, err := conf.Describe[Config](conf.Prefix("orders"))
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, f := range fields {
		fmt.Printf("%s (%s)", f.Env, f.Path)
		if f.Required {
			fmt.Print(" required")
		}
		if f.Secret {
			fmt.Print(" secret")
		}
		if f.HasDefault {
			fmt.Printf(" default=%s", f.Default)
		}
		fmt.Println()
	}
	// Output:
	// ORDERS_PORT (Port) default=8080
	// ORDERS_LOG_LEVEL (LogLevel) default=info
	// ORDERS_TIMEOUT (Timeout) default=5s
	// ORDERS_DB_URL (DB.URL) required secret
}

// portPolicy is the value checked by ExampleValidator.
type portPolicy struct {
	Port int `default:"8080"`
}

func (p portPolicy) Validate() error {
	if p.Port < 1024 {
		return conf.FieldErrorf("Port", "port %d is below 1024", p.Port)
	}
	return nil
}

// ExampleValidator reports a Validate error from Load.
func ExampleValidator() {
	_, err := conf.Load[portPolicy](conf.FromMap(map[string]string{
		"PORT": "80",
	}))
	fmt.Println(err)
	// Output:
	// conf: 1 problem
	//   - PORT (Port): port 80 is below 1024
}

// ExampleWithDecoder decodes a struct field with WithDecoder.
func ExampleWithDecoder() {
	type point struct{ X, Y int }
	type config struct {
		Origin point
	}
	cfg, err := conf.Load[config](
		conf.FromMap(map[string]string{"ORIGIN": "3,4"}),
		conf.WithDecoder[point](func(s string) (point, error) {
			var p point
			_, err := fmt.Sscanf(s, "%d,%d", &p.X, &p.Y)
			if err != nil {
				return point{}, err
			}
			return p, nil
		}),
	)
	fmt.Println(err)
	fmt.Printf("%d,%d\n", cfg.Origin.X, cfg.Origin.Y)
	// Output:
	// <nil>
	// 3,4
}

func ExampleExplain() {
	type config struct {
		Port int    `default:"8080"`
		Name string `env:"NAME"`
	}
	env := map[string]string{"APP_NAME": "orders"}
	cfg, err := conf.Load[config](conf.Prefix("APP"), conf.FromMap(env))
	if err != nil {
		fmt.Println(err)
		return
	}
	out, err := conf.Explain(cfg, conf.Prefix("APP"), conf.FromMap(env))
	fmt.Println(err)
	fmt.Println(out)
	// Output:
	// <nil>
	// [default] APP_PORT (Port) = 8080
	// [env] APP_NAME (Name) = "orders"
}

type clock string

func (clock) ConfType() string { return "HH:MM" }

func ExampleMarkdown() {
	type config struct {
		Open  clock         `desc:"Opening time"`
		Token string        `conf:"secret" desc:"API token"`
		Wait  time.Duration `default:"5s" desc:"How long to wait"`
	}
	out, err := conf.Markdown[config](conf.Prefix("APP"))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Print(out)
	// Output:
	// | Variable | Type | Required | Not empty | Secret | Default | Description |
	// | --- | --- | --- | --- | --- | --- | --- |
	// | `APP_OPEN` | `HH:MM` |  |  |  |  | Opening time |
	// | `APP_TOKEN` or `APP_TOKEN_FILE` | `string` |  |  | yes |  | API token |
	// | `APP_WAIT` | `duration (e.g. 300ms)` |  |  |  | `5s` | How long to wait |
	//
	// A secret may be set with the variable or with the variable plus `_FILE`, a path to a file. Trailing newlines are removed. When both are set, the variable wins, even if it is empty.
}

func ExampleDotEnv() {
	type config struct {
		Token string `conf:"secret" desc:"API token"`
		Open  clock  `desc:"Opening time"`
	}
	out, err := conf.DotEnv[config](conf.Prefix("APP"))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Print(out)
	// Output:
	// # API token
	// # type: string secret
	// # APP_TOKEN_FILE is a path to a file. Trailing newlines are removed. APP_TOKEN wins when both are set, even if APP_TOKEN is empty.
	// # APP_TOKEN=
	// # APP_TOKEN_FILE=
	//
	// # Opening time
	// # type: HH:MM
	// # APP_OPEN=
}

// ExampleLoad_fieldErrors reports each failed check on its own line.
// FieldError names the Go field. Load prints the variable for the prefix
// in use, so the same Validate works under a different prefix.
func ExampleLoad_fieldErrors() {
	cfg, err := conf.Load[serviceLimits](conf.Prefix("RELAY"), conf.FromMap(map[string]string{
		"RELAY_BATCH_SIZE":    "5000",
		"RELAY_POLL_INTERVAL": "1ms",
	}))
	fmt.Println(cfg.BatchSize)
	fmt.Println(err)
	// Output:
	// 5000
	// conf: 2 problems
	//   - RELAY_BATCH_SIZE (BatchSize): batch size 5000 is outside 1..1000
	//   - RELAY_POLL_INTERVAL (PollInterval): poll interval 1ms is below 10ms
}

// serviceLimits checks two fields without naming RELAY_ or any other prefix.
// The same Validate works when the struct is loaded under a different one.
type serviceLimits struct {
	BatchSize    int           `default:"100"`
	PollInterval time.Duration `default:"1s"`
}

func (s serviceLimits) Validate() error {
	var errs []error
	if s.BatchSize < 1 || s.BatchSize > 1000 {
		errs = append(errs, conf.FieldErrorf("BatchSize", "batch size %d is outside 1..1000", s.BatchSize))
	}
	if s.PollInterval < 10*time.Millisecond {
		errs = append(errs, conf.FieldErrorf("PollInterval", "poll interval %s is below 10ms", s.PollInterval))
	}
	return errors.Join(errs...)
}

func ExampleError() {
	type config struct {
		Port int    `conf:"required"`
		Name string `conf:"required"`
	}
	_, err := conf.Load[config](conf.Prefix("APP"), conf.FromMap(nil))
	fmt.Println(err)
	// Output:
	// conf: 2 problems
	//   - APP_PORT (Port): required variable is not set
	//   - APP_NAME (Name): required variable is not set
}
