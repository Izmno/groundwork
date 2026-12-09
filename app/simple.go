package app

import "context"

// SimpleService is a Service built from inline functions. The zero value is
// a valid service that does nothing (a no-op).
//
// StartFunc is called by Start with the Start context: it is bounded by the
// start timeout and, when one is set, canceled when Start returns. StopFunc is
// called by Stop with this service's stop context and deadline. A nil
// StartFunc or StopFunc is a no-op: it does nothing and returns nil.
//
// Name is used in log lines and errors. An empty Name is reported as "service".
type SimpleService struct {
	// Name identifies the service in log lines and in start and stop errors.
	// An empty Name is reported as "service".
	Name string

	// StartFunc is called by Start with the context passed to Start.
	// A nil StartFunc does nothing and returns nil.
	StartFunc func(ctx context.Context) error

	// StopFunc is called by Stop with the context passed to Stop.
	// A nil StopFunc does nothing and returns nil.
	StopFunc func(ctx context.Context) error
}

// Start calls StartFunc with ctx.
// A nil StartFunc does nothing and returns nil. An error from StartFunc means
// the service is not running.
func (s SimpleService) Start(ctx context.Context) error {
	if s.StartFunc == nil {
		return nil
	}
	return s.StartFunc(ctx)
}

// Stop calls StopFunc with ctx.
// A nil StopFunc does nothing and returns nil. Start and Stop are independent:
// StopFunc runs when Stop is called, including after StartFunc returned an error.
func (s SimpleService) Stop(ctx context.Context) error {
	if s.StopFunc == nil {
		return nil
	}
	return s.StopFunc(ctx)
}
