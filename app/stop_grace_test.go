package app

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestLateStopHoldsNextServiceUntilItReturns is the regression test for a
// Stop that misses its deadline. The service registered later stops first.
// While its Stop is still running, the earlier service must not be stopped,
// and Run must report the timeout.
func TestLateStopHoldsNextServiceUntilItReturns(t *testing.T) {
	t.Parallel()
	const timeout = 240 * time.Millisecond
	logs := &msgLog{}
	entered := make(chan struct{})
	var deadline time.Time
	release := make(chan struct{})
	var releaseOnce sync.Once
	closeRelease := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(closeRelease)

	flushErr := errors.New("flush incomplete")
	later := &stopGate{
		name:  "later",
		limit: timeout,
		stop: func(ctx context.Context) error {
			dl, ok := ctx.Deadline()
			if !ok {
				return errors.New("missing stop deadline")
			}
			deadline = dl
			close(entered)
			<-release
			return flushErr
		},
	}
	earlierHit := make(chan struct{})
	earlier := &stopGate{
		name: "earlier",
		stop: func(context.Context) error {
			close(earlierHit)
			return nil
		},
	}

	errc := startAndCancel(t, slog.New(logs), timeout, earlier, later)
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("later stop did not start")
	}
	remain := time.Until(deadline)
	if remain < timeout/2 {
		t.Fatalf("stop deadline has %s left, want most of %s", remain, timeout)
	}
	// Past the deadline, still inside the extra wait, and still inside Stop.
	time.Sleep(remain + timeout/3)
	select {
	case <-earlierHit:
		t.Fatal("earlier service stopped while later Stop was still running")
	default:
	}
	closeRelease()

	select {
	case err := <-errc:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Run error %v, want the stop timeout", err)
		}
		if errors.Is(err, ErrStopAbandoned) {
			t.Fatalf("Run error %v, Stop returned during the grace", err)
		}
		if !errors.Is(err, flushErr) {
			t.Fatalf("Run error %v, want the error Stop returned after the deadline", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown hung")
	}
	select {
	case <-earlierHit:
	default:
		t.Fatal("earlier service was not stopped after later Stop returned")
	}
	if !logs.has("stop timed out; waiting before the next service") {
		t.Fatalf("logs %q", logs.lines())
	}
	if !logs.has("stop finished after timeout") {
		t.Fatalf("logs %q", logs.lines())
	}
	if logs.has("stop abandoned") {
		t.Fatalf("a Stop that returned was abandoned: %q", logs.lines())
	}
}

// TestStopReturningAtDeadlineDoesNotHoldTheNextService checks that a Stop
// which honors its deadline does not cost the next service another full wait.
func TestStopReturningAtDeadlineDoesNotHoldTheNextService(t *testing.T) {
	t.Parallel()
	const timeout = 200 * time.Millisecond
	laterReturned := make(chan time.Time, 1)
	later := &stopGate{
		name:  "later",
		limit: timeout,
		stop: func(ctx context.Context) error {
			<-ctx.Done()
			laterReturned <- time.Now()
			return ctx.Err()
		},
	}
	earlierStarted := make(chan time.Time, 1)
	earlier := &stopGate{
		name: "earlier",
		stop: func(context.Context) error {
			earlierStarted <- time.Now()
			return nil
		},
	}
	errc := startAndCancel(t, quiet(), timeout, earlier, later)
	var returned, started time.Time
	select {
	case returned = <-laterReturned:
	case <-time.After(2 * time.Second):
		t.Fatal("later stop did not return at its deadline")
	}
	select {
	case started = <-earlierStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("earlier service was not stopped")
	}
	if gap := started.Sub(returned); gap > timeout/2 {
		t.Fatalf("next service waited %s after Stop had returned", gap)
	}
	select {
	case err := <-errc:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Run error %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown hung")
	}
}

// TestStuckStopIsAbandonedAfterGrace is the bound on a Stop that never
// returns. Reverse order holds through the extra wait, then shutdown
// continues and the abandonment is visible.
func TestStuckStopIsAbandonedAfterGrace(t *testing.T) {
	t.Parallel()
	const timeout = 240 * time.Millisecond
	logs := &msgLog{}
	entered := make(chan struct{})
	var deadline time.Time
	release := make(chan struct{})
	var releaseOnce sync.Once
	closeRelease := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(closeRelease)
	var running atomic.Bool

	later := &stopGate{
		name:  "later",
		limit: timeout,
		stop: func(ctx context.Context) error {
			dl, ok := ctx.Deadline()
			if !ok {
				return errors.New("missing stop deadline")
			}
			deadline = dl
			running.Store(true)
			close(entered)
			<-release
			running.Store(false)
			return nil
		},
	}
	earlierHit := make(chan struct{})
	var earlierSawRunning atomic.Bool
	earlier := &stopGate{
		name: "earlier",
		stop: func(context.Context) error {
			earlierSawRunning.Store(running.Load())
			close(earlierHit)
			return nil
		},
	}

	errc := startAndCancel(t, slog.New(logs), timeout, earlier, later)
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("later stop did not start")
	}
	remain := time.Until(deadline)
	if remain < timeout/2 {
		t.Fatalf("stop deadline has %s left, want most of %s", remain, timeout)
	}
	time.Sleep(remain + timeout/3)
	select {
	case <-earlierHit:
		t.Fatal("earlier service stopped during the grace, while later Stop was still running")
	default:
	}

	waitStart := time.Now()
	var err error
	select {
	case err = <-errc:
	case <-time.After(2 * time.Second):
		t.Fatal("stuck stop hung shutdown")
	}
	if elapsed := time.Since(waitStart); elapsed < timeout/3 {
		t.Fatalf("shutdown ended %s after mid-grace; the extra wait was not kept", elapsed)
	} else if elapsed > timeout+time.Second {
		t.Fatalf("stuck stop held shutdown for %s after mid-grace", elapsed)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run error %v, want the stop timeout", err)
	}
	if !errors.Is(err, ErrStopAbandoned) {
		t.Fatalf("Run error %v, want the stuck Stop reported abandoned", err)
	}
	select {
	case <-earlierHit:
	default:
		t.Fatal("earlier service was not stopped after the grace")
	}
	if !earlierSawRunning.Load() {
		t.Fatal("grace ended without the stuck Stop still running")
	}
	if !running.Load() {
		t.Fatal("stuck Stop returned before it was released")
	}
	if !logs.has("stop abandoned; still running after grace") {
		t.Fatalf("logs %q", logs.lines())
	}
}

type stopGate struct {
	name  string
	limit time.Duration
	stop  func(context.Context) error
}

func (s *stopGate) Name() string { return s.name }

func (s *stopGate) StopTimeout() time.Duration { return s.limit }

func (s *stopGate) Start(context.Context) error { return nil }

func (s *stopGate) Stop(ctx context.Context) error {
	if s.stop == nil {
		return nil
	}
	return s.stop(ctx)
}

func startAndCancel(t *testing.T, logger *slog.Logger, timeout time.Duration, svcs ...Service) <-chan error {
	t.Helper()
	a := New(WithoutSignals(), WithLogger(logger), WithStopTimeout(timeout))
	for _, svc := range svcs {
		a.Add(svc)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()
	waitFor(t, a, StateRunning)
	cancel()
	return errc
}
