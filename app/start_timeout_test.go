package app

import (
	"context"
	"errors"
	"log/slog"
	"slices"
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

// lateStart blocks in Start until release is closed, ignoring cancellation.
// That is the Start that outlives WithStartTimeout.
type lateStart struct {
	release  <-chan struct{}
	err      error
	panicV   any
	stopped  chan struct{}
	stopWait bool
	limit    time.Duration

	mu          sync.Mutex
	value       any
	ctxErr      error
	stopErr     error
	hasDeadline bool
}

func (s *lateStart) Name() string { return "late" }

func (s *lateStart) StopTimeout() time.Duration { return s.limit }

func (s *lateStart) Start(context.Context) error {
	<-s.release
	if s.panicV != nil {
		panic(s.panicV)
	}
	return s.err
}

func (s *lateStart) Stop(ctx context.Context) error {
	s.mu.Lock()
	s.value = ctx.Value(ctxKey{})
	s.ctxErr = ctx.Err()
	_, s.hasDeadline = ctx.Deadline()
	s.mu.Unlock()
	if s.stopWait {
		<-ctx.Done()
		s.mu.Lock()
		s.stopErr = ctx.Err()
		s.mu.Unlock()
	}
	close(s.stopped)
	if s.stopWait {
		return ctx.Err()
	}
	return nil
}

func (s *lateStart) snapshot() (value any, hasDeadline bool, ctxErr, stopErr error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.value, s.hasDeadline, s.ctxErr, s.stopErr
}

func TestLateStartAfterTimeout(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		err      error
		panicV   any
		wantStop bool
	}{
		{name: "succeeds", wantStop: true},
		{name: "returns error", err: errors.New("bind")},
		{name: "panics", panicV: "boom"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			release := make(chan struct{})
			logs := &msgLog{}
			svc := &lateStart{
				release: release,
				err:     tc.err,
				panicV:  tc.panicV,
				stopped: make(chan struct{}),
			}
			a := New(
				WithoutSignals(),
				WithLogger(slog.New(logs)),
				WithStartTimeout(30*time.Millisecond),
				WithStopTimeout(time.Second),
			)
			a.Add(svc)
			ctx := context.WithValue(context.Background(), ctxKey{}, "kept")
			started := time.Now()
			errc := make(chan error, 1)
			go func() { errc <- a.Run(ctx) }()

			var err error
			select {
			case err = <-errc:
			case <-time.After(2 * time.Second):
				t.Fatal("Run did not return on start timeout")
			}
			if time.Since(started) > time.Second {
				t.Fatalf("Run waited %s for Start", time.Since(started))
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Run error %v", err)
			}
			if a.State() != StateStopped {
				t.Fatalf("state %s", a.State())
			}
			close(release)

			if tc.wantStop {
				select {
				case <-svc.stopped:
				case <-time.After(2 * time.Second):
					t.Fatal("Start succeeded after the timeout and was not stopped")
				}
				value, hasDeadline, ctxErr, _ := svc.snapshot()
				if value != "kept" || ctxErr != nil || !hasDeadline {
					t.Fatalf("stop context value %v err %v deadline %v", value, ctxErr, hasDeadline)
				}
				if !logs.has("start succeeded after timeout; stopping") {
					t.Fatalf("logs %q", logs.lines())
				}
				return
			}
			logs.waitFor(t, "start finished after timeout")
			select {
			case <-svc.stopped:
				t.Fatal("Stop called after a late Start that did not succeed")
			default:
			}
		})
	}
}

func TestLateStartStopUsesServiceDeadline(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	svc := &lateStart{
		release:  release,
		stopped:  make(chan struct{}),
		stopWait: true,
		limit:    40 * time.Millisecond,
	}
	a := New(
		WithoutSignals(),
		WithLogger(quiet()),
		WithStartTimeout(30*time.Millisecond),
		WithStopTimeout(5*time.Second),
	)
	a.Add(svc)
	errc := make(chan error, 1)
	go func() { errc <- a.Run(context.Background()) }()
	select {
	case err := <-errc:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return on start timeout")
	}
	close(release)
	started := time.Now()
	select {
	case <-svc.stopped:
	case <-time.After(time.Second):
		t.Fatal("late Stop did not finish within the service stop deadline")
	}
	if time.Since(started) > 500*time.Millisecond {
		t.Fatalf("late Stop ignored the service deadline, took %s", time.Since(started))
	}
	_, hasDeadline, ctxErr, stopErr := svc.snapshot()
	if ctxErr != nil || !hasDeadline || !errors.Is(stopErr, context.DeadlineExceeded) {
		t.Fatalf("entered err %v deadline %v stop err %v", ctxErr, hasDeadline, stopErr)
	}
}

func TestStartCanceledByTimeoutIsNotStopped(t *testing.T) {
	t.Parallel()
	stopped := make(chan struct{}, 1)
	a := New(WithoutSignals(), WithLogger(quiet()), WithStartTimeout(30*time.Millisecond))
	a.Add(&cancelOnStart{stopped: stopped})
	err := a.Run(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)
	select {
	case <-stopped:
		t.Fatal("Stop called for a Start that returned the timeout error")
	default:
	}
}

type cancelOnStart struct {
	stopped chan struct{}
}

func (cancelOnStart) Start(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func (s *cancelOnStart) Stop(context.Context) error {
	s.stopped <- struct{}{}
	return nil
}

func TestFastStartWithTimeoutStopsOnShutdown(t *testing.T) {
	t.Parallel()
	b := &book{}
	a := New(WithoutSignals(), WithLogger(quiet()), WithStartTimeout(time.Second))
	a.Add(&gate{name: "db", book: b})
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()
	waitFor(t, a, StateRunning)
	time.Sleep(40 * time.Millisecond)
	if slices.Contains(b.list(), "stop db") {
		t.Fatalf("stopped while running: %#v", b.list())
	}
	cancel()
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	got := b.list()
	want := []string{"start db", "stop db"}
	if !slices.Equal(got, want) {
		t.Fatalf("events %#v", got)
	}
}

type msgLog struct {
	mu   sync.Mutex
	msgs []string
}

func (m *msgLog) Enabled(context.Context, slog.Level) bool { return true }

func (m *msgLog) Handle(_ context.Context, r slog.Record) error {
	m.mu.Lock()
	m.msgs = append(m.msgs, r.Message)
	m.mu.Unlock()
	return nil
}

func (m *msgLog) WithAttrs([]slog.Attr) slog.Handler { return m }

func (m *msgLog) WithGroup(string) slog.Handler { return m }

func (m *msgLog) has(substr string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, msg := range m.msgs {
		if strings.Contains(msg, substr) {
			return true
		}
	}
	return false
}

func (m *msgLog) lines() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.msgs))
	copy(out, m.msgs)
	return out
}

func (m *msgLog) waitFor(t *testing.T, substr string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if m.has(substr) {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("log %q did not appear; got %q", substr, m.lines())
}
