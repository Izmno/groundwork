package app

import (
	"context"
	"errors"
	"fmt"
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
		err := Recover("background", fn)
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

// Recover runs fn and returns its error. If fn panics, Recover returns a
// [PanicError] with name, the panic value, and a stack trace. The caller
// decides how to handle the error, for example when processing a job.
func Recover(name string, fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &PanicError{Service: name, Value: r, Stack: string(debug.Stack())}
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

func joinErr(cause, stop error) error {
	switch {
	case cause == nil:
		return stop
	case stop == nil:
		return cause
	default:
		return fmt.Errorf("%w; shutdown errors: %w", cause, stop)
	}
}
