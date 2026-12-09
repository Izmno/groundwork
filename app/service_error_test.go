package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

var (
	_ error                       = (*ServiceError)(nil)
	_ interface{ Unwrap() error } = (*ServiceError)(nil)
	_ slog.LogValuer              = (*ServiceError)(nil)
)

func TestGoDoc_ErrorAPI(t *testing.T) {
	if PhaseStart != "start" || PhaseStop != "stop" {
		t.Fatalf("phases %q %q", PhaseStart, PhaseStop)
	}

	svc := goDoc(t, "ServiceError")
	for _, want := range []string{
		"Service", "Phase", "Err", "Error", "Unwrap", "LogValue",
		`"<phase> <service>: <cause>"`,
	} {
		if !strings.Contains(svc, want) {
			t.Fatalf("ServiceError doc missing %q\n%s", want, svc)
		}
	}

	sentinels := map[string]string{
		"ErrNilContext":     `errors.New("nil context")`,
		"ErrRunning":        `errors.New("already running")`,
		"ErrStartupAborted": `errors.New("startup aborted")`,
		"ErrStopAbandoned":  `errors.New("stop abandoned")`,
	}
	for symbol, want := range sentinels {
		doc := goDoc(t, symbol)
		if !strings.Contains(doc, want) {
			t.Fatalf("%s doc missing %q\n%s", symbol, want, doc)
		}
	}

	abandoned := goDoc(t, "ErrStopAbandoned")
	if !strings.Contains(abandoned, "extra wait") || !strings.Contains(abandoned, "WithStopTimeout") {
		t.Fatalf("ErrStopAbandoned doc:\n%s", abandoned)
	}
	if strings.Contains(strings.ToLower(abandoned), "grace") {
		t.Fatalf("ErrStopAbandoned doc mentions grace:\n%s", abandoned)
	}

	panicDoc := goDoc(t, "PanicError")
	for _, want := range []string{"Service", "Value", "Stack", "Error"} {
		if !strings.Contains(panicDoc, want) {
			t.Fatalf("PanicError doc missing %q\n%s", want, panicDoc)
		}
	}
}

func goDoc(t *testing.T, symbol string) string {
	t.Helper()
	mod := exec.Command("go", "list", "-m")
	modOut, err := mod.Output()
	if err != nil {
		t.Fatalf("go list -m: %v", err)
	}
	pkg := strings.TrimSpace(string(modOut)) + "/app." + symbol
	cmd := exec.Command("go", "doc", pkg)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go doc %s: %v\n%s", pkg, err, out)
	}
	if len(out) == 0 {
		t.Fatalf("go doc %s produced no output", pkg)
	}
	return string(out)
}

func TestSentinelErrorText(t *testing.T) {
	t.Parallel()
	cases := []struct {
		err  error
		text string
	}{
		{ErrNilContext, "nil context"},
		{ErrRunning, "already running"},
		{ErrStartupAborted, "startup aborted"},
		{ErrStopAbandoned, "stop abandoned"},
	}
	for _, tc := range cases {
		if tc.err.Error() != tc.text {
			t.Errorf("%v text %q", tc.err, tc.err.Error())
		}
		if strings.HasPrefix(tc.err.Error(), "app:") {
			t.Errorf("%v starts with app:", tc.err)
		}
	}
}

func TestRun_NilContextAndRunning(t *testing.T) {
	t.Parallel()
	a := New(WithoutSignals(), WithLogger(quiet()))
	// Run rejects a nil context; that is the case under test.
	err := a.Run(nil) //nolint:staticcheck
	if !errors.Is(err, ErrNilContext) {
		t.Fatal(err)
	}
	if strings.HasPrefix(err.Error(), "app:") {
		t.Fatalf("nil context text %q", err.Error())
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.Add(&gate{name: "db", book: &book{}})
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()
	waitFor(t, a, StateRunning)
	err = a.Run(context.Background())
	if !errors.Is(err, ErrRunning) {
		t.Fatal(err)
	}
	if strings.HasPrefix(err.Error(), "app:") {
		t.Fatalf("running text %q", err.Error())
	}
	cancel()
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
}

func TestRun_NilServiceAndNilHook_NoAppPrefix(t *testing.T) {
	t.Parallel()
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(nil)
	err := a.Run(context.Background())
	if err == nil || err.Error() != "nil service at index 0" {
		t.Fatalf("nil service: %v", err)
	}
	if strings.HasPrefix(err.Error(), "app:") {
		t.Fatal(err)
	}
	var se *ServiceError
	if errors.As(err, &se) {
		t.Fatalf("nil service is a ServiceError: %v", err)
	}

	a = New(WithoutSignals(), WithLogger(quiet()))
	a.BeforeStart(nil)
	err = a.Run(context.Background())
	if err == nil || err.Error() != "nil hook" {
		t.Fatalf("nil hook: %v", err)
	}
	if strings.HasPrefix(err.Error(), "app:") {
		t.Fatal(err)
	}
	if errors.As(err, &se) {
		t.Fatalf("nil hook is a ServiceError: %v", err)
	}
}

func TestServiceError_ErrorAndUnwrap(t *testing.T) {
	t.Parallel()
	se := &ServiceError{Service: "db", Phase: PhaseStart, Err: io.EOF}
	if se.Error() != "start db: EOF" {
		t.Fatalf("text %q", se.Error())
	}
	if !errors.Is(se.Unwrap(), io.EOF) {
		t.Fatalf("unwrap %v", se.Unwrap())
	}
	if !errors.Is(se, io.EOF) {
		t.Fatal("errors.Is did not reach EOF")
	}
	cause := &markError{text: "bind"}
	se = &ServiceError{Service: "db", Phase: PhaseStart, Err: cause}
	var got *markError
	if !errors.As(se, &got) || got != cause {
		t.Fatalf("errors.As %v", se)
	}
	if !errors.Is(se, cause) {
		t.Fatal("errors.Is")
	}

	func() {
		defer func() {
			if recover() != nil {
				t.Fatal("nil *ServiceError panicked")
			}
		}()
		var nilErr *ServiceError
		_ = nilErr.Error()
		_ = nilErr.LogValue()
	}()
}

func TestServiceError_LogValue(t *testing.T) {
	t.Parallel()
	se := &ServiceError{Service: "db", Phase: PhaseStart, Err: io.EOF}
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	logger.Error("service did not start", "err", se)
	got := buf.String()
	for _, want := range []string{"service=db", "phase=start", "EOF"} {
		if !strings.Contains(got, want) {
			t.Fatalf("log %q missing %q", got, want)
		}
	}
}

func TestRun_StartFailure_ServiceError(t *testing.T) {
	t.Parallel()
	bind := errors.New("bind")
	b := &book{}
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(&gate{name: "cache", book: b})
	a.Add(&gate{name: "db", book: b, startErr: bind})
	a.Add(&gate{name: "worker", book: b})
	err := a.Run(context.Background())
	var se *ServiceError
	if !errors.As(err, &se) {
		t.Fatalf("got %T %v", err, err)
	}
	if se.Service != "db" || se.Phase != PhaseStart {
		t.Fatalf("service %q phase %q", se.Service, se.Phase)
	}
	if !errors.Is(err, bind) {
		t.Fatalf("cause not reachable: %v", err)
	}
	if err.Error() != "start db: "+bind.Error() {
		t.Fatalf("text %q", err.Error())
	}
	if strings.HasPrefix(err.Error(), "app:") {
		t.Fatal(err)
	}
	got := b.list()
	want := []string{"start cache", "start db", "stop cache"}
	if !slices.Equal(got, want) {
		t.Fatalf("events %#v", got)
	}
}

func TestRun_StopFailure_ServiceError(t *testing.T) {
	t.Parallel()
	stuck := errors.New("stuck")
	b := &book{}
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(&gate{name: "db", book: b, stopErr: stuck})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := a.Run(ctx)
	var se *ServiceError
	if !errors.As(err, &se) {
		t.Fatalf("got %T %v", err, err)
	}
	if se.Service != "db" || se.Phase != PhaseStop {
		t.Fatalf("service %q phase %q", se.Service, se.Phase)
	}
	if !errors.Is(err, stuck) {
		t.Fatalf("cause not reachable: %v", err)
	}
	if err.Error() != "stop db: "+stuck.Error() {
		t.Fatalf("text %q", err.Error())
	}
	if strings.HasPrefix(err.Error(), "app:") {
		t.Fatal(err)
	}
}

func TestRun_StopAbandoned_ServiceError(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	a := New(WithoutSignals(), WithLogger(quiet()), WithStopTimeout(40*time.Millisecond))
	a.Add(&hangStop{name: "db", release: release})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()
	var err error
	select {
	case err = <-errc:
	case <-time.After(2 * time.Second):
		t.Fatal("stuck stop hung shutdown")
	}
	var se *ServiceError
	if !errors.As(err, &se) {
		t.Fatalf("got %T %v", err, err)
	}
	if se.Service != "db" || se.Phase != PhaseStop {
		t.Fatalf("service %q phase %q", se.Service, se.Phase)
	}
	if !errors.Is(err, ErrStopAbandoned) {
		t.Fatalf("missing ErrStopAbandoned: %v", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("missing deadline: %v", err)
	}
	if strings.HasPrefix(err.Error(), "app:") {
		t.Fatal(err)
	}
}

type hangStop struct {
	name    string
	release <-chan struct{}
}

func (h *hangStop) Name() string { return h.name }

func (h *hangStop) Start(context.Context) error { return nil }

func (h *hangStop) Stop(context.Context) error {
	<-h.release
	return nil
}

func TestRun_StartFailureJoinedWithStopErrors(t *testing.T) {
	t.Parallel()
	bind := errors.New("bind")
	stuck := errors.New("stuck")
	b := &book{}
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(&gate{name: "db", book: b, stopErr: stuck})
	a.Add(&gate{name: "http", book: b, startErr: bind})
	err := a.Run(context.Background())
	if err == nil {
		t.Fatal("nil error")
	}
	if strings.Contains(err.Error(), "shutdown errors:") || strings.HasPrefix(err.Error(), "app:") {
		t.Fatalf("text %q", err.Error())
	}
	if !errors.Is(err, bind) || !errors.Is(err, stuck) {
		t.Fatalf("causes not reachable: %v", err)
	}
	parts, ok := err.(interface{ Unwrap() []error })
	if !ok || len(parts.Unwrap()) != 2 {
		t.Fatalf("want a join of cause and stop, got %T %v", err, err)
	}
	joined := parts.Unwrap()
	var startSE, stopSE *ServiceError
	if !errors.As(joined[0], &startSE) || startSE.Phase != PhaseStart || startSE.Service != "http" {
		t.Fatalf("start error %v", joined[0])
	}
	if !errors.Is(startSE, bind) {
		t.Fatalf("start cause %v", startSE)
	}
	if !errors.As(joined[1], &stopSE) || stopSE.Phase != PhaseStop || stopSE.Service != "db" {
		t.Fatalf("stop error %v", joined[1])
	}
	if !errors.Is(stopSE, stuck) {
		t.Fatalf("stop cause %v", stopSE)
	}
}

func TestRun_StartupAborted_WrapsContextCanceled(t *testing.T) {
	t.Parallel()
	b := &book{}
	a := New(WithoutSignals(), WithLogger(quiet()))
	db := &blockStart{name: "db", book: b, entered: make(chan struct{})}
	a.Add(db)
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- a.Run(ctx) }()
	select {
	case <-db.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("start did not begin")
	}
	cancel()
	var err error
	select {
	case err = <-errc:
	case <-time.After(2 * time.Second):
		t.Fatal("startup was not aborted")
	}
	if !errors.Is(err, ErrStartupAborted) {
		t.Fatalf("missing ErrStartupAborted: %v", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("missing context.Canceled: %v", err)
	}
	if strings.HasPrefix(err.Error(), "app:") {
		t.Fatalf("text %q", err.Error())
	}
}

func TestRun_StartupAborted_SignalNameInText(t *testing.T) {
	t.Parallel()
	b := &book{}
	a := New(WithLogger(quiet()), WithSignals(syscall.SIGTERM))
	hooks := newSigHook(a)
	a.Add(&gate{name: "db", book: b})
	blocked := &blockStart{name: "http", book: b, entered: make(chan struct{})}
	a.Add(blocked)
	errc := make(chan error, 1)
	go func() { errc <- a.Run(context.Background()) }()
	select {
	case <-blocked.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("start did not begin")
	}
	hooks.wait(t) <- syscall.SIGTERM
	var err error
	select {
	case err = <-errc:
	case <-time.After(2 * time.Second):
		t.Fatal("startup was not aborted")
	}
	if !errors.Is(err, ErrStartupAborted) {
		t.Fatalf("missing ErrStartupAborted: %v", err)
	}
	if !strings.Contains(err.Error(), syscall.SIGTERM.String()) {
		t.Fatalf("text %q, want %q", err.Error(), syscall.SIGTERM.String())
	}
	if !strings.Contains(err.Error(), "terminated") {
		t.Fatalf("text %q", err.Error())
	}
	events := b.list()
	stopped := false
	for _, ev := range events {
		if ev == "stop db" {
			stopped = true
		}
	}
	if !stopped {
		t.Fatalf("already-started service was not stopped: %#v", events)
	}
}

func TestRun_HookErrorsUnchanged(t *testing.T) {
	t.Parallel()
	hookErr := &markError{text: "hook broke"}
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.BeforeStart(func(context.Context) error { return hookErr })
	err := a.Run(context.Background())
	if !sameError(err, hookErr) {
		t.Fatalf("before-start error %T %v", err, err)
	}
	var se *ServiceError
	if errors.As(err, &se) {
		t.Fatalf("hook error wrapped: %v", err)
	}

	before := &markError{text: "before stop"}
	after := &markError{text: "after stop"}
	a = New(WithoutSignals(), WithLogger(quiet()))
	a.BeforeStop(func(context.Context) error { return before })
	a.AfterStop(func(context.Context) error { return after })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = a.Run(ctx)
	if !errors.Is(err, before) || !errors.Is(err, after) {
		t.Fatalf("stop hooks %v", err)
	}
	if errors.As(err, &se) {
		t.Fatalf("stop hook wrapped in ServiceError: %v", err)
	}
}

func TestRun_FailNotWrappedInServiceError(t *testing.T) {
	t.Parallel()
	cause := &markError{text: "worker failed"}
	box := &failBox{ready: make(chan struct{})}
	a := New(WithoutSignals(), WithLogger(quiet()))
	a.Add(box)
	errc := make(chan error, 1)
	go func() { errc <- a.Run(context.Background()) }()
	select {
	case <-box.ready:
	case <-time.After(2 * time.Second):
		t.Fatal("service did not start")
	}
	Fail(box.ctx, cause)
	var err error
	select {
	case err = <-errc:
	case <-time.After(2 * time.Second):
		t.Fatal("Fail did not stop the app")
	}
	if !sameError(err, cause) {
		t.Fatalf("got %T %v", err, err)
	}
	var se *ServiceError
	if errors.As(err, &se) {
		t.Fatalf("Fail cause wrapped: %v", err)
	}

	cause = &markError{text: "worker failed"}
	stuck := errors.New("stuck")
	box = &failBox{ready: make(chan struct{})}
	b := &book{}
	a = New(WithoutSignals(), WithLogger(quiet()))
	a.Add(&gate{name: "db", book: b, stopErr: stuck})
	a.Add(box)
	errc = make(chan error, 1)
	go func() { errc <- a.Run(context.Background()) }()
	select {
	case <-box.ready:
	case <-time.After(2 * time.Second):
		t.Fatal("service did not start")
	}
	Fail(box.ctx, cause)
	select {
	case err = <-errc:
	case <-time.After(2 * time.Second):
		t.Fatal("Fail did not stop the app")
	}
	if !errors.Is(err, cause) || !errors.Is(err, stuck) {
		t.Fatalf("join %v", err)
	}
	if causeWrapped(err, cause) {
		t.Fatalf("Fail cause wrapped in ServiceError: %v", err)
	}
}

// sameError reports that err is want itself, not a wrapper around it.
func sameError(err, want error) bool {
	return err != nil && reflect.TypeOf(err) == reflect.TypeOf(want) && errors.Is(err, want)
}

type markError struct{ text string }

func (e *markError) Error() string { return e.text }

type failBox struct {
	ctx   context.Context
	ready chan struct{}
}

func (f *failBox) Start(ctx context.Context) error {
	f.ctx = ctx
	close(f.ready)
	return nil
}

func (f *failBox) Stop(context.Context) error { return nil }

// causeWrapped reports whether a ServiceError in err has cause as its own
// error. A join may still carry other ServiceErrors beside cause.
func causeWrapped(err, cause error) bool {
	if err == nil {
		return false
	}
	if u, ok := err.(interface{ Unwrap() []error }); ok {
		for _, part := range u.Unwrap() {
			if causeWrapped(part, cause) {
				return true
			}
		}
		return false
	}
	var se *ServiceError
	return errors.As(err, &se) && errors.Is(se.Err, cause)
}

func TestRun_PanicErrorUnchanged(t *testing.T) {
	t.Parallel()
	if got := (&PanicError{Value: "boom"}).Error(); got != "panic: boom" {
		t.Fatalf("panic text %q", got)
	}

	a := New(WithoutSignals(), WithLogger(quiet()))
	a.BeforeStart(func(context.Context) error { panic("boom") })
	err := a.Run(context.Background())
	var pe *PanicError
	if !errors.As(err, &pe) || pe.Value != "boom" {
		t.Fatalf("hook panic %v", err)
	}
	if err.Error() != "service hook panicked: boom" {
		t.Fatalf("hook panic text %q", err.Error())
	}
	var se *ServiceError
	if errors.As(err, &se) {
		t.Fatalf("hook panic wrapped: %v", err)
	}

	a = New(WithoutSignals(), WithLogger(quiet()))
	a.Add(startPanic{name: "db"})
	err = a.Run(context.Background())
	if !errors.As(err, &se) || se.Phase != PhaseStart || se.Service != "db" {
		t.Fatalf("start panic service error %v", err)
	}
	if !errors.As(err, &pe) || pe.Value != "nope" {
		t.Fatalf("start panic %v", err)
	}
	if pe.Error() != "service db panicked: nope" {
		t.Fatalf("start panic text %q", pe.Error())
	}
}

type startPanic struct{ name string }

func (s startPanic) Name() string { return s.name }

func (startPanic) Start(context.Context) error { panic("nope") }

func (startPanic) Stop(context.Context) error { return nil }

func TestRun_StartDeadline_ServiceError(t *testing.T) {
	t.Parallel()
	a := New(WithoutSignals(), WithLogger(quiet()), WithStartTimeout(30*time.Millisecond))
	a.Add(blocker{})
	err := a.Run(context.Background())
	var se *ServiceError
	if !errors.As(err, &se) || se.Phase != PhaseStart || se.Service != "blocker" {
		t.Fatalf("%v", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if strings.HasPrefix(err.Error(), "app:") {
		t.Fatal(err)
	}
}
