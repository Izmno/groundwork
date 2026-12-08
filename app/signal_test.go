package app

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"syscall"
	"testing"
	"time"
)

// TestSignalStopsServicesInReverse delivers the default SIGINT through the
// notify seam and requires the services to stop in reverse. TestOSSignal
// covers a real SIGTERM with no services, and TestInjectedSignals covers a
// second signal forcing exit.
func TestSignalStopsServicesInReverse(t *testing.T) {
	t.Parallel()
	b := &book{}
	a := New(WithLogger(quiet()))
	notified := make(chan chan<- os.Signal, 1)
	exited := make(chan int, 1)
	var got []os.Signal
	a.notify = func(c chan<- os.Signal, sigs ...os.Signal) {
		got = append([]os.Signal(nil), sigs...)
		notified <- c
	}
	a.stopNotify = func(chan<- os.Signal) {}
	a.exit = func(code int) { exited <- code }
	a.Add(&gate{name: "db", book: b})
	a.Add(&gate{name: "http", book: b})
	a.Add(&gate{name: "worker", book: b})

	errc := make(chan error, 1)
	go func() { errc <- a.Run(context.Background()) }()
	var sig chan<- os.Signal
	select {
	case sig = <-notified:
	case <-time.After(2 * time.Second):
		t.Fatal("signal notify was not installed")
	}
	waitFor(t, a, StateRunning)
	sig <- os.Interrupt

	select {
	case err := <-errc:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("signal did not stop the app")
	}
	want := []string{
		"start db", "start http", "start worker",
		"stop worker", "stop http", "stop db",
	}
	if gotEvents := b.list(); !slices.Equal(gotEvents, want) {
		t.Fatalf("events %#v", gotEvents)
	}
	if a.State() != StateStopped {
		t.Fatalf("state %s", a.State())
	}
	wantSigs := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !slices.Equal(got, wantSigs) {
		t.Fatalf("notify signals %#v", got)
	}
	select {
	case code := <-exited:
		t.Fatalf("signal forced exit %d", code)
	default:
	}
}

// TestWithSignalsReplacesTheDefaultSet checks that Run registers only the
// signals passed to WithSignals. The seam records them; the process default
// is not also installed.
func TestWithSignalsReplacesTheDefaultSet(t *testing.T) {
	t.Parallel()
	a := New(WithLogger(quiet()), WithSignals(syscall.SIGTERM))
	notified := make(chan chan<- os.Signal, 1)
	var got []os.Signal
	a.notify = func(c chan<- os.Signal, sigs ...os.Signal) {
		got = append([]os.Signal(nil), sigs...)
		notified <- c
	}
	a.stopNotify = func(chan<- os.Signal) {}
	a.exit = func(int) {}

	errc := make(chan error, 1)
	go func() { errc <- a.Run(context.Background()) }()
	var sig chan<- os.Signal
	select {
	case sig = <-notified:
	case <-time.After(2 * time.Second):
		t.Fatal("signal notify was not installed")
	}
	if len(got) != 1 || got[0] != syscall.SIGTERM {
		t.Fatalf("notify signals %#v, want only SIGTERM", got)
	}
	waitFor(t, a, StateRunning)
	sig <- syscall.SIGTERM
	select {
	case err := <-errc:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("configured signal did not stop the app")
	}
	if a.State() != StateStopped {
		t.Fatalf("state %s", a.State())
	}
}

// TestSignalDuringDrainAfterCancel is the counterpart of
// TestCancelDuringDrainAfterSignal. Cancel starts the drain. A later signal
// ends it, and does not force the process to exit.
func TestSignalDuringDrainAfterCancel(t *testing.T) {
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
	cancel()
	waitFor(t, a, StateDraining)
	if slices.Contains(b.list(), "stop db") {
		t.Fatalf("stopped before the signal: %#v", b.list())
	}
	interrupted := time.Now()
	sig <- syscall.SIGTERM

	select {
	case err := <-errc:
		if err != nil {
			t.Fatal(err)
		}
		if time.Since(interrupted) > 800*time.Millisecond {
			t.Fatalf("drain continued for %s after the signal", time.Since(interrupted))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("signal during drain did not reach stop")
	}
	if !slices.Equal(b.list(), []string{"start db", "stop db"}) {
		t.Fatalf("events %#v", b.list())
	}
	if !logs.contains("drain interrupted") || !logs.contains("signal=terminated") {
		t.Fatalf("logs:\n%s", logs.joined())
	}
	select {
	case code := <-hooks.exited:
		t.Fatalf("signal during drain forced exit %d", code)
	default:
	}
}
