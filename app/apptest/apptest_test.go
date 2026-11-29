package apptest_test

import (
	"context"
	"testing"

	"github.com/Izmno/groundwork/app"
	"github.com/Izmno/groundwork/app/apptest"
)

func TestStartStopsWithTheTest(t *testing.T) {
	t.Parallel()
	svc := &apptest.Service{ServiceName: "worker"}
	svc.OnStart = func(ctx context.Context) error {
		app.Go(ctx, func() error {
			<-ctx.Done()
			return nil
		})
		return nil
	}
	a := app.New(app.WithoutSignals(), app.WithService(svc))
	stop := apptest.Start(t, a)
	if a.State() != app.StateRunning {
		t.Fatalf("state %s", a.State())
	}
	stop()
	if a.State() != app.StateStopped {
		t.Fatalf("state %s", a.State())
	}
	if svc.Starts.Load() != 1 || svc.Stops.Load() != 1 {
		t.Fatalf("starts %d stops %d", svc.Starts.Load(), svc.Stops.Load())
	}
}

func TestCounts(t *testing.T) {
	t.Parallel()
	svc := &apptest.Service{}
	a := app.New(app.WithoutSignals(), app.WithService(svc))
	stop := apptest.Start(t, a)
	stop()
	if svc.Starts.Load() != 1 || svc.Stops.Load() != 1 {
		t.Fatalf("starts %d stops %d", svc.Starts.Load(), svc.Stops.Load())
	}
}
