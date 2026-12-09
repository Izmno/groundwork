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

// SimpleService is a Service. The Name field is how callers set the name;
// there is no Name method.
var _ Service = SimpleService{}

type simpleCtxKey struct{}

func TestSimpleServiceZeroValueIsNoop(t *testing.T) {
	t.Parallel()
	var s SimpleService
	if err := s.Start(context.Background()); err != nil {
		t.Fatalf("Start error %v", err)
	}
	if err := s.Stop(context.Background()); err != nil {
		t.Fatalf("Stop error %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := New(WithoutSignals(), WithLogger(quiet()), WithService(s)).Run(ctx)
	if err != nil {
		t.Fatalf("Run error %v", err)
	}
}

func TestSimpleServiceNilFuncsAreNoops(t *testing.T) {
	t.Parallel()
	s := SimpleService{Name: "db"}
	if err := s.Start(context.Background()); err != nil {
		t.Fatalf("Start error %v", err)
	}
	if err := s.Stop(context.Background()); err != nil {
		t.Fatalf("Stop error %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := New(WithoutSignals(), WithLogger(quiet()), WithService(s)).Run(ctx)
	if err != nil {
		t.Fatalf("Run error %v", err)
	}
}

func TestSimpleServiceStartFuncReceivesStartContext(t *testing.T) {
	t.Parallel()
	ctx := context.WithValue(context.Background(), simpleCtxKey{}, "start")
	var got context.Context
	s := SimpleService{
		Name: "db",
		StartFunc: func(ctx context.Context) error {
			got = ctx
			return nil
		},
	}
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if got != ctx {
		t.Fatal("Start did not pass its context to StartFunc")
	}

	const timeout = time.Second
	var (
		mu       sync.Mutex
		startCtx context.Context
	)
	a := New(WithoutSignals(), WithLogger(quiet()), WithStartTimeout(timeout))
	a.Add(SimpleService{
		Name: "db",
		StartFunc: func(ctx context.Context) error {
			dl, ok := ctx.Deadline()
			if !ok {
				return errors.New("missing start deadline")
			}
			remain := time.Until(dl)
			if remain < timeout/2 || remain > timeout+50*time.Millisecond {
				return fmt.Errorf("start deadline has %s left, want about %s", remain, timeout)
			}
			mu.Lock()
			startCtx = ctx
			mu.Unlock()
			return nil
		},
	})
	runCtx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- a.Run(runCtx) }()
	waitFor(t, a, StateRunning)
	mu.Lock()
	captured := startCtx
	mu.Unlock()
	if captured == nil {
		t.Fatal("StartFunc was not called")
	}
	if _, ok := captured.Deadline(); !ok {
		t.Fatal("start context lost its deadline after Start returned")
	}
	if captured.Err() == nil {
		t.Fatal("start context was not canceled when Start returned")
	}
	cancel()
	if err := awaitRun(t, errc); err != nil {
		t.Fatal(err)
	}
}

func TestSimpleServiceStartFuncErrorSkipsStop(t *testing.T) {
	t.Parallel()
	want := errors.New("connect failed")
	var stops atomic.Int32
	s := SimpleService{
		Name:      "db",
		StartFunc: func(context.Context) error { return want },
		StopFunc: func(context.Context) error {
			stops.Add(1)
			return nil
		},
	}
	err := New(WithoutSignals(), WithLogger(quiet()), WithService(s)).Run(context.Background())
	if !errors.Is(err, want) {
		t.Fatalf("Run error %v, want the StartFunc error", err)
	}
	if stops.Load() != 0 {
		t.Fatal("StopFunc called after StartFunc failed")
	}
	if !strings.HasPrefix(err.Error(), "start db:") {
		t.Fatalf("error %q, want prefix start db:", err.Error())
	}
	// Run skips Stop after a failed Start. Calling Stop on the value itself
	// still invokes StopFunc.
	if err := s.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if stops.Load() != 1 {
		t.Fatalf("direct Stop called StopFunc %d times", stops.Load())
	}
}

func TestSimpleServiceStartTimeoutBoundsStartFunc(t *testing.T) {
	t.Parallel()
	const timeout = 80 * time.Millisecond
	var stopped atomic.Bool
	returned := make(chan struct{})
	var startErr error
	a := New(WithoutSignals(), WithLogger(quiet()), WithStartTimeout(timeout))
	a.Add(SimpleService{
		Name: "db",
		StartFunc: func(ctx context.Context) error {
			defer close(returned)
			<-ctx.Done()
			startErr = ctx.Err()
			return ctx.Err()
		},
		StopFunc: func(context.Context) error {
			stopped.Store(true)
			return nil
		},
	})
	started := time.Now()
	err := a.Run(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run error %v, want the start deadline", err)
	}
	if time.Since(started) > 2*time.Second {
		t.Fatal("start timeout did not bound StartFunc")
	}
	select {
	case <-returned:
	case <-time.After(2 * time.Second):
		t.Fatal("StartFunc did not return after its context was canceled")
	}
	if !errors.Is(startErr, context.DeadlineExceeded) {
		t.Fatalf("start context error %v, want the start deadline", startErr)
	}
	// A late Start that returns an error must not be stopped. The in-time
	// path has already decided. Wait out the same window a mistaken late
	// Stop would need.
	time.Sleep(80 * time.Millisecond)
	if stopped.Load() {
		t.Fatal("StopFunc called after Start did not succeed")
	}
}

func TestSimpleServiceStopFuncRunsAfterSuccessfulStart(t *testing.T) {
	t.Parallel()
	var starts, stops atomic.Int32
	err := awaitRun(t, startAndCancel(t, quiet(), time.Second, SimpleService{
		Name: "db",
		StartFunc: func(context.Context) error {
			starts.Add(1)
			return nil
		},
		StopFunc: func(context.Context) error {
			stops.Add(1)
			return nil
		},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if starts.Load() != 1 {
		t.Fatalf("StartFunc called %d times", starts.Load())
	}
	if stops.Load() != 1 {
		t.Fatalf("StopFunc called %d times", stops.Load())
	}
}

func TestSimpleServiceStopFuncReceivesStopContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var got context.Context
	s := SimpleService{
		Name: "db",
		StopFunc: func(ctx context.Context) error {
			got = ctx
			return nil
		},
	}
	if err := s.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if got != ctx {
		t.Fatal("Stop did not pass its context to StopFunc")
	}

	const timeout = time.Second
	var startCtx context.Context
	a := New(WithoutSignals(), WithLogger(quiet()), WithStopTimeout(timeout))
	a.Add(SimpleService{
		Name: "db",
		StartFunc: func(ctx context.Context) error {
			startCtx = ctx
			return nil
		},
		StopFunc: func(ctx context.Context) error {
			if ctx == startCtx {
				return errors.New("stop context is the start context")
			}
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("stop context already done: %w", err)
			}
			dl, ok := ctx.Deadline()
			if !ok {
				return errors.New("missing stop deadline")
			}
			if remain := time.Until(dl); remain < timeout/2 {
				return fmt.Errorf("stop deadline has %s left, want most of %s", remain, timeout)
			}
			if ctx.Value(simpleCtxKey{}) != "kept" {
				return fmt.Errorf("stop context value %v", ctx.Value(simpleCtxKey{}))
			}
			return nil
		},
	})
	runCtx, cancelRun := context.WithCancel(context.WithValue(context.Background(), simpleCtxKey{}, "kept"))
	t.Cleanup(cancelRun)
	errc := make(chan error, 1)
	go func() { errc <- a.Run(runCtx) }()
	waitFor(t, a, StateRunning)
	cancelRun()
	if err := awaitRun(t, errc); err != nil {
		t.Fatal(err)
	}
}

func TestSimpleServiceStopFuncError(t *testing.T) {
	t.Parallel()
	want := errors.New("close failed")
	err := awaitRun(t, startAndCancel(t, quiet(), time.Second, SimpleService{
		Name:      "db",
		StartFunc: func(context.Context) error { return nil },
		StopFunc:  func(context.Context) error { return want },
	}))
	if !errors.Is(err, want) {
		t.Fatalf("Run error %v, want the StopFunc error", err)
	}
	if !strings.HasPrefix(err.Error(), "stop db:") {
		t.Fatalf("error %q, want prefix stop db:", err.Error())
	}
}

func TestSimpleServiceEmptyNameIsService(t *testing.T) {
	t.Parallel()
	err := New(WithoutSignals(), WithLogger(quiet()), WithService(SimpleService{
		StartFunc: func(context.Context) error { return errors.New("boom") },
	})).Run(context.Background())
	if err == nil {
		t.Fatal("expected start error")
	}
	msg := err.Error()
	if !strings.HasPrefix(msg, "start service:") {
		t.Fatalf("error %q, want prefix start service:", msg)
	}
	if strings.HasPrefix(msg, "start :") || strings.Contains(msg, "SimpleService") {
		t.Fatalf("error %q", msg)
	}

	logs := &memLog{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = New(WithoutSignals(), WithLogger(slog.New(logs)), WithService(SimpleService{
		Name: "db",
	})).Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !logs.contains("service=db") {
		t.Fatalf("logs %q, want service attribute db", logs.joined())
	}
	if strings.Contains(logs.joined(), "SimpleService") {
		t.Fatalf("logs used the type name: %q", logs.joined())
	}
}

// TestSimpleServiceStopReturnsAtStopDeadline checks that a StopFunc which
// waits on the stop context returns with that deadline, without being
// abandoned, and the next service is not held for the extra wait.
func TestSimpleServiceStopReturnsAtStopDeadline(t *testing.T) {
	t.Parallel()
	const timeout = 200 * time.Millisecond

	type stopView struct {
		at    time.Time
		err   error
		fresh bool
	}
	view := make(chan stopView, 1)
	db := SimpleService{
		Name: "db",
		StopFunc: func(ctx context.Context) error {
			dl, ok := ctx.Deadline()
			fresh := ok && ctx.Err() == nil && time.Until(dl) >= timeout/2
			<-ctx.Done()
			view <- stopView{time.Now(), ctx.Err(), fresh}
			return ctx.Err()
		},
	}
	earlierStarted := make(chan time.Time, 1)
	earlier := &stopGate{
		name: "worker",
		stop: func(context.Context) error {
			earlierStarted <- time.Now()
			return nil
		},
	}

	errc := startAndCancel(t, quiet(), timeout, earlier, db)
	var seen stopView
	select {
	case seen = <-view:
	case <-time.After(2 * time.Second):
		t.Fatal("StopFunc did not return at its deadline")
	}
	if !seen.fresh {
		t.Fatal("StopFunc was not given a fresh stop deadline")
	}
	if !errors.Is(seen.err, context.DeadlineExceeded) {
		t.Fatalf("StopFunc saw %v, want the stop deadline", seen.err)
	}
	var started time.Time
	select {
	case started = <-earlierStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("next service was not stopped")
	}
	if gap := started.Sub(seen.at); gap > timeout/2 {
		t.Fatalf("next service waited %s after StopFunc had returned", gap)
	}
	err := awaitRun(t, errc)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run error %v, want the stop deadline", err)
	}
	if errors.Is(err, ErrStopAbandoned) {
		t.Fatalf("Run error %v, StopFunc returned at the deadline", err)
	}
}

// TestSimpleServiceBlockedPastStopDeadline is a StopFunc that ignores
// cancellation past the stop deadline and the extra wait. Run abandons it
// and still stops the next service.
func TestSimpleServiceBlockedPastStopDeadline(t *testing.T) {
	t.Parallel()
	const timeout = 200 * time.Millisecond
	logs := &msgLog{}
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })

	entered := make(chan struct{})
	var running atomic.Bool
	db := SimpleService{
		Name: "db",
		StopFunc: func(ctx context.Context) error {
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
		},
	}
	workerStopped := make(chan struct{})
	worker := &stopGate{
		name: "worker",
		stop: func(context.Context) error {
			close(workerStopped)
			return nil
		},
	}

	errc := startAndCancel(t, slog.New(logs), timeout, worker, db)
	select {
	case <-entered:
	case err := <-errc:
		t.Fatalf("StopFunc returned early: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("StopFunc did not start")
	}

	err := awaitRun(t, errc)
	select {
	case <-workerStopped:
	default:
		t.Fatal("next service was not stopped while StopFunc was still blocked")
	}
	if !running.Load() {
		t.Fatal("StopFunc returned before it was released")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run error %v, want the stop deadline", err)
	}
	if !errors.Is(err, ErrStopAbandoned) {
		t.Fatalf("Run error %v, want StopFunc abandoned", err)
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
