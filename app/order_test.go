package app

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"
)

// holdStart blocks inside Start until release is closed. entered is closed
// once, when Start begins waiting.
type holdStart struct {
	name    string
	book    *book
	entered chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func (s *holdStart) Name() string { return s.name }

func (s *holdStart) Start(context.Context) error {
	s.book.add("start " + s.name)
	s.once.Do(func() { close(s.entered) })
	<-s.release
	return nil
}

func (s *holdStart) Stop(context.Context) error {
	s.book.add("stop " + s.name)
	return nil
}

// TestNextServiceWaitsForEarlierStart locks registration order when a Start
// blocks. TestStartOrderAndReverseStop covers services that return immediately.
func TestNextServiceWaitsForEarlierStart(t *testing.T) {
	t.Parallel()
	b := &book{}
	release := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(release) }) }
	t.Cleanup(open)

	http := &holdStart{
		name:    "http",
		book:    b,
		entered: make(chan struct{}),
		release: release,
	}
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(&gate{name: "db", book: b})
	a.Add(http)
	a.Add(&gate{name: "worker", book: b})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()

	select {
	case <-http.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("http start did not begin")
	}
	if got := b.list(); !slices.Equal(got, []string{"start db", "start http"}) {
		t.Fatalf("worker started before http was ready: %#v", got)
	}

	open()
	waitFor(t, a, StateRunning)
	cancel()
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	want := []string{
		"start db", "start http", "start worker",
		"stop worker", "stop http", "stop db",
	}
	if got := b.list(); !slices.Equal(got, want) {
		t.Fatalf("events %#v", got)
	}
}

// holdStop blocks inside Stop until release is closed. entered is closed
// once, when Stop begins waiting. The stop is recorded before the wait so
// the test can see which service is in Stop.
type holdStop struct {
	name    string
	book    *book
	entered chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func (s *holdStop) Name() string { return s.name }

func (s *holdStop) Start(context.Context) error {
	s.book.add("start " + s.name)
	return nil
}

func (s *holdStop) Stop(context.Context) error {
	s.book.add("stop " + s.name)
	s.once.Do(func() { close(s.entered) })
	<-s.release
	return nil
}

// TestEarlierServiceWaitsForLaterStop locks reverse order when a Stop blocks.
// The timeout tests cover a Stop that misses its deadline; this one has no
// deadline in play.
func TestEarlierServiceWaitsForLaterStop(t *testing.T) {
	t.Parallel()
	b := &book{}
	release := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(release) }) }
	t.Cleanup(open)

	http := &holdStop{
		name:    "http",
		book:    b,
		entered: make(chan struct{}),
		release: release,
	}
	a := New(WithoutSignals(), WithLogger(quiet()), WithStopTimeout(0))
	a.Add(&gate{name: "db", book: b})
	a.Add(&gate{name: "cache", book: b})
	a.Add(http)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()
	waitFor(t, a, StateRunning)
	cancel()

	select {
	case <-http.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("http stop did not begin")
	}
	if got := b.list(); slices.Contains(got, "stop cache") || slices.Contains(got, "stop db") {
		t.Fatalf("earlier service stopped while http was still in Stop: %#v", got)
	}

	open()
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	want := []string{
		"start db", "start cache", "start http",
		"stop http", "stop cache", "stop db",
	}
	if got := b.list(); !slices.Equal(got, want) {
		t.Fatalf("events %#v", got)
	}
}
