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
