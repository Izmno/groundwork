package app_test

import (
	"errors"
	"testing"

	"github.com/Izmno/groundwork/app"
)

func TestRecoverReturnsResult(t *testing.T) {
	t.Parallel()
	for _, want := range []error{nil, errors.New("job failed")} {
		got := app.Recover("job", func() error { return want })
		if !errors.Is(got, want) {
			t.Fatalf("Recover returned %v, want %v", got, want)
		}
	}
}

func TestRecoverCapturesPanic(t *testing.T) {
	t.Parallel()
	const jobName = "thumbnail"
	const value = "unexpected image"
	err := app.Recover(jobName, func() error { panic(value) })

	var panicErr *app.PanicError
	if !errors.As(err, &panicErr) {
		t.Fatalf("Recover returned %v, want *app.PanicError", err)
	}
	if panicErr.Service != jobName || panicErr.Value != value || panicErr.Stack == "" {
		t.Fatalf("Recover returned incomplete panic details: %#v", panicErr)
	}
}
