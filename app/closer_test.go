package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestFromContextCloserPassesStopContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	var got context.Context
	svc := FromContextCloser("producer", func(ctx context.Context) error {
		got = ctx
		return nil
	})
	if err := svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := svc.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if got != ctx {
		t.Fatal("Stop did not pass its context to close")
	}
}

func TestFromContextCloserStopsCleanly(t *testing.T) {
	t.Parallel()
	called := 0
	err := awaitRun(t, startAndCancel(t, quiet(), time.Second, FromContextCloser("producer", func(ctx context.Context) error {
		called++
		if ctx.Err() != nil {
			return fmt.Errorf("stop context already done: %w", ctx.Err())
		}
		if _, ok := ctx.Deadline(); !ok {
			return errors.New("missing stop deadline")
		}
		return nil
	})))
	if err != nil {
		t.Fatal(err)
	}
	if called != 1 {
		t.Fatalf("close called %d times", called)
	}
}

func TestFromContextCloserReturnsCloseError(t *testing.T) {
	t.Parallel()
	want := errors.New("broker gone")
	err := awaitRun(t, startAndCancel(t, quiet(), time.Second, FromContextCloser("producer", func(context.Context) error {
		return want
	})))
	if !errors.Is(err, want) {
		t.Fatalf("Run error %v, want the close error", err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run error %v, close returned before the deadline", err)
	}
}

func TestFromContextCloserRejectsNil(t *testing.T) {
	t.Parallel()
	svc := FromContextCloser("producer", nil)
	if err := svc.Start(context.Background()); err == nil || err.Error() != "nil closer" {
		t.Fatalf("Start error = %v", err)
	}
	if err := svc.Stop(context.Background()); err == nil || err.Error() != "nil closer" {
		t.Fatalf("Stop error = %v", err)
	}
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(svc)
	err := a.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "nil closer") {
		t.Fatalf("Run error = %v", err)
	}
}

func TestFromContextCloserName(t *testing.T) {
	t.Parallel()
	fn := func(context.Context) error { return nil }
	if got := serviceName(FromContextCloser("", fn)); got != "closer" {
		t.Fatalf("empty name %q", got)
	}
	if got := serviceName(FromContextCloser("producer", fn)); got != "producer" {
		t.Fatalf("name %q", got)
	}
}

// TestFromContextCloserReturnsAtStopDeadline checks that a close which waits
// on the stop context returns with that deadline, and the next service is
// not held for the extra wait.
func TestFromContextCloserReturnsAtStopDeadline(t *testing.T) {
	t.Parallel()
	const timeout = 200 * time.Millisecond

	type stopView struct {
		at    time.Time
		err   error
		fresh bool
	}
	view := make(chan stopView, 1)
	producer := FromContextCloser("producer", func(ctx context.Context) error {
		dl, ok := ctx.Deadline()
		fresh := ok && ctx.Err() == nil && time.Until(dl) >= timeout/2
		<-ctx.Done()
		view <- stopView{time.Now(), ctx.Err(), fresh}
		return ctx.Err()
	})
	earlierStarted := make(chan time.Time, 1)
	earlier := &stopGate{
		name: "worker",
		stop: func(context.Context) error {
			earlierStarted <- time.Now()
			return nil
		},
	}

	errc := startAndCancel(t, quiet(), timeout, earlier, producer)
	var seen stopView
	select {
	case seen = <-view:
	case <-time.After(2 * time.Second):
		t.Fatal("close did not return at its deadline")
	}
	if !seen.fresh {
		t.Fatal("close was not given a fresh stop deadline")
	}
	if !errors.Is(seen.err, context.DeadlineExceeded) {
		t.Fatalf("close saw %v, want the stop deadline", seen.err)
	}
	var started time.Time
	select {
	case started = <-earlierStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("worker was not stopped")
	}
	if gap := started.Sub(seen.at); gap > timeout/2 {
		t.Fatalf("next service waited %s after close had returned", gap)
	}
	err := awaitRun(t, errc)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run error %v, want the stop deadline", err)
	}
	if errors.Is(err, ErrStopAbandoned) {
		t.Fatalf("Run error %v, close returned at the deadline", err)
	}
}

// TestFromContextCloserBlockedPastStopDeadline is a close that can see the
// stop deadline and does not return when it passes. Run abandons it, and the
// close is still blocked.
func TestFromContextCloserBlockedPastStopDeadline(t *testing.T) {
	t.Parallel()
	const timeout = 200 * time.Millisecond
	logs := &msgLog{}
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseClose := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseClose)

	entered := make(chan struct{})
	var running atomic.Bool
	producer := FromContextCloser("producer", func(ctx context.Context) error {
		dl, ok := ctx.Deadline()
		if !ok {
			return errors.New("missing stop deadline")
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("stop context already done: %w", err)
		}
		if remain := time.Until(dl); remain < timeout/2 {
			return fmt.Errorf("stop deadline has %s left, want most of %s", remain, timeout)
		}
		running.Store(true)
		close(entered)
		<-release
		running.Store(false)
		return nil
	})
	workerStopped := make(chan struct{})
	worker := &stopGate{
		name: "worker",
		stop: func(context.Context) error {
			close(workerStopped)
			return nil
		},
	}

	errc := startAndCancel(t, slog.New(logs), timeout, worker, producer)
	requireAbandonedClose(t, entered, &running, errc, workerStopped, logs)
}

func TestFromCloseFuncClosesOnStop(t *testing.T) {
	t.Parallel()
	pool := &closeCounter{}
	order := &book{}
	err := awaitRun(t, startAndCancel(t, quiet(), time.Second,
		&stopGate{name: "worker", stop: func(context.Context) error {
			order.add("worker")
			return nil
		}},
		FromCloseFunc("pool", func() {
			pool.Close()
			order.add("pool")
		}),
	))
	if err != nil {
		t.Fatal(err)
	}
	if pool.n != 1 {
		t.Fatalf("Close called %d times", pool.n)
	}
	if got := order.list(); len(got) != 2 || got[0] != "pool" || got[1] != "worker" {
		t.Fatalf("stop order %v, want pool then worker", got)
	}
}

func TestFromCloseFuncDoesNotCloseOnStart(t *testing.T) {
	t.Parallel()
	pool := &closeCounter{}
	svc := FromCloseFunc("pool", pool.Close)
	if err := svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if pool.n != 0 {
		t.Fatalf("Start called Close %d times", pool.n)
	}
	if err := svc.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if pool.n != 1 {
		t.Fatalf("Stop called Close %d times", pool.n)
	}
}

func TestFromCloseFuncRejectsNil(t *testing.T) {
	t.Parallel()
	svc := FromCloseFunc("pool", nil)
	if err := svc.Start(context.Background()); err == nil || err.Error() != "nil closer" {
		t.Fatalf("Start error = %v", err)
	}
	if err := svc.Stop(context.Background()); err == nil || err.Error() != "nil closer" {
		t.Fatalf("Stop error = %v", err)
	}
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(svc)
	err := a.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "nil closer") {
		t.Fatalf("Run error = %v", err)
	}
}

func TestFromCloseFuncName(t *testing.T) {
	t.Parallel()
	if got := serviceName(FromCloseFunc("", func() {})); got != "closer" {
		t.Fatalf("empty name %q", got)
	}
	if got := serviceName(FromCloseFunc("pool", func() {})); got != "pool" {
		t.Fatalf("name %q", got)
	}
}

// TestFromCloseFuncBlockedPastStopDeadline is a Close that returns nothing
// and blocks past the stop deadline. It cannot see the deadline. Run still
// abandons it, and the call is still blocked.
func TestFromCloseFuncBlockedPastStopDeadline(t *testing.T) {
	t.Parallel()
	const timeout = 200 * time.Millisecond
	logs := &msgLog{}
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })

	entered := make(chan struct{})
	var running atomic.Bool
	pool := FromCloseFunc("pool", func() {
		running.Store(true)
		close(entered)
		<-release
		running.Store(false)
	})
	workerStopped := make(chan struct{})
	worker := &stopGate{
		name: "worker",
		stop: func(context.Context) error {
			close(workerStopped)
			return nil
		},
	}

	errc := startAndCancel(t, slog.New(logs), timeout, worker, pool)
	requireAbandonedClose(t, entered, &running, errc, workerStopped, logs)
}

type closeCounter struct{ n int }

func (c *closeCounter) Close() { c.n++ }

func requireAbandonedClose(t *testing.T, entered <-chan struct{}, running *atomic.Bool, errc <-chan error, workerStopped <-chan struct{}, logs *msgLog) {
	t.Helper()
	select {
	case <-entered:
	case err := <-errc:
		t.Fatalf("close returned early: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("close did not start")
	}

	err := awaitRun(t, errc)
	select {
	case <-workerStopped:
	default:
		t.Fatal("worker was not stopped while close was still blocked")
	}
	if !running.Load() {
		t.Fatal("close returned before it was released")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run error %v, want the stop deadline", err)
	}
	if !errors.Is(err, ErrStopAbandoned) {
		t.Fatalf("Run error %v, want the close abandoned", err)
	}
	if !logs.has("stop abandoned; still running after grace") {
		t.Fatalf("logs %q", logs.lines())
	}
}

func awaitRun(t *testing.T, errc <-chan error) error {
	t.Helper()
	select {
	case err := <-errc:
		return err
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown hung")
	}
	return nil
}
