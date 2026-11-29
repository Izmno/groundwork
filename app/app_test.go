package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func quiet() *slog.Logger { return slog.New(slog.DiscardHandler) }

func waitFor(t *testing.T, a *App, want State) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a.State() == want {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("state = %s, want %s", a.State(), want)
}

type book struct {
	mu     sync.Mutex
	events []string
}

func (b *book) add(s string) {
	b.mu.Lock()
	b.events = append(b.events, s)
	b.mu.Unlock()
}

func (b *book) list() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.events)
}

type gate struct {
	name     string
	book     *book
	startErr error
	stopErr  error
}

func (g *gate) Name() string { return g.name }

func (g *gate) Start(context.Context) error {
	g.book.add("start " + g.name)
	return g.startErr
}

func (g *gate) Stop(context.Context) error {
	g.book.add("stop " + g.name)
	return g.stopErr
}

func TestStartOrderAndReverseStop(t *testing.T) {
	t.Parallel()
	b := &book{}
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(&gate{name: "db", book: b})
	a.Add(&gate{name: "http", book: b})
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()
	waitFor(t, a, StateRunning)
	cancel()
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	if a.State() != StateStopped {
		t.Fatalf("state %s", a.State())
	}
	got := b.list()
	want := []string{"start db", "start http", "stop http", "stop db"}
	if !slices.Equal(got, want) {
		t.Fatalf("events %#v", got)
	}
}

func TestStartFailureRollsBack(t *testing.T) {
	t.Parallel()
	b := &book{}
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.BeforeStop(func(context.Context) error {
		b.add("hook before-stop")
		return nil
	})
	a.Add(&gate{name: "db", book: b})
	a.Add(&gate{name: "http", book: b, startErr: errors.New("bind")})
	a.Add(&gate{name: "worker", book: b})
	err := a.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "bind") {
		t.Fatal(err)
	}
	got := b.list()
	want := []string{"start db", "start http", "hook before-stop", "stop db"}
	if !slices.Equal(got, want) {
		t.Fatalf("events %#v", got)
	}
}

func TestStopContinuesAfterErrors(t *testing.T) {
	t.Parallel()
	b := &book{}
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(&gate{name: "db", book: b, stopErr: errors.New("db stuck")})
	a.Add(&gate{name: "http", book: b, stopErr: errors.New("http stuck")})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := a.Run(ctx)
	if err == nil || !strings.Contains(err.Error(), "db stuck") || !strings.Contains(err.Error(), "http stuck") {
		t.Fatal(err)
	}
	got := b.list()
	if !slices.Equal(got, []string{"start db", "start http", "stop http", "stop db"}) {
		t.Fatalf("events %#v", got)
	}
}

func TestHooksAndPartialStart(t *testing.T) {
	t.Parallel()
	b := &book{}
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.BeforeStart(func(context.Context) error {
		b.add("before 1")
		return nil
	})
	a.BeforeStart(func(context.Context) error {
		b.add("before 2")
		return errors.New("nope")
	})
	a.AfterStop(func(context.Context) error {
		b.add("after stop")
		return nil
	})
	err := a.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatal(err)
	}
	if slices.Contains(b.list(), "after stop") {
		t.Fatalf("stop hooks ran after a failed before-start: %#v", b.list())
	}

	b2 := &book{}
	a = New(WithoutSignals(), WithLogger(quiet()))
	a.BeforeStart(func(context.Context) error { b2.add("before"); return nil })
	a.AfterStart(func(context.Context) error { b2.add("after 1"); return nil })
	a.AfterStart(func(context.Context) error { b2.add("after 2"); return nil })
	a.BeforeStop(func(context.Context) error { b2.add("bstop 1"); return errors.New("b1") })
	a.BeforeStop(func(context.Context) error { b2.add("bstop 2"); return nil })
	a.AfterStop(func(context.Context) error { b2.add("astop 1"); return nil })
	a.AfterStop(func(context.Context) error { b2.add("astop 2"); return errors.New("a2") })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = a.Run(ctx)
	if err == nil || !strings.Contains(err.Error(), "b1") || !strings.Contains(err.Error(), "a2") {
		t.Fatal(err)
	}
	want := []string{"before", "after 1", "after 2", "bstop 2", "bstop 1", "astop 2", "astop 1"}
	if !slices.Equal(b2.list(), want) {
		t.Fatalf("events %#v", b2.list())
	}
}

func TestPerServiceStopBudget(t *testing.T) {
	t.Parallel()
	fast := &markedStop{}
	slow := &stall{limit: 80 * time.Millisecond, entered: make(chan struct{})}
	a := New(WithoutSignals(), WithLogger(quiet()), WithStopTimeout(2*time.Second))
	a.Add(fast)
	a.Add(slow)
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()
	waitFor(t, a, StateRunning)
	cancel()
	select {
	case <-slow.entered:
	case <-time.After(time.Second):
		t.Fatal("slow stop did not start")
	}
	started := time.Now()
	err := <-errc
	elapsed := time.Since(started)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if fast.ctxErr != nil {
		t.Fatalf("next service inherited a canceled context: %v", fast.ctxErr)
	}
	if elapsed < 40*time.Millisecond || elapsed > 2*time.Second {
		t.Fatalf("elapsed %s", elapsed)
	}
}

type markedStop struct {
	at     time.Time
	ctxErr error
}

func (m *markedStop) Start(context.Context) error { return nil }

func (m *markedStop) Stop(ctx context.Context) error {
	m.at = time.Now()
	m.ctxErr = ctx.Err()
	return nil
}

type stall struct {
	limit   time.Duration
	entered chan struct{}
	once    sync.Once
}

func (s *stall) StopTimeout() time.Duration { return s.limit }

func (s *stall) Start(context.Context) error { return nil }

func (s *stall) Stop(ctx context.Context) error {
	s.once.Do(func() { close(s.entered) })
	<-ctx.Done()
	return ctx.Err()
}

func TestRuntimeFailureAndPanic(t *testing.T) {
	t.Parallel()
	b := &book{}
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(&gate{name: "db", book: b})
	a.Add(RunFunc("worker", func(context.Context) error {
		return errors.New("boom")
	}))
	err := a.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatal(err)
	}
	if !slices.Contains(b.list(), "stop db") {
		t.Fatalf("events %#v", b.list())
	}

	a = New(WithoutSignals(), WithLogger(quiet()))
	a.Add(RunFunc("worker", func(context.Context) error {
		panic("splat")
	}))
	err = a.Run(context.Background())
	var pe *PanicError
	if !errors.As(err, &pe) || pe.Value != "splat" || pe.Stack == "" {
		t.Fatalf("%v", err)
	}

	a = New(WithoutSignals(), WithLogger(quiet()))
	a.Add(panicker{})
	err = a.Run(context.Background())
	if !errors.As(err, &pe) {
		t.Fatal(err)
	}
}

type panicker struct{}

func (panicker) Start(context.Context) error { panic("nope") }

func (panicker) Stop(context.Context) error { return nil }

func TestGoAndFail(t *testing.T) {
	t.Parallel()
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(&failer{})
	err := a.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "background broke") {
		t.Fatal(err)
	}

	a = New(WithoutSignals(), WithLogger(quiet()))
	a.Add(&panicsLater{})
	err = a.Run(context.Background())
	var pe *PanicError
	if !errors.As(err, &pe) {
		t.Fatal(err)
	}
}

type failer struct{}

func (failer) Start(ctx context.Context) error {
	if Logger(ctx) == nil {
		return errors.New("missing logger")
	}
	Go(ctx, func() error { return errors.New("background broke") })
	return nil
}

func (failer) Stop(context.Context) error { return nil }

type panicsLater struct{}

func (panicsLater) Start(ctx context.Context) error {
	Go(ctx, func() error { panic("later") })
	return nil
}

func (panicsLater) Stop(context.Context) error { return nil }

type valueProbe struct {
	value    any
	canceled bool
}

func (p *valueProbe) Start(context.Context) error { return nil }

func (p *valueProbe) Stop(ctx context.Context) error {
	p.value = ctx.Value(probeKey{})
	select {
	case <-ctx.Done():
		p.canceled = true
		return ctx.Err()
	case <-time.After(40 * time.Millisecond):
		return nil
	}
}

type probeKey struct{}

func TestShutdownContextKeepsValues(t *testing.T) {
	t.Parallel()
	p := &valueProbe{}
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(p)
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), probeKey{}, "kept"))
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()
	waitFor(t, a, StateRunning)
	cancel()
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	if p.value != "kept" || p.canceled {
		t.Fatalf("value %v canceled %v", p.value, p.canceled)
	}
}

func TestDrainHoldsCancellation(t *testing.T) {
	t.Parallel()
	h := &holder{}
	a := New(WithoutSignals(), WithLogger(quiet()), WithDrainDelay(200*time.Millisecond))
	a.Add(h)
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()
	waitFor(t, a, StateRunning)
	cancel()
	waitFor(t, a, StateDraining)
	if h.ctx == nil || h.ctx.Err() != nil {
		t.Fatalf("start context canceled during drain: %v", h.ctx)
	}
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	if h.ctx.Err() == nil {
		t.Fatal("start context should be canceled once stopping begins")
	}
}

type holder struct{ ctx context.Context }

func (h *holder) Start(ctx context.Context) error {
	h.ctx = ctx
	return nil
}

func (h *holder) Stop(context.Context) error { return nil }

func TestNamesCloserAndRunFunc(t *testing.T) {
	t.Parallel()
	if serviceName(&holder{}) != "holder" {
		t.Fatalf("name %s", serviceName(&holder{}))
	}
	if serviceName(named("api")) != "api" {
		t.Fatal(serviceName(named("api")))
	}
	c := &memClose{}
	a := New(WithoutSignals(), WithLogger(quiet()), WithService(FromCloser("db", c)))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := a.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if !c.closed {
		t.Fatal("closer was not closed")
	}
	if err := New(WithoutSignals(), WithService(FromCloser("x", nil))).Run(context.Background()); err == nil {
		t.Fatal("nil closer should fail start")
	}
}

type named string

func (n named) Name() string              { return string(n) }
func (named) Start(context.Context) error { return nil }
func (named) Stop(context.Context) error  { return nil }

type memClose struct{ closed bool }

func (m *memClose) Close() error {
	m.closed = true
	return nil
}

var _ io.Closer = (*memClose)(nil)

func TestStartTimeout(t *testing.T) {
	t.Parallel()
	a := New(WithoutSignals(), WithLogger(quiet()), WithStartTimeout(40*time.Millisecond))
	a.Add(blocker{})
	start := time.Now()
	err := a.Run(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("start timeout did not fire")
	}
}

type blocker struct{}

func (blocker) Start(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func (blocker) Stop(context.Context) error { return nil }

func TestDoubleRunAndNil(t *testing.T) {
	t.Parallel()
	a := New(WithoutSignals(), WithLogger(quiet()))
	// Run rejects a nil context; that is the case under test.
	if err := a.Run(nil); !errors.Is(err, ErrNilContext) { //nolint:staticcheck
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.Add(&gate{name: "db", book: &book{}})
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()
	waitFor(t, a, StateRunning)
	if err := a.Run(context.Background()); !errors.Is(err, ErrRunning) {
		t.Fatal(err)
	}
	cancel()
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	cancel()
	if err := a.Run(ctx); err != nil {
		t.Fatal(err)
	}

	a = New(WithoutSignals(), WithLogger(quiet()))
	a.Add(nil)
	if err := a.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "nil service") {
		t.Fatal(err)
	}
	a = New(WithoutSignals(), WithLogger(quiet()))
	a.BeforeStart(nil)
	if err := a.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "nil hook") {
		t.Fatal(err)
	}
}

func TestInjectedSignals(t *testing.T) {
	t.Parallel()
	a := New(WithLogger(quiet()), WithDrainDelay(300*time.Millisecond))
	notified := make(chan chan<- os.Signal, 1)
	a.notify = func(c chan<- os.Signal, _ ...os.Signal) { notified <- c }
	a.stopNotify = func(chan<- os.Signal) {}
	exited := make(chan int, 1)
	a.exit = func(code int) { exited <- code }

	errc := make(chan error, 1)
	go func() { errc <- a.Run(context.Background()) }()
	var sig chan<- os.Signal
	select {
	case sig = <-notified:
	case <-time.After(2 * time.Second):
		t.Fatal("signal notify was not installed")
	}
	sig <- syscall.SIGTERM
	waitFor(t, a, StateDraining)
	sig <- syscall.SIGTERM
	select {
	case code := <-exited:
		if code != 1 {
			t.Fatalf("exit %d", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("second signal did not force exit")
	}
	select {
	case err := <-errc:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not return")
	}
}

func TestOSSignal(t *testing.T) {
	a := New(WithLogger(quiet()))
	errc := make(chan error, 1)
	go func() { errc <- a.Run(context.Background()) }()
	waitFor(t, a, StateRunning)
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errc:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("signal did not stop the app")
	}
	if a.State() != StateStopped {
		t.Fatalf("state %s", a.State())
	}
}

func TestExitCode(t *testing.T) {
	t.Parallel()
	if code := exitCode(nil); code != 1 {
		t.Fatalf("nil fn code %d", code)
	}
	code := exitCode(func(context.Context, *App) error { return errors.New("x") }, WithLogger(quiet()))
	if code != 1 {
		t.Fatalf("code %d", code)
	}
	code = exitCode(func(context.Context, *App) error { return nil }, WithLogger(quiet()))
	if code != 0 {
		t.Fatalf("code %d", code)
	}
}

func TestStateConcurrent(t *testing.T) {
	t.Parallel()
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(RunFunc("loop", func(ctx context.Context) error {
		<-ctx.Done()
		return nil
	}))
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()
	waitFor(t, a, StateRunning)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				_ = a.State().String()
			}
		}()
	}
	wg.Wait()
	cancel()
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
}

func TestRunnerEarlyReturnIsNotFatal(t *testing.T) {
	t.Parallel()
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(RunFunc("job", func(context.Context) error { return nil }))
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()
	waitFor(t, a, StateRunning)
	cancel()
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
}
