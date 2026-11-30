package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"time"
)

func runHooks(ctx context.Context, hooks []Hook, timeout time.Duration, keepGoing bool, logger *slog.Logger) error {
	var errs []error
	for _, h := range hooks {
		hctx, cancel := hookContext(ctx, timeout)
		err := catch("hook", func() error { return h(hctx) })
		cancel()
		if err == nil {
			continue
		}
		logPanic(logger, err)
		if !keepGoing {
			return err
		}
		logger.Error("hook failed", "err", err)
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func hookContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, timeout)
}

func startOne(ctx context.Context, svc Service, timeout, stopTimeout time.Duration, logger *slog.Logger) error {
	name := serviceName(svc)
	if timeout <= 0 {
		return wrapStart(name, logger, catch(name, func() error { return svc.Start(ctx) }))
	}
	// Canceled when Start returns, which releases the timer. The deadline
	// bounds Start. Work that continues afterwards must not use this context;
	// RunFunc detaches from it. See Service.
	sctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	errc := make(chan error, 1)
	go func() {
		errc <- catch(name, func() error { return svc.Start(sctx) })
	}()
	ready, err := takeStart(sctx, errc)
	if ready {
		return wrapStart(name, logger, err)
	}
	// Start is still in flight. Run returns the timeout now; if that call
	// later succeeds, Stop is the only thing that will release what it opened.
	go stopIfLateStartSucceeds(ctx, svc, stopTimeout, logger, errc)
	return fmt.Errorf("start %s: %w", name, err)
}

// takeStart reports Start's result when it is ready before ctx ends.
// ready is false when the deadline won and the result is still outstanding;
// err is then ctx.Err().
func takeStart(ctx context.Context, errc <-chan error) (ready bool, err error) {
	select {
	case err = <-errc:
		return true, err
	case <-ctx.Done():
		select {
		case err = <-errc:
			return true, err
		default:
			return false, ctx.Err()
		}
	}
}

// stopIfLateStartSucceeds waits out a Start that missed its deadline.
// A nil error means the service is running, so Stop releases what it opened.
// Any other error means Start failed on its own and Stop must not run.
func stopIfLateStartSucceeds(ctx context.Context, svc Service, stopTimeout time.Duration, logger *slog.Logger, errc <-chan error) {
	name := serviceName(svc)
	err := <-errc
	if err != nil {
		logPanic(logger, err)
		logger.Warn("start finished after timeout", "service", name, "err", err)
		return
	}
	logger.Error("start succeeded after timeout; stopping", "service", name)
	if stopErr := stopOne(ctx, svc, stopTimeout, logger); stopErr != nil {
		logger.Error("stop after timed-out start failed", "service", name, "err", stopErr)
	}
}

func wrapStart(name string, logger *slog.Logger, err error) error {
	if err == nil {
		return nil
	}
	logPanic(logger, err)
	return fmt.Errorf("start %s: %w", name, err)
}

func stopOne(ctx context.Context, svc Service, fallback time.Duration, logger *slog.Logger) error {
	name := serviceName(svc)
	timeout := fallback
	if st, ok := svc.(StopTimouter); ok {
		if d := st.StopTimeout(); d > 0 {
			timeout = d
		}
	}
	// WithoutCancel keeps the caller's values and drops the cancellation that
	// triggered shutdown, so this service's own deadline is the only one.
	base := context.WithoutCancel(ctx)
	sctx, cancel := hookContext(base, timeout)
	defer cancel()
	errc := make(chan error, 1)
	go func() {
		errc <- catch(name, func() error { return svc.Stop(sctx) })
	}()
	select {
	case err := <-errc:
		if err == nil {
			logger.Info("stopped", "service", name)
			return nil
		}
		logPanic(logger, err)
		return fmt.Errorf("stop %s: %w", name, err)
	case <-sctx.Done():
		return fmt.Errorf("stop %s: %w", name, sctx.Err())
	}
}

func watchSignals(ctx context.Context, sigs []os.Signal, notify func(chan<- os.Signal, ...os.Signal), stop func(chan<- os.Signal), exit func(int), logger *slog.Logger) <-chan os.Signal {
	ch := make(chan os.Signal, 2)
	notify(ch, sigs...)
	first := make(chan os.Signal, 1)
	go func() {
		defer stop(ch)
		seen := 0
		for {
			select {
			case <-ctx.Done():
				return
			case sig, ok := <-ch:
				if !ok {
					return
				}
				seen++
				if seen == 1 {
					select {
					case first <- sig:
					case <-ctx.Done():
						return
					}
					continue
				}
				logger.Error("second signal, forcing exit", "signal", sig.String())
				exit(1)
				return
			}
		}
	}()
	return first
}

func waitForShutdown(ctx context.Context, failCh <-chan error, first <-chan os.Signal, logger *slog.Logger) error {
	if err := takeErr(failCh); err != nil {
		logger.Info("shutdown requested", "reason", "failure")
		return err
	}
	select {
	case err := <-failCh:
		logger.Info("shutdown requested", "reason", "failure")
		return err
	case <-ctx.Done():
		if err := takeErr(failCh); err != nil {
			logger.Info("shutdown requested", "reason", "failure")
			return err
		}
		logger.Info("shutdown requested", "reason", "context canceled")
		return nil
	case sig := <-first:
		if err := takeErr(failCh); err != nil {
			logger.Info("shutdown requested", "reason", "failure")
			return err
		}
		logger.Info("shutdown requested", "signal", sig.String())
		return nil
	}
}

func takeErr(ch <-chan error) error {
	select {
	case err := <-ch:
		return err
	default:
		return nil
	}
}

func reversed[T any](in []T) []T {
	out := slices.Clone(in)
	slices.Reverse(out)
	return out
}

// Main is the body of main. It builds an App with opts, calls fn, and exits
// the process. A nil error exits 0. Any error is logged and exits 1.
// fn should register services and call Run.
func Main(fn func(context.Context, *App) error, opts ...Option) {
	os.Exit(exitCode(fn, opts...))
}

func exitCode(fn func(context.Context, *App) error, opts ...Option) int {
	if fn == nil {
		slog.Error("nil function passed to app.Main")
		return 1
	}
	a := New(opts...)
	if err := fn(context.Background(), a); err != nil {
		a.loggerOrDefault().Error("exiting", "err", err)
		return 1
	}
	return 0
}

func (a *App) loggerOrDefault() *slog.Logger {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.logger == nil {
		return slog.Default()
	}
	return a.logger
}
