package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestDependencyLaterServiceReadsClient(t *testing.T) {
	t.Parallel()
	client := &memDB{id: 7}
	logger := quiet()
	db := Dependency("db",
		func(ctx context.Context) (*memDB, error) {
			if ctx.Value(dependencyCtxKey{}) != "kept" {
				return nil, errors.New("start context lost the Run value")
			}
			if Logger(ctx) != logger {
				return nil, errors.New("start context lost the app logger")
			}
			return client, nil
		},
		func(ctx context.Context, got *memDB) error {
			if got != client {
				return errors.New("ping saw a different client")
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			return nil
		},
		func(context.Context, *memDB) error { return nil },
	)

	type read struct {
		client *memDB
		err    error
		ping   error
	}
	got := make(chan read, 1)
	a := New(WithoutSignals(), WithLogger(logger))
	a.Add(db)
	a.Add(RunFunc("api", func(ctx context.Context) error {
		c, err := db.Get()
		got <- read{c, err, db.Ping(ctx)}
		<-ctx.Done()
		return nil
	}))

	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), dependencyCtxKey{}, "kept"))
	defer cancel()
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()

	var seen read
	select {
	case seen = <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("later service did not read the client")
	}
	cancel()
	if err := awaitRun(t, errc); err != nil {
		t.Fatal(err)
	}
	if seen.err != nil || seen.client != client || seen.ping != nil {
		t.Fatalf("later service saw %+v", seen)
	}
	if _, err := db.Get(); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Get after Run = %v", err)
	}
}

func TestDependencyFailedPingStopsStartup(t *testing.T) {
	t.Parallel()
	want := errors.New("db down")
	client := &memDB{id: 1}
	closed := make(chan *memDB, 1)
	db := Dependency("orders",
		func(context.Context) (*memDB, error) { return client, nil },
		func(context.Context, *memDB) error { return want },
		func(_ context.Context, got *memDB) error {
			closed <- got
			return nil
		},
	)
	after := &runFlag{name: "api"}
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(db)
	a.Add(after)
	err := a.Run(context.Background())
	if !errors.Is(err, want) {
		t.Fatalf("Run error = %v", err)
	}
	select {
	case got := <-closed:
		if got != client {
			t.Fatal("close did not receive the client that failed ping")
		}
	default:
		t.Fatal("failed ping left the client open")
	}
	if after.started.Load() {
		t.Fatal("a service registered after the dependency was started")
	}
	if _, err := db.Get(); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Get() error = %v", err)
	}
}

func TestDependencyOpenHonoursStartTimeout(t *testing.T) {
	t.Parallel()
	entered := make(chan struct{})
	var closed atomic.Bool
	db := Dependency("db",
		func(ctx context.Context) (*memDB, error) {
			close(entered)
			<-ctx.Done()
			return nil, ctx.Err()
		},
		nil,
		func(context.Context, *memDB) error {
			closed.Store(true)
			return nil
		},
	)
	after := &runFlag{name: "api"}
	a := New(WithoutSignals(), WithLogger(quiet()), WithStartTimeout(50*time.Millisecond))
	a.Add(db)
	a.Add(after)

	errc := make(chan error, 1)
	go func() { errc <- a.Run(context.Background()) }()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("open did not start")
	}
	err := awaitRun(t, errc)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run error = %v, want the start deadline", err)
	}
	if after.started.Load() {
		t.Fatal("later service started after the dial timed out")
	}
	if closed.Load() {
		t.Fatal("close called after open returned the deadline")
	}
	if _, err := db.Get(); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Get() error = %v", err)
	}
}

func TestDependencyCloseHonoursStopDeadline(t *testing.T) {
	t.Parallel()
	const timeout = 200 * time.Millisecond
	type stopView struct {
		err   error
		fresh bool
	}
	view := make(chan stopView, 1)
	db := Dependency("db",
		func(context.Context) (struct{}, error) { return struct{}{}, nil },
		nil,
		func(ctx context.Context, _ struct{}) error {
			deadline, ok := ctx.Deadline()
			fresh := ok && ctx.Err() == nil && time.Until(deadline) >= timeout/2
			<-ctx.Done()
			view <- stopView{ctx.Err(), fresh}
			return ctx.Err()
		},
	)
	errc := startAndCancel(t, quiet(), timeout, db)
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
	err := awaitRun(t, errc)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run error = %v, want the stop deadline", err)
	}
}

func TestDependencyCloseErrorFromRun(t *testing.T) {
	t.Parallel()
	want := errors.New("reset")
	db := Dependency("db",
		func(context.Context) (*memDB, error) { return &memDB{}, nil },
		nil,
		func(context.Context, *memDB) error { return want },
	)
	err := awaitRun(t, startAndCancel(t, quiet(), time.Second, db))
	if !errors.Is(err, want) {
		t.Fatalf("Run error = %v", err)
	}
	if _, err := db.Get(); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Get() error = %v", err)
	}
}

// runFlag records whether Start ran. It stands in for the service registered
// after a dependency.
type runFlag struct {
	name    string
	started atomic.Bool
}

func (s *runFlag) Name() string { return s.name }

func (s *runFlag) Start(context.Context) error {
	s.started.Store(true)
	return nil
}

func (s *runFlag) Stop(context.Context) error { return nil }
