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

// TestRunFuncOverrunDoesNotStopNextService is the regression test for
// RunFunc.Stop returning at the stop deadline while its function is still
// running. The earlier service must not be stopped until the function
// returns, and Run must report the timeout.
func TestRunFuncOverrunDoesNotStopNextService(t *testing.T) {
	t.Parallel()
	const timeout = 240 * time.Millisecond
	logs := &msgLog{}
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	closeRelease := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(closeRelease)

	later := RunFunc("later", func(ctx context.Context) error {
		<-ctx.Done()
		close(entered)
		<-release
		return nil
	})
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
		t.Fatal("function was not canceled by Stop")
	}
	// Cancellation is the start of Stop, and the deadline is one timeout later.
	time.Sleep(timeout + timeout/3)
	select {
	case <-earlierHit:
		t.Fatal("earlier service stopped while the function was still running")
	default:
	}
	closeRelease()

	select {
	case err := <-errc:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Run error %v, want the stop timeout", err)
		}
		if errors.Is(err, ErrStopAbandoned) {
			t.Fatalf("Run error %v, the function returned during the grace", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown hung")
	}
	select {
	case <-earlierHit:
	default:
		t.Fatal("earlier service was not stopped after the function returned")
	}
	if !logs.has("stop finished after timeout") {
		t.Fatalf("logs %q", logs.lines())
	}
	if logs.has("stop abandoned") {
		t.Fatalf("a function that returned was abandoned: %q", logs.lines())
	}
}

// TestStuckRunFuncIsAbandonedAfterGrace checks that a function which never
// returns cannot hold shutdown forever, and that the next service stays up
// until that bound.
func TestStuckRunFuncIsAbandonedAfterGrace(t *testing.T) {
	t.Parallel()
	const timeout = 240 * time.Millisecond
	logs := &msgLog{}
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	closeRelease := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(closeRelease)
	var running atomic.Bool

	later := RunFunc("later", func(ctx context.Context) error {
		<-ctx.Done()
		running.Store(true)
		close(entered)
		<-release
		running.Store(false)
		return nil
	})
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
		t.Fatal("function was not canceled by Stop")
	}
	time.Sleep(timeout + timeout/3)
	select {
	case <-earlierHit:
		t.Fatal("earlier service stopped during the grace, while the function was still running")
	default:
	}

	waitStart := time.Now()
	var err error
	select {
	case err = <-errc:
	case <-time.After(2 * time.Second):
		t.Fatal("stuck function hung shutdown")
	}
	if elapsed := time.Since(waitStart); elapsed < timeout/3 {
		t.Fatalf("shutdown ended %s after mid-grace; the extra wait was not kept", elapsed)
	} else if elapsed > timeout+time.Second {
		t.Fatalf("stuck function held shutdown for %s after mid-grace", elapsed)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run error %v, want the stop timeout", err)
	}
	if !errors.Is(err, ErrStopAbandoned) {
		t.Fatalf("Run error %v, want the stuck function reported abandoned", err)
	}
	select {
	case <-earlierHit:
	default:
		t.Fatal("earlier service was not stopped after the grace")
	}
	if !earlierSawRunning.Load() || !running.Load() {
		t.Fatal("grace ended without the function still running")
	}
	if !logs.has("stop abandoned; still running after grace") {
		t.Fatalf("logs %q", logs.lines())
	}
}
