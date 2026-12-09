// Command quickstart is a service main: load one struct, then run until the
// process is signaled.
package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/Izmno/groundwork/app"
	"github.com/Izmno/groundwork/conf"
)

type Config struct {
	Port     int           `default:"8080"`
	LogLevel slog.Level    `default:"info"`
	Timeout  time.Duration `default:"5s"`
	DB       struct {
		URL string `conf:"required,secret"`
	}
}

func main() {
	app.Main(func(ctx context.Context, a *app.App) error {
		cfg, err := conf.Load[Config](conf.Prefix("orders"))
		if err != nil {
			return err
		}
		a.Add(app.RunFunc("orders", func(ctx context.Context) error {
			slog.Info("orders", "port", cfg.Port, "level", cfg.LogLevel, "timeout", cfg.Timeout)
			<-ctx.Done()
			return nil
		}))
		return a.Run(ctx)
	})
}
