package app

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

type ctxKey struct{}

// TestRunFuncOutlivesStartTimeout is the regression test for a start timeout
// canceling the worker as soon as Start returns. The worker must still be
// running after that deadline, including through the drain, and must stop
// only when the app stops it.
func TestRunFuncOutlivesStartTimeout(t *testing.T) {
	t.Parallel()
	logger := quiet()
	sawCancel := make(chan struct{})
	var (
		mu       sync.Mutex
		gotLog   *slog.Logger
		gotVal   any
		gotCause error
	)
	a := New(
		WithoutSignals(),
		WithLogger(logger),
		WithStartTimeout(30*time.Millisecond),
		WithDrainDelay(150*time.Millisecond),
		WithStopTimeout(300*time.Millisecond),
	)
	a.Add(RunFunc("worker", func(ctx context.Context) error {
		mu.Lock()
		gotLog = Logger(ctx)
		gotVal = ctx.Value(ctxKey{})
		mu.Unlock()
		<-ctx.Done()
		mu.Lock()
		gotCause = context.Cause(ctx)
		mu.Unlock()
		close(sawCancel)
		return ctx.Err()
	}))

	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), ctxKey{}, "kept"))
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()
	waitFor(t, a, StateRunning)

	// Past the start deadline the worker is still the thing the app is running.
	time.Sleep(80 * time.Millisecond)
	select {
	case <-sawCancel:
		t.Fatal("worker canceled when Start returned")
	default:
	}
	if a.State() != StateRunning {
		t.Fatalf("state %s", a.State())
	}

	cancel()
	waitFor(t, a, StateDraining)
	select {
	case <-sawCancel:
		t.Fatal("worker canceled during drain")
	default:
	}

	select {
	case err := <-errc:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown hung")
	}
	select {
	case <-sawCancel:
	case <-time.After(time.Second):
		t.Fatal("worker was not canceled on shutdown")
	}
	mu.Lock()
	defer mu.Unlock()
	if gotLog != logger {
		t.Fatalf("logger %v, want the app logger", gotLog)
	}
	if gotVal != "kept" {
		t.Fatalf("context value %v", gotVal)
	}
	if !errors.Is(gotCause, context.Canceled) || errors.Is(gotCause, context.DeadlineExceeded) {
		t.Fatalf("cause %v", gotCause)
	}
}

// TestRunFuncFailAfterStartTimeout checks that Fail and Logger still reach
// the app after the start deadline has passed.
func TestRunFuncFailAfterStartTimeout(t *testing.T) {
	t.Parallel()
	logger := quiet()
	a := New(WithoutSignals(), WithLogger(logger), WithStartTimeout(30*time.Millisecond))
	a.Add(RunFunc("worker", func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(80 * time.Millisecond):
		}
		if Logger(ctx) != logger {
			return errors.New("missing logger")
		}
		Fail(ctx, errors.New("from worker"))
		<-ctx.Done()
		return nil
	}))

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	err := a.Run(ctx)
	if err == nil || !strings.Contains(err.Error(), "from worker") {
		t.Fatalf("Run error %v", err)
	}
	if a.State() != StateStopped {
		t.Fatalf("state %s", a.State())
	}
}
