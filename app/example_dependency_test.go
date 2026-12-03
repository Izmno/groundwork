package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
)

func ExampleDependency() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// A stand-in for a database handle. open dials it, ping checks it, and
	// close releases it. Get is how the rest of the process reaches it.
	db := Dependency("db",
		func(ctx context.Context) (*dbClient, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			fmt.Println("open")
			return &dbClient{}, nil
		},
		func(ctx context.Context, client *dbClient) error {
			if client == nil {
				return errors.New("nil client")
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			fmt.Println("ping")
			return nil
		},
		func(ctx context.Context, _ *dbClient) error {
			fmt.Println("close")
			return ctx.Err()
		},
	)

	a := New(WithoutSignals(), WithLogger(slog.New(slog.DiscardHandler)))
	a.Add(db)
	a.Add(RunFunc("query", func(ctx context.Context) error {
		client, err := db.Get()
		if err != nil {
			return err
		}
		fmt.Println(client.Query())
		fmt.Println("ready", db.Ping(ctx) == nil)
		cancel()
		<-ctx.Done()
		return nil
	}))

	err := a.Run(ctx)
	_, getErr := db.Get()
	fmt.Println("run", err == nil)
	fmt.Println("after", errors.Is(getErr, ErrNotOpen))
	// Output:
	// open
	// ping
	// row
	// ping
	// ready true
	// close
	// run true
	// after true
}

// dbClient is the fake database in ExampleDependency.
type dbClient struct{}

func (c *dbClient) Query() string { return "row" }
