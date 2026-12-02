package app

import (
	"context"
	"errors"
)

// FromContextCloser adapts a close function that takes a context.
// Start checks that fn is non-nil. Stop calls fn with the context passed to
// Stop. That context carries this service's stop deadline and is canceled
// when the deadline passes, so a blocking close can finish in-flight work or
// give up.
//
// A method value of shape Shutdown(context.Context) error or
// Close(context.Context) error can be passed as fn:
//
//	a.Add(app.FromContextCloser("http", srv.Shutdown))
//
// fn should return when ctx is canceled. Its error is the stop error.
// Returning nil means the close finished. A call that is still running at
// the deadline is a timeout: Run waits the same duration again, then
// abandons it ([ErrStopAbandoned]) and stops the next service. The close
// may still be running after that.
//
// An empty name is reported as "closer".
func FromContextCloser(name string, fn func(context.Context) error) Service {
	if name == "" {
		name = "closer"
	}
	return &contextCloser{name: name, fn: fn}
}

// FromCloseFunc adapts a close function that returns nothing.
// Start checks that fn is non-nil. Stop calls fn. A method value of shape
// Close() can be passed as fn:
//
//	a.Add(app.FromCloseFunc("broker", conn.Close))
//
// fn does not receive the stop context, so it cannot observe the deadline.
// A call that blocks past the deadline is timed out and then abandoned
// ([ErrStopAbandoned]), like any other Stop. Use [FromContextCloser] when
// the close can return early.
//
// An empty name is reported as "closer".
func FromCloseFunc(name string, fn func()) Service {
	if name == "" {
		name = "closer"
	}
	return &funcCloser{name: name, fn: fn}
}

type contextCloser struct {
	name string
	fn   func(context.Context) error
}

func (c *contextCloser) Name() string { return c.name }

func (c *contextCloser) Start(context.Context) error {
	if c.fn == nil {
		return errors.New("nil closer")
	}
	return nil
}

func (c *contextCloser) Stop(ctx context.Context) error {
	if c.fn == nil {
		return errors.New("nil closer")
	}
	return c.fn(ctx)
}

type funcCloser struct {
	name string
	fn   func()
}

func (c *funcCloser) Name() string { return c.name }

func (c *funcCloser) Start(context.Context) error {
	if c.fn == nil {
		return errors.New("nil closer")
	}
	return nil
}

func (c *funcCloser) Stop(context.Context) error {
	if c.fn == nil {
		return errors.New("nil closer")
	}
	c.fn()
	return nil
}
