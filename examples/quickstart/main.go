// Command quickstart is the shape of a service main function.
// Configuration is a struct. The process is a handful of services that stop
// in reverse order when the process is signaled.
package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/Izmno/groundwork/app"
	"github.com/Izmno/groundwork/conf"
)

type config struct {
	HTTP struct {
		Addr string `default:":8080" desc:"Listen address"`
	}
	Token string `conf:"secret" desc:"API token"`
}

func main() {
	if err := run(); err != nil {
		slog.Error("exiting", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := conf.Load[config](conf.Prefix("APP"))
	if err != nil {
		return err
	}
	a := app.New(app.WithStopTimeout(15 * time.Second))
	a.Add(app.RunFunc("worker", func(ctx context.Context) error {
		slog.Info("worker running", "addr", cfg.HTTP.Addr, "token_set", cfg.Token != "")
		<-ctx.Done()
		return nil
	}))
	return a.Run(context.Background())
}
