package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestEachServiceKeepsItsOwnStopTimeout checks the deadline on the context
// passed to Stop, and that the timeout is reported against that service.
// TestPerServiceStopBudget checks that the next service is not stopped on a
// shared clock; this one checks the deadline each service actually receives.
// A non-positive StopTimeout keeps the app-wide deadline.
func TestEachServiceKeepsItsOwnStopTimeout(t *testing.T) {
	t.Parallel()
	const (
		appTimeout  = 2 * time.Second
		httpTimeout = 400 * time.Millisecond
	)
	var httpBudget, dbBudget time.Duration
	http := &stopGate{
		name:  "http",
		limit: httpTimeout,
		stop: func(ctx context.Context) error {
			dl, ok := ctx.Deadline()
			if !ok {
				return errors.New("http stop has no deadline")
			}
			httpBudget = time.Until(dl)
			<-ctx.Done()
			return ctx.Err()
		},
	}
	db := &stopGate{
		name:  "db",
		limit: -time.Millisecond,
		stop: func(ctx context.Context) error {
			dl, ok := ctx.Deadline()
			if !ok {
				return errors.New("db stop has no deadline")
			}
			dbBudget = time.Until(dl)
			if err := ctx.Err(); err != nil {
				return err
			}
			return nil
		},
	}

	// db is registered first, so http is stopped first.
	errc := startAndCancel(t, quiet(), appTimeout, db, http)
	select {
	case err := <-errc:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Run error %v, want the http stop timeout", err)
		}
		if !strings.Contains(err.Error(), "stop http") {
			t.Fatalf("Run error %v, want it to name http", err)
		}
		if strings.Contains(err.Error(), "stop db") {
			t.Fatalf("Run error %v, db returned nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown hung")
	}
	if httpBudget <= 0 || httpBudget > httpTimeout+30*time.Millisecond {
		t.Fatalf("http stop budget %s, want within %s", httpBudget, httpTimeout)
	}
	if httpBudget > appTimeout/4 {
		t.Fatalf("http stop budget %s, want its own timeout %s", httpBudget, httpTimeout)
	}
	// A fresh app timeout is still nearly the full 2s. A budget shared with
	// http would already be short by about httpTimeout.
	if dbBudget < appTimeout-httpTimeout/2 || dbBudget > appTimeout+30*time.Millisecond {
		t.Fatalf("db stop budget %s, want a fresh %s", dbBudget, appTimeout)
	}
}
