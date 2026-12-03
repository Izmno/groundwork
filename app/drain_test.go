package app

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCancelDuringDrainAfterFailure(t *testing.T) {
	t.Parallel()
	b := &book{}
	logs := &memLog{}
	a := New(WithoutSignals(), WithLogger(slog.New(logs)), WithDrainDelay(3*time.Second))
	a.Add(&gate{name: "db", book: b})
	// Hold the failure until the app is running. If Fail is observed during
	// startup, the drain delay is skipped and StateDraining is only a
	// momentary step on the way to StateStopped.
	release := make(chan struct{})
	a.Add(RunFunc("fails", func(context.Context) error {
		<-release
		return errors.New("boom")
	}))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()
	waitFor(t, a, StateRunning)
	close(release)
	waitFor(t, a, StateDraining)
	if slices.Contains(b.list(), "stop db") {
		t.Fatalf("stopped before the drain could be canceled: %#v", b.list())
	}
	canceled := time.Now()
	cancel()

	select {
	case err := <-errc:
		if time.Since(canceled) > 800*time.Millisecond {
			t.Fatalf("drain continued for %s after cancel", time.Since(canceled))
		}
		if err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancel during drain did not reach stop")
	}
	if !slices.Contains(b.list(), "stop db") {
		t.Fatalf("events %#v", b.list())
	}
	if a.State() != StateStopped {
		t.Fatalf("state %s", a.State())
	}
	if !logs.contains("drain interrupted") || !logs.contains("context canceled") {
		t.Fatalf("logs:\n%s", logs.joined())
	}
}

func TestSignalDuringDrainAfterFailure(t *testing.T) {
	t.Parallel()
	b := &book{}
	logs := &memLog{}
	a := New(WithLogger(slog.New(logs)), WithDrainDelay(3*time.Second))
	hooks := newSigHook(a)
	a.Add(&gate{name: "admin", book: b})
	a.Add(&gate{name: "http", book: b})
	// Hold the failure until the app is running. A RunFunc that returns
	// immediately can lose the race with StateRunning: startup then skips
	// the drain, and a poll of State() sees StateStopped.
	release := make(chan struct{})
	a.Add(RunFunc("fails", func(context.Context) error {
		<-release
		return errors.New("boom")
	}))

	errc := make(chan error, 1)
	go func() { errc <- a.Run(context.Background()) }()
	sig := hooks.wait(t)
	waitFor(t, a, StateRunning)
	close(release)
	waitFor(t, a, StateDraining)
	if slices.Contains(b.list(), "stop http") || slices.Contains(b.list(), "stop admin") {
		t.Fatalf("stopped before the signal: %#v", b.list())
	}
	sig <- syscall.SIGTERM

	select {
	case err := <-errc:
		if err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("signal during drain did not reach stop")
	}
	got := b.list()
	if !slices.Contains(got, "stop http") || !slices.Contains(got, "stop admin") {
		t.Fatalf("events %#v", got)
	}
	// Reverse stop order: the runner has no book entry, then http, then admin.
	if slices.Index(got, "stop http") > slices.Index(got, "stop admin") {
		t.Fatalf("stop order %#v", got)
	}
	select {
	case code := <-hooks.exited:
		t.Fatalf("signal during drain forced exit %d", code)
	default:
	}
	if !logs.contains("drain interrupted") || !logs.contains("signal=terminated") {
		t.Fatalf("logs:\n%s", logs.joined())
	}
}

func TestCancelDuringDrainAfterSignal(t *testing.T) {
	t.Parallel()
	b := &book{}
	logs := &memLog{}
	a := New(WithLogger(slog.New(logs)), WithDrainDelay(3*time.Second))
	hooks := newSigHook(a)
	a.Add(&gate{name: "db", book: b})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()
	sig := hooks.wait(t)
	waitFor(t, a, StateRunning)
	sig <- syscall.SIGTERM
	waitFor(t, a, StateDraining)
	time.Sleep(30 * time.Millisecond)
	canceled := time.Now()
	cancel()

	select {
	case err := <-errc:
		if err != nil {
			t.Fatal(err)
		}
		if time.Since(canceled) > time.Second {
			t.Fatalf("drain continued for %s after cancel", time.Since(canceled))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancel during drain did not reach stop")
	}
	if !slices.Equal(b.list(), []string{"start db", "stop db"}) {
		t.Fatalf("events %#v", b.list())
	}
	if !logs.contains("drain interrupted") || !logs.contains("context canceled") {
		t.Fatalf("logs:\n%s", logs.joined())
	}
}

func TestSignalDrainWaitsUntilEscalated(t *testing.T) {
	t.Parallel()
	h := &holder{}
	a := New(WithLogger(quiet()), WithDrainDelay(200*time.Millisecond))
	hooks := newSigHook(a)
	a.Add(h)

	errc := make(chan error, 1)
	go func() { errc <- a.Run(context.Background()) }()
	sig := hooks.wait(t)
	waitFor(t, a, StateRunning)
	sent := time.Now()
	sig <- syscall.SIGTERM
	waitFor(t, a, StateDraining)
	if h.ctx == nil || h.ctx.Err() != nil {
		t.Fatalf("start context canceled during drain: %v", h.ctx)
	}
	select {
	case err := <-errc:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not return")
	}
	if elapsed := time.Since(sent); elapsed < 160*time.Millisecond {
		t.Fatalf("drain ended early: %s", elapsed)
	}
	if h.ctx.Err() == nil {
		t.Fatal("start context should be canceled once stopping begins")
	}
}
