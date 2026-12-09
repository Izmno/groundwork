// Package app runs the parts of a process and stops them again.
//
// A Service starts in registration order and stops in exact reverse order.
// Stop keeps going when a service fails, and each service gets its own stop
// deadline so a slow one cannot spend the budget of the services waiting
// behind it. A Stop that is still running at its deadline is a timeout. Run
// waits that long again before stopping the next service, so the reverse
// order still holds while a slow Stop finishes. A call that is still running
// after that extra wait is logged as abandoned and shutdown continues.
// Startup is simpler: the first Start error stops the sequence, and
// everything that already started is stopped.
//
// Run blocks until the context is canceled, a signal arrives, or a service
// fails. A signal or a canceled context during startup cancels the blocked
// call and stops services that already started. The failure may be a Runner
// returning an error, a panic, or a call to Fail from a goroutine started
// with the context Run passed to Start. A second signal forces the process
// to exit. A drain delay ends early when the context is canceled or a
// signal arrives while it is running.
//
// A start timeout, when set, bounds each Start and each startup hook. It does
// not cancel a RunFunc worker. A Start that returns nil after that deadline
// is stopped.
//
// Packages that integrate a component should return an Option. The option
// adds services and hooks, so main passes that option to Main or New. Define
// the option in the integration package. This module's example is the
// newcomer path plus a local Option:
//
//	func main() {
//		app.Main(func(ctx context.Context, a *app.App) error {
//			cfg, err := conf.Load[Config](conf.Prefix("orders"))
//			if err != nil {
//				return err
//			}
//			slog.Info("orders", "port", cfg.Port)
//			return a.Run(ctx)
//		}, worker())
//	}
//	// worker is a local Option.
//	func worker() app.Option {
//		return func(a *app.App) {
//			a.Add(app.RunFunc("worker", func(ctx context.Context) error {
//				<-ctx.Done()
//				return nil
//			}))
//		}
//	}
//	// Config is the service configuration.
//	type Config struct {
//		Port     int           `default:"8080"`
//		LogLevel slog.Level    `default:"info"`
//		Timeout  time.Duration `default:"5s"`
//		DB       struct {
//			URL string `conf:"required,secret"`
//		}
//	}
package app
