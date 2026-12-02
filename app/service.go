package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"time"
)

// Service is one part of a process.
//
// Start must return once the service is ready to work. The work itself
// continues on goroutines owned by the service. Returning a nil error means
// the service is running and Stop will be called later. Returning an error
// means it is not running; Stop is not called for that service.
//
// The context passed to Start carries the values from the context given to
// Run, including the ones Fail and Logger read. With a start timeout, that
// context also has the start deadline and is canceled when Start returns, so
// the deadline applies to becoming ready and not to work that continues
// afterwards. Derive a context the service owns:
//
//	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
//
// Cancel it from Stop. context.WithoutCancel keeps the values and drops the
// deadline. With no start timeout, the context passed to Start stays active
// until the app begins stopping. RunFunc does this for its function.
//
// A Start still running when its deadline passes has missed startup. It
// should return when its context is canceled. If it returns nil later
// anyway, Stop is called and releases what it opened. If it returns an
// error, or never returns, Stop is not called. That late Stop runs on its
// own and does not change the error Run already returned; an error from it
// is logged. Calling Run again before that Start returns can overlap it.
//
// Stop must return after the service has released its resources. It is only
// called if Start returned nil, including a nil that arrives after the start
// deadline. The context passed to Stop carries the caller's values and a
// deadline that belongs to this service alone. It is not the context passed
// to Start.
//
// If Stop is still running when that deadline passes, Run reports
// context.DeadlineExceeded and waits the same duration again before it stops
// the next service. Return when the context is canceled. A Stop that is still
// running after the extra wait is logged and returned as ErrStopAbandoned,
// and the next service stops anyway, so one stuck Stop cannot hang shutdown.
type Service interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}

// StopTimeouter is implemented by a service that needs its own stop deadline.
// A positive duration replaces the app-wide stop timeout for that service
// only, and is also how long Run waits after that deadline before it abandons
// the call. Other services keep the full app-wide budget.
type StopTimeouter interface {
	StopTimeout() time.Duration
}

// StopTimouter is an alias for StopTimeouter.
//
// Deprecated: Use StopTimeouter instead.
type StopTimouter = StopTimeouter

// PanicError is returned when a service, hook, or background goroutine panics.
// Stack is the goroutine stack captured at the panic.
type PanicError struct {
	Service string
	Value   any
	Stack   string
}

// Error describes the panic without the stack, which is logged separately.
func (e *PanicError) Error() string {
	if e == nil {
		return "panic"
	}
	if e.Service == "" {
		return fmt.Sprintf("panic: %v", e.Value)
	}
	return fmt.Sprintf("service %s panicked: %v", e.Service, e.Value)
}

// RunFunc adapts a blocking function to a Service.
// Start launches fn and returns. Stop cancels the context passed to fn and
// waits for it to return. That context carries the values from the context
// given to Run, including the ones Fail and Logger read, and is canceled
// only by Stop. A start timeout does not end it. If fn is still running when
// the stop deadline passes, Stop keeps waiting for the same duration again.
// That wait is the one Run is already in, and Run reports the timeout. A
// function still running after that extra wait is abandoned: Stop returns
// ErrStopAbandoned, and shutdown continues.
// A nil return, or context.Canceled after Stop, does not shut the app down.
// Any other error does, and Run returns it. A function that returns nil while
// the app is still running is logged and otherwise ignored; the rest of the
// app keeps running.
func RunFunc(name string, fn func(context.Context) error) Service {
	if name == "" {
		name = "runner"
	}
	return &runner{name: name, fn: fn}
}

// FromCloser adapts an already-open io.Closer.
// Start checks that c is non-nil. Stop calls Close with no context.
//
// FromCloser always calls Close() error. A close that should see the stop
// deadline is [FromContextCloser], including a Shutdown(context.Context) error
// or Close(context.Context) error method. A Close that returns nothing is
// [FromCloseFunc].
func FromCloser(name string, c io.Closer) Service {
	if name == "" {
		name = serviceName(c)
	}
	return &closerService{name: name, c: c}
}

type runner struct {
	name   string
	fn     func(context.Context) error
	cancel context.CancelFunc
	done   chan struct{}
}

func (r *runner) Name() string { return r.name }

func (r *runner) Start(ctx context.Context) error {
	if r.fn == nil {
		return errors.New("nil function")
	}
	// The context Start receives is canceled when Start returns if a start
	// timeout is set, and its deadline is that timeout. The worker has to
	// outlive both. WithoutCancel keeps Fail and Logger reachable; Stop
	// cancels runCtx.
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	r.cancel = cancel
	r.done = make(chan struct{})
	go func() {
		defer close(r.done)
		err := catch(r.name, func() error { return r.fn(runCtx) })
		if err == nil {
			if runCtx.Err() == nil {
				Logger(runCtx).Warn("service returned before shutdown", "service", r.name)
			}
			return
		}
		if errors.Is(err, context.Canceled) && runCtx.Err() != nil {
			return
		}
		Fail(runCtx, err)
	}()
	return nil
}

func (r *runner) Stop(ctx context.Context) error {
	if r.cancel != nil {
		r.cancel()
	}
	if r.done == nil {
		return nil
	}
	// Read the extra wait before blocking. Without the value stopOne stores,
	// the grace is the time left until the deadline, and that is zero once
	// the deadline has fired.
	grace := stopGraceOf(ctx)
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		select {
		case <-r.done:
			return nil
		default:
			return r.finishAfterDeadline(ctx, grace)
		}
	}
}

// finishAfterDeadline reports ctx's error and keeps waiting for fn.
// Returning here at the deadline would let the next service stop, and the
// process exit, while fn is still running. grace is the same duration as the
// deadline that just fired. A function still running after that is abandoned.
func (r *runner) finishAfterDeadline(ctx context.Context, grace time.Duration) error {
	_, finished := waitPastDeadline(grace, r.done)
	if finished {
		return ctx.Err()
	}
	return fmt.Errorf("%w: %w", ErrStopAbandoned, ctx.Err())
}

type closerService struct {
	name string
	c    io.Closer
}

func (c *closerService) Name() string { return c.name }

func (c *closerService) Start(context.Context) error {
	if c.c == nil {
		return errors.New("nil closer")
	}
	return nil
}

func (c *closerService) Stop(context.Context) error {
	if c.c == nil {
		return errors.New("nil closer")
	}
	return c.c.Close()
}

func serviceName(svc any) string {
	if svc == nil {
		return "service"
	}
	if n, ok := svc.(interface{ Name() string }); ok {
		if name := n.Name(); name != "" {
			return name
		}
	}
	t := reflect.TypeOf(svc)
	if t == nil {
		return "service"
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Name() != "" {
		return t.Name()
	}
	return t.String()
}
