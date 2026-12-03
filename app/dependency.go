package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// ErrNotOpen is returned by [Resource.Get] and [Resource.Ping] when no
// client is available. Start has not returned nil, or Stop has taken the
// client to close it.
var ErrNotOpen = errors.New("app: dependency is not open")

// Dependency opens a client in Start and closes it in Stop.
//
// open dials the client. It is called with the context passed to Start.
// That context carries the values from the context given to Run, including
// the one [Logger] reads. When the app calls Start with a start timeout,
// the context also carries that deadline and is canceled when the deadline
// passes or when Start returns. open should return when ctx is canceled.
// Do not store ctx in the client. After Start returns, the deadline no
// longer applies, and the context may already be canceled. A nil error
// publishes whatever open returned, including a nil pointer. A non-nil
// error publishes nothing and does not call close. open releases anything
// it allocated before returning that error.
//
// ping, when non-nil, runs after open returns nil, with the same context
// and the client that open returned. An error fails Start. The error is
// wrapped so the message says "ping:", and close runs before Start returns,
// because a service whose Start failed is not stopped. close sees that same
// context, which may already be canceled. The client is not published, so
// Get and Ping still return [ErrNotOpen]. Start can be called again after
// that. A nil ping means an opened client is ready: Start does not call it,
// and [Resource.Ping] returns nil while the client is open. ping receives
// the client because Get does not return it until Start does.
//
// close, when non-nil, runs from Stop with the context passed to Stop and
// the client that open returned. That context carries this service's stop
// deadline and is canceled when the deadline passes, so a blocking close
// can finish in-flight work or give up. Its error is the stop error. A nil
// close means there is nothing to release. Stop drops the client before
// calling close, so Get and Ping return [ErrNotOpen] while close runs.
// close is called at most once. A later Stop does not call it again,
// including when the first close returned an error.
//
// T is copied when it is passed to ping and close. A pointer, or another
// small handle, is the usual choice. A method such as Ping(context.Context)
// error has the receiver first, so pass a function instead:
//
//	func(ctx context.Context, db *sql.DB) error { return db.PingContext(ctx) }
//	func(_ context.Context, db *sql.DB) error { return db.Close() }
//
// The returned [Resource] is the [Service] to register and the way to reach
// the client. Get returns it after Start has returned nil. Callers that run
// only once the app is up still check the error, because shutdown makes Get
// return [ErrNotOpen]:
//
//	db := app.Dependency("db", openDB, pingDB, closeDB)
//	a.Add(db)
//	client, err := db.Get()
//
// [Resource.Ping] is that readiness check as a func(context.Context) error.
// It uses the context the caller passes, so a probe supplies its own
// deadline. Ping may run at the same time as Stop.
//
// A nil open is rejected by Start. Start while the client is still open
// returns an error and does not dial again. After Stop, Start may open a
// new client. An empty name is reported as "dependency". Start and Stop
// follow the [Service] contract and do not overlap. Get and Ping are safe
// to call alongside them.
//
// Dependency does not retry a failed open or ping. Both run inside Start,
// so a retry sees the start deadline and a canceled startup.
func Dependency[T any](
	name string,
	open func(ctx context.Context) (T, error),
	ping func(ctx context.Context, client T) error,
	closeFn func(ctx context.Context, client T) error,
) *Resource[T] {
	if name == "" {
		name = "dependency"
	}
	return &Resource[T]{
		name:    name,
		openFn:  open,
		pingFn:  ping,
		closeFn: closeFn,
	}
}

// Resource is the client [Dependency] opened.
//
// Register the pointer Dependency returns. Get reads the client and Ping is
// the readiness check. Copying a Resource copies its lock and not the open
// client.
type Resource[T any] struct {
	name    string
	openFn  func(context.Context) (T, error)
	pingFn  func(context.Context, T) error
	closeFn func(context.Context, T) error

	mu     sync.Mutex
	client T
	opened bool
}

// Name returns the name registered with the app.
// An empty name passed to [Dependency] is reported as "dependency".
func (r *Resource[T]) Name() string { return r.name }

// Start dials the client and, when a ping function was given, checks it.
// The contexts open and ping receive are described on [Dependency]. A nil
// open returns an error. Start while this client is still open returns an
// error and does not dial a second one.
func (r *Resource[T]) Start(ctx context.Context) error {
	if r.openFn == nil {
		return errors.New("nil open")
	}
	r.mu.Lock()
	opened := r.opened
	r.mu.Unlock()
	if opened {
		return errors.New("already open")
	}

	client, err := r.openFn(ctx)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	if r.pingFn != nil {
		if err := r.pingFn(ctx, client); err != nil {
			return r.failPing(ctx, client, err)
		}
	}

	r.mu.Lock()
	r.client = client
	r.opened = true
	r.mu.Unlock()
	return nil
}

// Stop closes the client with ctx.
// It returns nil when nothing is open, including when Start failed or Stop
// has already run. A close error is returned as-is. See [Dependency] for
// when the client stops being readable.
func (r *Resource[T]) Stop(ctx context.Context) error {
	r.mu.Lock()
	if !r.opened {
		r.mu.Unlock()
		return nil
	}
	client := r.client
	var zero T
	r.client = zero
	r.opened = false
	r.mu.Unlock()
	if r.closeFn == nil {
		return nil
	}
	return r.closeFn(ctx, client)
}

// Get returns the opened client.
// It returns [ErrNotOpen] until Start has returned nil, and again once Stop
// has taken the client to close it. A value already returned stays with the
// caller, and Stop may close it. Get is safe to call at the same time as
// Ping and Stop.
func (r *Resource[T]) Get() (T, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.opened {
		var zero T
		return zero, ErrNotOpen
	}
	return r.client, nil
}

// Ping reports whether the client is ready.
// It returns [ErrNotOpen] when Get would. Otherwise it returns the error
// from the ping function passed to [Dependency], or nil when that function
// was nil. ctx is the one the caller passes, so a probe can set its own
// deadline. Ping is safe to call at the same time as Get and Stop.
func (r *Resource[T]) Ping(ctx context.Context) error {
	r.mu.Lock()
	if !r.opened {
		r.mu.Unlock()
		return ErrNotOpen
	}
	client := r.client
	ping := r.pingFn
	r.mu.Unlock()
	if ping == nil {
		return nil
	}
	return ping(ctx, client)
}

// failPing closes a client that opened and then failed its first check.
// Start must not return nil, and Stop will not run, so this is the only
// close. The start context is still the one close can use to give up.
func (r *Resource[T]) failPing(ctx context.Context, client T, err error) error {
	pingErr := fmt.Errorf("ping: %w", err)
	if r.closeFn == nil {
		return pingErr
	}
	if cerr := r.closeFn(ctx, client); cerr != nil {
		return errors.Join(pingErr, fmt.Errorf("close: %w", cerr))
	}
	return pingErr
}
