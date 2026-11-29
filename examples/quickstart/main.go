// Command quickstart is the shape of a service main function.
// Configuration is a struct. The process is a handful of services that stop
// in reverse order when the process is signaled.
package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/Izmno/groundwork/app"
	"github.com/Izmno/groundwork/conf"
)

type config struct {
	HTTP struct {
		Addr string `default:":8080" desc:"Listen address"`
	}
	Token string `conf:"secret" desc:"API token, or set TOKEN_FILE"`
}

func main() {
	app.Main(func(ctx context.Context, a *app.App) error {
		cfg, err := conf.Load[config](conf.Prefix("APP"))
		if err != nil {
			return err
		}
		a.Add(app.RunFunc("worker", func(ctx context.Context) error {
			slog.Info("worker running", "addr", cfg.HTTP.Addr, "token_set", cfg.Token != "")
			<-ctx.Done()
			return nil
		}))
		return a.Run(ctx)
	}, app.WithStopTimeout(15*time.Second))
}
