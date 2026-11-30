package app

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// blockStart blocks in Start until ctx is canceled. It records the attempt
// and the unblock, and records Stop only if the app treats the start as
// successful.
type blockStart struct {
	name    string
	book    *book
	entered chan struct{}
	once    sync.Once
}

func (s *blockStart) Name() string { return s.name }

func (s *blockStart) Start(ctx context.Context) error {
	s.book.add("start " + s.name)
	s.once.Do(func() { close(s.entered) })
	<-ctx.Done()
	s.book.add("unblocked " + s.name)
	return ctx.Err()
}

func (s *blockStart) Stop(context.Context) error {
	s.book.add("stop " + s.name)
	return nil
}

type sigHook struct {
	notified chan chan<- os.Signal
	exited   chan int
}

func newSigHook(a *App) *sigHook {
	h := &sigHook{
		notified: make(chan chan<- os.Signal, 1),
		exited:   make(chan int, 1),
	}
	a.notify = func(c chan<- os.Signal, _ ...os.Signal) {
		select {
		case h.notified <- c:
		default:
		}
	}
	a.stopNotify = func(chan<- os.Signal) {}
	a.exit = func(code int) {
		select {
		case h.exited <- code:
		default:
		}
	}
	return h
}

func (h *sigHook) wait(t *testing.T) chan<- os.Signal {
	t.Helper()
	select {
	case c := <-h.notified:
		return c
	case <-time.After(2 * time.Second):
		t.Fatal("signal notify was not installed")
		return nil
	}
}

type memLog struct {
	mu   sync.Mutex
	recs []string
}

func (m *memLog) Enabled(context.Context, slog.Level) bool { return true }

func (m *memLog) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	b.WriteString(r.Message)
	r.Attrs(func(a slog.Attr) bool {
		b.WriteByte(' ')
		b.WriteString(a.Key)
		b.WriteByte('=')
		b.WriteString(a.Value.String())
		return true
	})
	m.mu.Lock()
	m.recs = append(m.recs, b.String())
	m.mu.Unlock()
	return nil
}

func (m *memLog) WithAttrs([]slog.Attr) slog.Handler { return m }

func (m *memLog) WithGroup(string) slog.Handler { return m }

func (m *memLog) contains(sub string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.recs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func (m *memLog) joined() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return strings.Join(m.recs, "\n")
}

func TestSignalDuringStartupStopsStartedServices(t *testing.T) {
	t.Parallel()
	b := &book{}
	logs := &memLog{}
	a := New(WithLogger(slog.New(logs)))
	hooks := newSigHook(a)
	a.Add(&gate{name: "admin", book: b})
	a.Add(&gate{name: "http", book: b})
	db := &blockStart{name: "db", book: b, entered: make(chan struct{})}
	a.Add(db)
	a.Add(&gate{name: "worker", book: b})

	errc := make(chan error, 1)
	go func() { errc <- a.Run(context.Background()) }()

	select {
	case <-db.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("db start did not begin")
	}
	// Notify has to be installed before the blocked Start, or a real
	// SIGTERM would kill the process under the default disposition.
	hooks.wait(t) <- syscall.SIGTERM

	select {
	case err := <-errc:
		if !errors.Is(err, ErrStartupAborted) {
			t.Fatalf("err = %v", err)
		}
		if !strings.Contains(err.Error(), "terminated") {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("startup was not aborted")
	}
	if a.State() != StateStopped {
		t.Fatalf("state %s", a.State())
	}
	got := b.list()
	want := []string{
		"start admin", "start http", "start db", "unblocked db",
		"stop http", "stop admin",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("events %#v", got)
	}
	if !logs.contains("shutdown requested") || !logs.contains("phase=startup") || !logs.contains("signal=terminated") {
		t.Fatalf("logs:\n%s", logs.joined())
	}
	select {
	case code := <-hooks.exited:
		t.Fatalf("startup signal forced exit %d", code)
	default:
	}
}

func TestSignalDuringStartupDoesNotWaitForStartTimeout(t *testing.T) {
	t.Parallel()
	b := &book{}
	a := New(WithLogger(quiet()), WithStartTimeout(8*time.Second))
	hooks := newSigHook(a)
	a.Add(&gate{name: "admin", book: b})
	db := &blockStart{name: "db", book: b, entered: make(chan struct{})}
	a.Add(db)

	errc := make(chan error, 1)
	started := time.Now()
	go func() { errc <- a.Run(context.Background()) }()
	select {
	case <-db.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("db start did not begin")
	}
	hooks.wait(t) <- syscall.SIGTERM
	select {
	case err := <-errc:
		if !errors.Is(err, ErrStartupAborted) {
			t.Fatalf("err = %v", err)
		}
		if time.Since(started) > 2*time.Second {
			t.Fatalf("abort waited for the start timeout: %s", time.Since(started))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("startup was not aborted")
	}
	if !slices.Contains(b.list(), "stop admin") {
		t.Fatalf("events %#v", b.list())
	}
}

func TestCancelDuringStartupStopsStartedServices(t *testing.T) {
	t.Parallel()
	b := &book{}
	logs := &memLog{}
	a := New(WithoutSignals(), WithLogger(slog.New(logs)))
	a.Add(&gate{name: "admin", book: b})
	db := &blockStart{name: "db", book: b, entered: make(chan struct{})}
	a.Add(db)
	a.Add(&gate{name: "worker", book: b})

	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()

	select {
	case <-db.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("db start did not begin")
	}
	cancel()

	select {
	case err := <-errc:
		if !errors.Is(err, ErrStartupAborted) {
			t.Fatalf("err = %v", err)
		}
		if !strings.Contains(err.Error(), "context canceled") {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("startup was not aborted")
	}
	got := b.list()
	want := []string{"start admin", "start db", "unblocked db", "stop admin"}
	if !slices.Equal(got, want) {
		t.Fatalf("events %#v", got)
	}
	if !logs.contains("shutdown requested") || !logs.contains("phase=startup") || !logs.contains("context canceled") {
		t.Fatalf("logs:\n%s", logs.joined())
	}
}

func TestCancelDuringStartupHookStopsStartedServices(t *testing.T) {
	t.Parallel()
	b := &book{}
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(&gate{name: "admin", book: b})
	a.Add(&gate{name: "http", book: b})
	entered := make(chan struct{})
	var once sync.Once
	a.AfterStart(func(ctx context.Context) error {
		b.add("after start")
		once.Do(func() { close(entered) })
		<-ctx.Done()
		return ctx.Err()
	})

	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("after-start hook did not begin")
	}
	cancel()
	select {
	case err := <-errc:
		if !errors.Is(err, ErrStartupAborted) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("startup hook was not aborted")
	}
	got := b.list()
	want := []string{"start admin", "start http", "after start", "stop http", "stop admin"}
	if !slices.Equal(got, want) {
		t.Fatalf("events %#v", got)
	}
}

func TestPreCanceledContextAbortsBlockingStart(t *testing.T) {
	t.Parallel()
	b := &book{}
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(&gate{name: "admin", book: b})
	a.Add(&blockStart{name: "db", book: b, entered: make(chan struct{})})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := a.Run(ctx)
	if !errors.Is(err, ErrStartupAborted) {
		t.Fatalf("err = %v", err)
	}
	got := b.list()
	want := []string{"start admin", "start db", "unblocked db", "stop admin"}
	if !slices.Equal(got, want) {
		t.Fatalf("events %#v", got)
	}
}
