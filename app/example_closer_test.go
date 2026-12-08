package app

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

func ExampleFromContextCloser() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	acks := make(chan struct{})
	close(acks)
	a := New(
		WithoutSignals(),
		WithLogger(slog.New(slog.DiscardHandler)),
		WithStopTimeout(time.Second),
	)
	a.Add(FromContextCloser("producer", func(ctx context.Context) error {
		select {
		case <-acks:
			fmt.Println("flushed")
			return nil
		case <-ctx.Done():
			fmt.Println(ctx.Err())
			return ctx.Err()
		}
	}))
	fmt.Println(a.Run(ctx) == nil)
	// Output:
	// flushed
	// true
}

func ExampleFromCloseFunc() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// A method value of shape Close() can be passed directly:
	// FromCloseFunc("broker", conn.Close).
	closed := false
	a := New(WithoutSignals(), WithLogger(slog.New(slog.DiscardHandler)))
	a.Add(FromCloseFunc("broker", func() { closed = true }))
	fmt.Println(a.Run(ctx) == nil)
	fmt.Println(closed)
	// Output:
	// true
	// true
}
