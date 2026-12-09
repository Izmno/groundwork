package app

import (
	"context"
	"fmt"
	"log/slog"
)

func ExampleApp_Run() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a := New(WithoutSignals(), WithLogger(slog.New(slog.DiscardHandler)))
	a.Add(RunFunc("worker", func(ctx context.Context) error {
		<-ctx.Done()
		return nil
	}))
	err := a.Run(ctx)
	fmt.Println(err == nil)
	fmt.Println(a.State())
	// Output:
	// true
	// stopped
}

func ExampleSimpleService() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	opened := false
	a := New(WithoutSignals(), WithLogger(slog.New(slog.DiscardHandler)))
	// Open a resource in StartFunc and close it in StopFunc.
	a.Add(SimpleService{
		Name: "db",
		StartFunc: func(context.Context) error {
			opened = true
			return nil
		},
		StopFunc: func(context.Context) error {
			opened = false
			fmt.Println("db stopped")
			return nil
		},
	})
	// A service that only stops. Shutdown(context.Context) error fits StopFunc.
	a.Add(SimpleService{
		Name: "http",
		StopFunc: func(context.Context) error {
			fmt.Println("http stopped")
			return nil
		},
	})
	fmt.Println(a.Run(ctx) == nil)
	fmt.Println(opened)
	// Output:
	// http stopped
	// db stopped
	// true
	// false
}
