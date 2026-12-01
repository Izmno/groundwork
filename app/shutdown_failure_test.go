package app

import (
	"context"
	"errors"
	"testing"
)

func TestRunReturnsFirstFailureReportedDuringShutdown(t *testing.T) {
	flushError := errors.New("final flush failed")
	stopError := errors.New("close failed")
	for _, tc := range []struct {
		name     string
		runError error
		want     error
	}{
		{"failed flush", flushError, flushError},
		{"clean cancellation", context.Canceled, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := New(WithoutSignals(), WithLogger(quiet()))
			a.AfterStop(func(context.Context) error { return stopError })
			a.Add(RunFunc("worker", func(ctx context.Context) error {
				<-ctx.Done()
				return tc.runError
			}))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- a.Run(ctx) }()
			waitFor(t, a, StateRunning)
			cancel()
			err := <-done
			if !errors.Is(err, stopError) {
				t.Errorf("Run error = %v, want independent Stop error", err)
			}
			if got := errors.Is(err, flushError); got != (tc.want != nil) {
				t.Errorf("Run error = %v, want newly reported failure %v", err, tc.want)
			}
			if errors.Is(err, context.Canceled) {
				t.Errorf("Run error = %v, want cancellation suppressed", err)
			}
		})
	}
}
