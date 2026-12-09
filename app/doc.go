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
// A failed Start or Stop comes back as a [ServiceError]. Its text is
// "<phase> <service>: <cause>", and the cause is still visible to errors.Is
// and errors.As. Hook errors and errors passed to Fail are left as they are.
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
// adds services and hooks, so a main function can enable them in one line:
//
//	func main() {
//	    app.Main(func(ctx context.Context, a *app.App) error {
//	        cfg, err := conf.Load[Config]()
//	        if err != nil {
//	            return err
//	        }
//	        return a.Run(ctx)
//	    }, postgres.Enable(cfg), httpserver.Enable(cfg))
//	}
package app
