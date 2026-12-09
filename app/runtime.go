package app

import (
	"context"
	"errors"
	"log/slog"
	"runtime/debug"
)

type runtimeState struct {
	fail   func(error)
	logger *slog.Logger
}

type runtimeKey struct{}

func withRuntime(ctx context.Context, rt *runtimeState) context.Context {
	return context.WithValue(ctx, runtimeKey{}, rt)
}

func runtimeFrom(ctx context.Context) *runtimeState {
	if ctx == nil {
		return nil
	}
	rt, _ := ctx.Value(runtimeKey{}).(*runtimeState)
	return rt
}

// Fail asks the app that started the owner of ctx to shut down.
// err becomes the error returned by Run. The first call wins; later calls are
// logged and otherwise ignored. A nil error does nothing. Fail outside a
// service context logs the error and does not panic.
func Fail(ctx context.Context, err error) {
	if err == nil {
		return
	}
	rt := runtimeFrom(ctx)
	if rt == nil || rt.fail == nil {
		slog.Default().Error("app.Fail called without a running app", "err", err)
		return
	}
	rt.fail(err)
}

// Go runs fn on a new goroutine. A panic, or any error other than
// context.Canceled, is reported with Fail and shuts the app down.
// The context must be the one passed to Service.Start, or a child of it.
func Go(ctx context.Context, fn func() error) {
	if fn == nil {
		return
	}
	go func() {
		err := catch("background", fn)
		if err == nil || errors.Is(err, context.Canceled) {
			return
		}
		Fail(ctx, err)
	}()
}

// Logger returns the app logger stored in ctx, or slog.Default when ctx was
// not created by Run.
func Logger(ctx context.Context) *slog.Logger {
	if rt := runtimeFrom(ctx); rt != nil && rt.logger != nil {
		return rt.logger
	}
	return slog.Default()
}

func catch(service string, fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &PanicError{Service: service, Value: r, Stack: string(debug.Stack())}
		}
	}()
	return fn()
}

func logPanic(logger *slog.Logger, err error) {
	var pe *PanicError
	if logger != nil && errors.As(err, &pe) && pe.Stack != "" {
		logger.Error("panic recovered", "service", pe.Service, "err", pe, "stack", pe.Stack)
	}
}

func logFailure(logger *slog.Logger, err error) {
	if logger == nil || err == nil {
		return
	}
	var pe *PanicError
	if errors.As(err, &pe) && pe.Stack != "" {
		logger.Error("service failure", "err", err, "stack", pe.Stack)
		return
	}
	logger.Error("service failure", "err", err)
}

// joinErr returns cause, stop, or both. One non-nil error is returned as-is.
// Two errors are joined with cause first, then the stop errors.
func joinErr(cause, stop error) error {
	return joinAll(cause, stop)
}

// joinAll reports one failure as itself and several as errors.Join.
// errors.Join keeps a one-element result wrapped, so a lone Start, Stop, or
// hook error would no longer be the error Run returned.
func joinAll(errs ...error) error {
	n := 0
	var first error
	for _, err := range errs {
		if err == nil {
			continue
		}
		n++
		if first == nil {
			first = err
		}
	}
	switch n {
	case 0:
		return nil
	case 1:
		return first
	default:
		return errors.Join(errs...)
	}
}
