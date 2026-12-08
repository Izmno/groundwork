package conf_test

import (
	"errors"
	"fmt"
	"time"

	"github.com/Izmno/groundwork/conf"
)

func ExampleLoad() {
	type config struct {
		Port  int  `default:"8080" desc:"HTTP port"`
		Debug bool `desc:"Verbose logging"`
	}
	cfg, err := conf.Load[config](conf.Prefix("APP"), conf.FromMap(map[string]string{
		"APP_PORT": "9090",
	}))
	fmt.Println(err)
	fmt.Println(cfg.Port, cfg.Debug)
	// Output:
	// <nil>
	// 9090 false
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

func ExampleLoad_notEmpty() {
	type config struct {
		URL     string   `conf:"required,notempty"`
		Brokers []string `conf:"notempty"`
	}
	// An empty variable is present, so required passes and notempty fails.
	_, err := conf.Load[config](conf.FromMap(map[string]string{
		"URL":     "",
		"BROKERS": "",
	}))
	fmt.Println(err)
	// Output:
	// conf: 2 problems
	//   - URL (URL): value is empty
	//   - BROKERS (Brokers): value is empty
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
