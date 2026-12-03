package app

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// failAfterReady reports err with Fail and still returns nil from Start, so
// the service counts as started. The failure is queued before Start returns.
type failAfterReady struct {
	name string
	book *book
	err  error
}

func (f *failAfterReady) Name() string { return f.name }

func (f *failAfterReady) Start(ctx context.Context) error {
	f.book.add("start " + f.name)
	Fail(ctx, f.err)
	return nil
}

func (f *failAfterReady) Stop(context.Context) error {
	f.book.add("stop " + f.name)
	return nil
}

// TestFailureFromStartStopsOnlyWhatStarted is a failure observed before the
// app is running. The service that reported it had already returned from
// Start, so it is stopped. Anything registered after it does not start.
// TestStartFailureRollsBack covers a Start that returns the error itself,
// which does not stop that service.
func TestFailureFromStartStopsOnlyWhatStarted(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	b := &book{}
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(&gate{name: "db", book: b})
	a.Add(&failAfterReady{name: "http", book: b, err: boom})
	a.Add(&gate{name: "worker", book: b})

	err := a.Run(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("Run error %v", err)
	}
	if errors.Is(err, ErrStartupAborted) {
		t.Fatalf("Run error %v, a reported failure is not an aborted startup", err)
	}
	want := []string{"start db", "start http", "stop http", "stop db"}
	if got := b.list(); !slices.Equal(got, want) {
		t.Fatalf("events %#v", got)
	}
	if a.State() != StateStopped {
		t.Fatalf("state %s", a.State())
	}
}

// TestRunningFailureStopsInReverse waits until the app is running, then lets
// a service fail. TestRuntimeFailureAndPanic returns the error but does not
// pin the failure to after StateRunning, and does not check stop order.
func TestRunningFailureStopsInReverse(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	b := &book{}
	release := make(chan struct{})
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(&gate{name: "db", book: b})
	a.Add(&gate{name: "http", book: b})
	a.Add(RunFunc("worker", func(context.Context) error {
		<-release
		return boom
	}))

	errc := make(chan error, 1)
	go func() { errc <- a.Run(context.Background()) }()
	waitFor(t, a, StateRunning)
	close(release)

	select {
	case err := <-errc:
		if !errors.Is(err, boom) {
			t.Fatalf("Run error %v", err)
		}
		if errors.Is(err, ErrStartupAborted) {
			t.Fatalf("Run error %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("failure did not stop the app")
	}
	want := []string{"start db", "start http", "stop http", "stop db"}
	if got := b.list(); !slices.Equal(got, want) {
		t.Fatalf("events %#v", got)
	}
	if a.State() != StateStopped {
		t.Fatalf("state %s", a.State())
	}
}

// TestRunningFailureJoinsStopErrors reports the service failure and a Stop
// error from another service together. Stopping continues after the Stop error.
func TestRunningFailureJoinsStopErrors(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	stuck := errors.New("db stuck")
	b := &book{}
	release := make(chan struct{})
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(&gate{name: "db", book: b, stopErr: stuck})
	a.Add(&gate{name: "http", book: b})
	a.Add(RunFunc("worker", func(context.Context) error {
		<-release
		return boom
	}))

	errc := make(chan error, 1)
	go func() { errc <- a.Run(context.Background()) }()
	waitFor(t, a, StateRunning)
	close(release)

	select {
	case err := <-errc:
		if !errors.Is(err, boom) || !errors.Is(err, stuck) {
			t.Fatalf("Run error %v, want the failure and the stop error", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("failure did not stop the app")
	}
	want := []string{"start db", "start http", "stop http", "stop db"}
	if got := b.list(); !slices.Equal(got, want) {
		t.Fatalf("events %#v", got)
	}
}
