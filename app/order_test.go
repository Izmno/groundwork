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
