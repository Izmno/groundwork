package conf_test

import (
	"fmt"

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
