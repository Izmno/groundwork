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
