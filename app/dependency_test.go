package app

import (
	"context"
	"errors"
	"testing"
)

type memDB struct {
	id int
}

type dependencyCtxKey struct{}

// Compile-time check that a dependency can be registered as a service.
var _ Service = (*Resource[*memDB])(nil)

func TestDependencyPassesStartAndStopContexts(t *testing.T) {
	t.Parallel()
	start := context.WithValue(context.Background(), dependencyCtxKey{}, "dsn")
	stop := context.WithValue(context.Background(), dependencyCtxKey{}, "bye")

	var opened *memDB
	var pingCtx context.Context
	var pingClient *memDB
	var stopCtx context.Context
	var closed *memDB
	db := Dependency("db",
		func(ctx context.Context) (*memDB, error) {
			if ctx != start {
				t.Errorf("open context = %v, want the Start context", ctx)
			}
			opened = &memDB{id: 3}
			return opened, nil
		},
		func(ctx context.Context, client *memDB) error {
			pingCtx = ctx
			pingClient = client
			return nil
		},
		func(ctx context.Context, client *memDB) error {
			stopCtx = ctx
			closed = client
			return nil
		},
	)

	if err := db.Start(start); err != nil {
		t.Fatal(err)
	}
	if pingCtx != start {
		t.Fatal("ping did not see the Start context")
	}
	if pingClient != opened {
		t.Fatal("ping did not see the client open returned")
	}
	got, err := db.Get()
	if err != nil {
		t.Fatal(err)
	}
	if got != opened {
		t.Fatalf("Get() = %p, open returned %p", got, opened)
	}
	if err := db.Stop(stop); err != nil {
		t.Fatal(err)
	}
	if stopCtx != stop {
		t.Fatal("close did not see the Stop context")
	}
	if closed != opened {
		t.Fatal("close did not see the client open returned")
	}
}

func TestDependencyGetAroundLifecycle(t *testing.T) {
	t.Parallel()
	client := &memDB{id: 1}
	db := Dependency("db",
		func(context.Context) (*memDB, error) { return client, nil },
		nil,
		func(context.Context, *memDB) error { return nil },
	)
	if _, err := db.Get(); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Get before Start = %v", err)
	}
	if err := db.Ping(context.Background()); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Ping before Start = %v", err)
	}
	if err := db.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := db.Get()
	if err != nil || got != client {
		t.Fatalf("Get() = %v, %v", got, err)
	}
	if err := db.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := db.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Get(); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Get after Stop = %v", err)
	}
	if err := db.Ping(context.Background()); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Ping after Stop = %v", err)
	}
}

func TestDependencyNilClientIsOpen(t *testing.T) {
	t.Parallel()
	db := Dependency("db",
		func(context.Context) (*memDB, error) { return nil, nil },
		nil,
		nil,
	)
	if err := db.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := db.Get()
	if err != nil || got != nil {
		t.Fatalf("Get() = %v, %v, want a published nil client", got, err)
	}
	if err := db.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestDependencyNilOpen(t *testing.T) {
	t.Parallel()
	db := Dependency[*memDB]("db", nil, nil, func(context.Context, *memDB) error {
		t.Fatal("close called")
		return nil
	})
	if err := db.Start(context.Background()); err == nil || err.Error() != "nil open" {
		t.Fatalf("Start error = %v", err)
	}
	if _, err := db.Get(); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Get() error = %v", err)
	}
	if err := db.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestDependencyOpenErrorDoesNotClose(t *testing.T) {
	t.Parallel()
	want := errors.New("dial failed")
	closed := false
	db := Dependency("db",
		func(context.Context) (*memDB, error) { return &memDB{}, want },
		func(context.Context, *memDB) error {
			t.Fatal("ping called")
			return nil
		},
		func(context.Context, *memDB) error {
			closed = true
			return nil
		},
	)
	err := db.Start(context.Background())
	if !errors.Is(err, want) {
		t.Fatalf("Start error = %v", err)
	}
	if err == nil || err.Error() != "open: dial failed" {
		t.Fatalf("Start error = %v, want the open step named", err)
	}
	if closed {
		t.Fatal("close called after open failed")
	}
	if _, err := db.Get(); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Get() error = %v", err)
	}
}

func TestDependencyCloseError(t *testing.T) {
	t.Parallel()
	want := errors.New("broken pipe")
	db := Dependency("db",
		func(context.Context) (*memDB, error) { return &memDB{}, nil },
		nil,
		func(context.Context, *memDB) error { return want },
	)
	if err := db.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := db.Stop(context.Background()); !errors.Is(err, want) {
		t.Fatalf("Stop error = %v", err)
	}
	if _, err := db.Get(); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Get after failed close = %v", err)
	}
	if err := db.Stop(context.Background()); err != nil {
		t.Fatalf("second Stop = %v, want a single close", err)
	}
}

func TestDependencyNilClose(t *testing.T) {
	t.Parallel()
	db := Dependency("db",
		func(context.Context) (*memDB, error) { return &memDB{}, nil },
		nil,
		nil,
	)
	if err := db.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := db.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Get(); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Get() error = %v", err)
	}
}

func TestDependencyName(t *testing.T) {
	t.Parallel()
	open := func(context.Context) (*memDB, error) { return &memDB{}, nil }
	if got := serviceName(Dependency("", open, nil, nil)); got != "dependency" {
		t.Fatalf("empty name %q", got)
	}
	if got := serviceName(Dependency("orders", open, nil, nil)); got != "orders" {
		t.Fatalf("name %q", got)
	}
	if Dependency("orders", open, nil, nil).Name() != "orders" {
		t.Fatal("Name did not return the registered name")
	}
}

func TestDependencyStartWhileOpenDoesNotDialAgain(t *testing.T) {
	t.Parallel()
	calls := 0
	db := Dependency("db",
		func(context.Context) (*memDB, error) {
			calls++
			return &memDB{id: calls}, nil
		},
		nil,
		nil,
	)
	if err := db.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := db.Start(context.Background()); err == nil || err.Error() != "already open" {
		t.Fatalf("second Start = %v", err)
	}
	if calls != 1 {
		t.Fatalf("open called %d times", calls)
	}
	got, err := db.Get()
	if err != nil || got.id != 1 {
		t.Fatalf("Get() = %+v, %v", got, err)
	}
}

func TestDependencyStopWhenNotOpen(t *testing.T) {
	t.Parallel()
	closed := false
	db := Dependency("db",
		func(context.Context) (*memDB, error) { return &memDB{}, nil },
		nil,
		func(context.Context, *memDB) error {
			closed = true
			return nil
		},
	)
	if err := db.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if closed {
		t.Fatal("close called before Start")
	}
}

func TestDependencyRestartAfterStop(t *testing.T) {
	t.Parallel()
	var opened []*memDB
	var closed []*memDB
	db := Dependency("db",
		func(context.Context) (*memDB, error) {
			client := &memDB{id: len(opened) + 1}
			opened = append(opened, client)
			return client, nil
		},
		nil,
		func(_ context.Context, client *memDB) error {
			closed = append(closed, client)
			return nil
		},
	)
	if err := db.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := db.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := db.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := db.Get()
	if err != nil {
		t.Fatal(err)
	}
	if got != opened[1] {
		t.Fatal("Get did not return the client from the second open")
	}
	if err := db.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(closed) != 2 || closed[0] != opened[0] || closed[1] != opened[1] {
		t.Fatalf("closed %v, opened %v", closed, opened)
	}
}

func TestDependencyPingFailureClosesAndStaysUnpublished(t *testing.T) {
	t.Parallel()
	want := errors.New("db down")
	client := &memDB{id: 9}
	var pingCtx context.Context
	var closed *memDB
	var closeCtx context.Context
	start := context.WithValue(context.Background(), dependencyCtxKey{}, "up")
	db := Dependency("db",
		func(context.Context) (*memDB, error) { return client, nil },
		func(ctx context.Context, got *memDB) error {
			pingCtx = ctx
			if got != client {
				t.Fatal("ping saw a different client")
			}
			return want
		},
		func(ctx context.Context, got *memDB) error {
			closeCtx = ctx
			closed = got
			return nil
		},
	)
	err := db.Start(start)
	if !errors.Is(err, want) {
		t.Fatalf("Start error = %v", err)
	}
	if err == nil || err.Error() != "ping: db down" {
		t.Fatalf("Start error = %v, want the ping step named", err)
	}
	if pingCtx != start || closeCtx != start {
		t.Fatal("ping or close did not see the Start context")
	}
	if closed != client {
		t.Fatal("close did not receive the client that failed ping")
	}
	if _, err := db.Get(); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Get() error = %v", err)
	}
}

func TestDependencyPingFailureJoinsCloseError(t *testing.T) {
	t.Parallel()
	pingErr := errors.New("db down")
	closeErr := errors.New("reset")
	db := Dependency("db",
		func(context.Context) (*memDB, error) { return &memDB{}, nil },
		func(context.Context, *memDB) error { return pingErr },
		func(context.Context, *memDB) error { return closeErr },
	)
	err := db.Start(context.Background())
	if !errors.Is(err, pingErr) || !errors.Is(err, closeErr) {
		t.Fatalf("Start error = %v, want ping and close errors", err)
	}
	if _, getErr := db.Get(); !errors.Is(getErr, ErrNotOpen) {
		t.Fatalf("Get() error = %v", getErr)
	}
}

func TestDependencyStartAgainAfterPingFailure(t *testing.T) {
	t.Parallel()
	calls := 0
	db := Dependency("db",
		func(context.Context) (*memDB, error) {
			calls++
			return &memDB{id: calls}, nil
		},
		func(context.Context, *memDB) error {
			if calls == 1 {
				return errors.New("down")
			}
			return nil
		},
		func(context.Context, *memDB) error { return nil },
	)
	if err := db.Start(context.Background()); err == nil {
		t.Fatal("first Start succeeded")
	}
	if err := db.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := db.Get()
	if err != nil || got.id != 2 {
		t.Fatalf("Get() = %+v, %v", got, err)
	}
}

func TestDependencyValueClientIsCopiedToPingAndClose(t *testing.T) {
	t.Parallel()
	type handle struct{ n int }
	var pinged, closed handle
	db := Dependency("db",
		func(context.Context) (handle, error) { return handle{n: 4}, nil },
		func(_ context.Context, h handle) error {
			pinged = h
			return nil
		},
		func(_ context.Context, h handle) error {
			closed = h
			return nil
		},
	)
	if err := db.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := db.Get()
	if err != nil || got.n != 4 {
		t.Fatalf("Get() = %+v, %v", got, err)
	}
	if err := db.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if pinged.n != 4 || closed.n != 4 {
		t.Fatalf("ping saw %+v, close saw %+v", pinged, closed)
	}
}

func TestDependencyPingReportsClientError(t *testing.T) {
	t.Parallel()
	want := errors.New("slow")
	calls := 0
	db := Dependency("db",
		func(context.Context) (*memDB, error) { return &memDB{}, nil },
		func(context.Context, *memDB) error {
			calls++
			if calls == 1 {
				return nil
			}
			return want
		},
		nil,
	)
	if err := db.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := db.Ping(context.Background()); !errors.Is(err, want) {
		t.Fatalf("Ping error = %v", err)
	}
	got, err := db.Get()
	if err != nil || got == nil {
		t.Fatalf("Get() = %v, %v, a failed probe does not drop the client", got, err)
	}
}

func TestDependencyNotOpenWhileClosing(t *testing.T) {
	t.Parallel()
	entered := make(chan struct{})
	release := make(chan struct{})
	db := Dependency("db",
		func(context.Context) (*memDB, error) { return &memDB{}, nil },
		func(context.Context, *memDB) error { return nil },
		func(context.Context, *memDB) error {
			close(entered)
			<-release
			return nil
		},
	)
	if err := db.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	errc := make(chan error, 1)
	go func() { errc <- db.Stop(context.Background()) }()
	<-entered
	if _, err := db.Get(); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Get while closing = %v", err)
	}
	if err := db.Ping(context.Background()); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Ping while closing = %v", err)
	}
	close(release)
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
}
