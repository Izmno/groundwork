package app

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// Option configures an App. Packages that own a component should return an
// Option from their Enable function and, inside it, call Add and the hook
// methods. Later options run later. A nil option is ignored.
type Option func(*App)

// Hook is a function invoked around startup or shutdown.
// Start hooks run in registration order and stop the startup on the first
// error. Stop hooks run in reverse registration order; errors are collected
// and do not skip the remaining hooks or services.
type Hook func(context.Context) error

// WithLogger sets the logger used for lifecycle messages.
// A nil logger is ignored and the default stays in place.
func WithLogger(logger *slog.Logger) Option {
	return func(a *App) {
		if logger != nil {
			a.logger = logger
		}
	}
}

// WithStartTimeout bounds each BeforeStart hook, AfterStart hook, and
// Service.Start call with its own deadline of d. Zero or negative adds no
// deadline. The default is no extra timeout.
//
// The deadline covers becoming ready. It does not cover work that continues
// after a successful Start. The context passed to Start is canceled when the
// deadline passes or when Start returns, whichever comes first. RunFunc keeps
// its worker off that context. A service that stores the context for later
// work must derive its own; see Service.
//
// If Start does not return in time, startup fails and Run returns. The call
// is left running. A later nil return is followed by Stop, using the same
// deadline a normal shutdown would. A later error is not. Either result is
// logged. An error from that late Stop is logged and does not change the
// error Run returned. A Start that never observes the context and never
// returns cannot be stopped.
func WithStartTimeout(d time.Duration) Option {
	return func(a *App) {
		if d < 0 {
			d = 0
		}
		a.startTimeout = d
	}
}

// WithStopTimeout is the stop deadline used by services that do not implement
// StopTimeouter, and by each stop hook. Each of them receives the full
// duration rather than a share of one clock. Zero or negative waits until the
// service returns. The default is 15 seconds.
//
// The deadline is on the context passed to Stop. A Stop that is still running
// when it passes is reported as context.DeadlineExceeded, and Run waits the
// same duration again before stopping the next service. RunFunc stays inside
// that wait until its function returns, so the extra time is not added twice.
// A call that is still running after the extra wait is logged as abandoned
// (ErrStopAbandoned) and shutdown continues, so a stuck Stop cannot hold the
// process open forever. Stop hooks are called directly: a hook that ignores
// its deadline blocks until it returns.
func WithStopTimeout(d time.Duration) Option {
	return func(a *App) {
		if d < 0 {
			d = 0
		}
		a.stopTimeout = d
	}
}

// WithDrainDelay waits after shutdown is requested and before services are
// stopped. State() is StateDraining during the wait, so a readiness probe can
// fail while the process is still serving. The default is no delay. The delay
// is skipped when startup fails before the app reaches StateRunning.
// Canceling the Run context, or a signal, during the wait ends it early.
// The cancel or signal that started the shutdown does not.
func WithDrainDelay(d time.Duration) Option {
	return func(a *App) {
		if d < 0 {
			d = 0
		}
		a.drainDelay = d
	}
}

// WithSignals replaces the signals that start a graceful shutdown.
// The default is SIGINT and SIGTERM. Passing no signals disables them,
// which is the same as WithoutSignals.
func WithSignals(sigs ...os.Signal) Option {
	return func(a *App) {
		a.signals = append([]os.Signal(nil), sigs...)
	}
}

// WithoutSignals makes Run ignore OS signals. Tests use this and cancel the
// context instead. Canceling the context still shuts the app down.
func WithoutSignals() Option {
	return func(a *App) { a.signals = nil }
}

// WithService registers svc. It is equivalent to calling Add inside an Option,
// which is what an Enable function usually does alongside its hooks.
func WithService(svc Service) Option {
	return func(a *App) { a.Add(svc) }
}

func defaultSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}

func realNotify(c chan<- os.Signal, sigs ...os.Signal) { signal.Notify(c, sigs...) }

func realStop(c chan<- os.Signal) { signal.Stop(c) }

func realExit(code int) { os.Exit(code) }
