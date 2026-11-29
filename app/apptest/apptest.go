package apptest

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Izmno/groundwork/app"
)

// Service is a Service stand-in. Set OnStart and OnStop to script behavior.
// Starts and Stops count calls and are safe to read while the app is running.
type Service struct {
	ServiceName string
	OnStart     func(context.Context) error
	OnStop      func(context.Context) error
	Starts      atomic.Int32
	Stops       atomic.Int32
}

// Name returns ServiceName, or "test" when it is empty.
func (s *Service) Name() string {
	if s.ServiceName != "" {
		return s.ServiceName
	}
	return "test"
}

// Start records the call and runs OnStart when it is set.
func (s *Service) Start(ctx context.Context) error {
	s.Starts.Add(1)
	if s.OnStart != nil {
		return s.OnStart(ctx)
	}
	return nil
}

// Stop records the call and runs OnStop when it is set.
func (s *Service) Stop(ctx context.Context) error {
	s.Stops.Add(1)
	if s.OnStop != nil {
		return s.OnStop(ctx)
	}
	return nil
}

// Start runs a in a goroutine and waits until it reports StateRunning.
// The returned function cancels the app and waits for Run to return.
// It is also registered with t.Cleanup. A non-nil Run error fails the test.
// The app should be built with app.WithoutSignals when the test process must
// not react to SIGINT or SIGTERM.
func Start(t testing.TB, a *app.App) (stop func()) {
	t.Helper()
	if a == nil {
		t.Fatal("nil app")
	}
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		switch a.State() {
		case app.StateRunning:
			var once sync.Once
			stop = func() {
				once.Do(func() {
					cancel()
					select {
					case err := <-errc:
						if err != nil {
							t.Errorf("app.Run: %v", err)
						}
					case <-time.After(5 * time.Second):
						t.Error("apptest: timed out waiting for shutdown")
					}
				})
			}
			t.Cleanup(stop)
			return stop
		case app.StateStopped:
			cancel()
			err := errors.New("app stopped before it was running")
			select {
			case got := <-errc:
				err = got
			case <-time.After(time.Second):
			}
			t.Fatalf("app stopped early: %v", err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	t.Fatal("timed out waiting for the app to run")
	return nil
}
