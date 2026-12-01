package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

func runHooks(ctx context.Context, hooks []Hook, timeout time.Duration, keepGoing bool, logger *slog.Logger) error {
	var errs []error
	for _, h := range hooks {
		hctx, cancel := hookContext(ctx, timeout)
		err := Recover("hook", func() error { return h(hctx) })
		cancel()
		if err == nil {
			continue
		}
		logPanic(logger, err)
		if !keepGoing {
			return err
		}
		logger.Error("hook failed", "err", err)
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func hookContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, timeout)
}

func startOne(ctx context.Context, svc Service, timeout, stopTimeout time.Duration, logger *slog.Logger) error {
	name := serviceName(svc)
	if timeout <= 0 {
		return wrapStart(name, logger, Recover(name, func() error { return svc.Start(ctx) }))
	}
	// Canceled when Start returns, which releases the timer. The deadline
	// bounds Start. Work that continues afterwards must not use this context;
	// RunFunc detaches from it. See Service.
	sctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	errc := make(chan error, 1)
	go func() {
		errc <- Recover(name, func() error { return svc.Start(sctx) })
	}()
	ready, err := takeStart(sctx, errc)
	if ready {
		return wrapStart(name, logger, err)
	}
	// Start is still in flight. Run returns the timeout now; if that call
	// later succeeds, Stop is the only thing that will release what it opened.
	go stopIfLateStartSucceeds(ctx, svc, stopTimeout, logger, errc)
	return fmt.Errorf("start %s: %w", name, err)
}

// takeStart reports Start's result when it is ready before ctx ends.
// ready is false when the deadline won and the result is still outstanding;
// err is then ctx.Err().
func takeStart(ctx context.Context, errc <-chan error) (ready bool, err error) {
	select {
	case err = <-errc:
		return true, err
	case <-ctx.Done():
		select {
		case err = <-errc:
			return true, err
		default:
			return false, ctx.Err()
		}
	}
}

// stopIfLateStartSucceeds waits out a Start that missed its deadline.
// A nil error means the service is running, so Stop releases what it opened.
// Any other error means Start failed on its own and Stop must not run.
func stopIfLateStartSucceeds(ctx context.Context, svc Service, stopTimeout time.Duration, logger *slog.Logger, errc <-chan error) {
	name := serviceName(svc)
	err := <-errc
	if err != nil {
		logPanic(logger, err)
		logger.Warn("start finished after timeout", "service", name, "err", err)
		return
	}
	logger.Error("start succeeded after timeout; stopping", "service", name)
	if stopErr := stopOne(ctx, svc, stopTimeout, logger); stopErr != nil {
		logger.Error("stop after timed-out start failed", "service", name, "err", stopErr)
	}
}

func wrapStart(name string, logger *slog.Logger, err error) error {
	if err == nil {
		return nil
	}
	logPanic(logger, err)
	return fmt.Errorf("start %s: %w", name, err)
}

// ErrStopAbandoned is returned when a service is still running after its stop
// deadline and the extra wait that follows. Run has continued with the next
// service. The error also wraps the deadline's context error, so
// errors.Is(err, context.DeadlineExceeded) still holds when a timeout was set.
var ErrStopAbandoned = errors.New("still running after stop grace")

// stopGraceKey carries the extra wait that follows a stop deadline.
// RunFunc reads it so its function is bounded by the same duration stopOne
// waits. A missing value falls back to the deadline on the context.
type stopGraceKey struct{}

// stopOne stops svc.
//
// The context passed to Stop carries the caller's values and this service's
// own deadline. A Stop that is still running when the deadline passes is a
// timeout: the error is reported, and the next service is not stopped yet.
// Stop is given the same duration again. A call that returns during that
// extra wait still holds reverse order, including whatever error it returns.
// A call that is still running when the extra wait ends is abandoned and
// logged. Waiting forever would let one stuck Stop hang shutdown. RunFunc
// applies that same extra wait to its function, because Stop returning at
// the deadline would otherwise leave the function running.
func stopOne(ctx context.Context, svc Service, fallback time.Duration, logger *slog.Logger) error {
	name := serviceName(svc)
	timeout := fallback
	if st, ok := svc.(StopTimeouter); ok {
		if d := st.StopTimeout(); d > 0 {
			timeout = d
		}
	}
	// WithoutCancel keeps the caller's values and drops the cancellation that
	// triggered shutdown, so this service's own deadline is the only one.
	base := context.WithoutCancel(ctx)
	sctx, cancel := hookContext(base, timeout)
	defer cancel()
	sctx = context.WithValue(sctx, stopGraceKey{}, timeout)
	errc := make(chan error, 1)
	go func() {
		errc <- Recover(name, func() error { return svc.Stop(sctx) })
	}()
	select {
	case err := <-errc:
		return finishStop(name, logger, err)
	case <-sctx.Done():
		// Prefer a result that is already in hand. A Stop that returns as the
		// deadline fires must not be charged the extra wait.
		select {
		case err := <-errc:
			return finishStop(name, logger, err)
		default:
			return waitStopGrace(name, timeout, sctx.Err(), errc, logger)
		}
	}
}

func finishStop(name string, logger *slog.Logger, err error) error {
	if err == nil {
		logger.Info("stopped", "service", name)
		return nil
	}
	logPanic(logger, err)
	return fmt.Errorf("stop %s: %w", name, err)
}

// waitStopGrace holds off the next service until Stop returns or the extra
// wait ends. timeoutErr is the deadline error already observed.
func waitStopGrace(name string, timeout time.Duration, timeoutErr error, errc <-chan error, logger *slog.Logger) error {
	logger.Warn("stop timed out; waiting before the next service",
		"service", name, "timeout", timeout.String(), "grace", timeout.String())
	err, finished := waitPastDeadline(timeout, errc)
	if !finished {
		logger.Error("stop abandoned; still running after grace",
			"service", name, "grace", timeout.String())
		return fmt.Errorf("stop %s: %w: %w", name, ErrStopAbandoned, timeoutErr)
	}
	return lateStopResult(name, timeoutErr, err, logger)
}

func lateStopResult(name string, timeoutErr, stopErr error, logger *slog.Logger) error {
	if errors.Is(stopErr, ErrStopAbandoned) {
		logger.Error("stop abandoned; still running after grace",
			"service", name, "err", stopErr)
		return fmt.Errorf("stop %s: %w", name, stopErr)
	}
	logPanic(logger, stopErr)
	if stopErr != nil {
		logger.Warn("stop finished after timeout", "service", name, "err", stopErr)
	} else {
		logger.Warn("stop finished after timeout", "service", name)
	}
	// A result that is only the deadline does not add a second copy of it.
	// Any other error from Stop is kept alongside the timeout.
	if stopErr == nil || errors.Is(timeoutErr, stopErr) {
		return fmt.Errorf("stop %s: %w", name, timeoutErr)
	}
	return fmt.Errorf("stop %s: %w: %w", name, timeoutErr, stopErr)
}

// stopGraceOf is the extra wait after ctx's deadline.
// The app sets it to the service's stop timeout. Without that value, the
// grace is the timeout still remaining on ctx, which is the full deadline
// when read at the start of Stop.
func stopGraceOf(ctx context.Context) time.Duration {
	if ctx != nil {
		if d, ok := ctx.Value(stopGraceKey{}).(time.Duration); ok {
			if d < 0 {
				return 0
			}
			return d
		}
	}
	return contextTimeout(ctx)
}

func contextTimeout(ctx context.Context) time.Duration {
	if ctx == nil {
		return 0
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return 0
	}
	remain := time.Until(deadline)
	if remain < 0 {
		return 0
	}
	return remain
}

// waitPastDeadline waits up to grace for ready. A non-positive grace does not
// wait. A value that arrives as the timer fires counts as finished.
func waitPastDeadline[T any](grace time.Duration, ready <-chan T) (v T, finished bool) {
	if grace <= 0 {
		select {
		case v = <-ready:
			return v, true
		default:
			return v, false
		}
	}
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case v = <-ready:
		return v, true
	case <-timer.C:
		select {
		case v = <-ready:
			return v, true
		default:
			return v, false
		}
	}
}

func watchSignals(ctx context.Context, sigs []os.Signal, notify func(chan<- os.Signal, ...os.Signal), stop func(chan<- os.Signal), exit func(int), logger *slog.Logger) <-chan os.Signal {
	ch := make(chan os.Signal, 2)
	notify(ch, sigs...)
	first := make(chan os.Signal, 1)
	go func() {
		defer stop(ch)
		seen := 0
		for {
			select {
			case <-ctx.Done():
				return
			case sig, ok := <-ch:
				if !ok {
					return
				}
				seen++
				if seen == 1 {
					select {
					case first <- sig:
					case <-ctx.Done():
						return
					}
					continue
				}
				logger.Error("second signal, forcing exit", "signal", sig.String())
				exit(1)
				return
			}
		}
	}()
	return first
}

func waitForShutdown(failCh <-chan error, w *shutdownWatch, logger *slog.Logger) error {
	if err := takeErr(failCh); err != nil {
		logger.Info("shutdown requested", "reason", "failure")
		return err
	}
	select {
	case err := <-failCh:
		logger.Info("shutdown requested", "reason", "failure")
		return err
	case <-w.notify:
		if err := takeErr(failCh); err != nil {
			logger.Info("shutdown requested", "reason", "failure")
			return err
		}
		if sig := w.signal(); sig != nil {
			logger.Info("shutdown requested", "signal", sig.String())
			return nil
		}
		logger.Info("shutdown requested", "reason", "context canceled")
		return nil
	}
}

// shutdownWatch is the single reader of the Run context and the first OS
// signal for one Run. It is installed before startup so a signal cannot fall
// through to the process default while Start is still blocked. After the
// first request it keeps watching the other source so a later cancel or
// signal can cut a drain delay short.
type shutdownWatch struct {
	ctx     context.Context
	signals <-chan os.Signal

	notify   chan struct{} // closed on the first cancel or signal
	escalate chan struct{} // closed when the other source fires afterwards
	done     chan struct{} // closed when Run returns

	mu        sync.Mutex
	got       bool
	sig       os.Signal
	byCancel  bool
	escSig    os.Signal
	escCancel bool
}

func newShutdownWatch(ctx context.Context, signals <-chan os.Signal) *shutdownWatch {
	w := &shutdownWatch{
		ctx:      ctx,
		signals:  signals,
		notify:   make(chan struct{}),
		escalate: make(chan struct{}),
		done:     make(chan struct{}),
	}
	go w.loop()
	return w
}

func beginWatch(ctx context.Context, cfg snapshot, logger *slog.Logger) (*shutdownWatch, func()) {
	watchCtx, watchCancel := context.WithCancel(context.Background())
	var first <-chan os.Signal
	if len(cfg.signals) > 0 {
		first = watchSignals(watchCtx, cfg.signals, cfg.notify, cfg.stopNotify, cfg.exit, logger)
	}
	w := newShutdownWatch(ctx, first)
	return w, func() {
		w.stop()
		watchCancel()
	}
}

func (w *shutdownWatch) loop() {
	select {
	case <-w.done:
		return
	case <-w.ctx.Done():
		w.recordCancel()
		close(w.notify)
		w.waitForSignal()
	case sig := <-w.signals:
		w.recordSignal(sig)
		close(w.notify)
		w.waitForCancel()
	}
}

// waitForSignal notes a signal that arrives after the Run context already
// requested shutdown. A nil signal channel means signals are disabled.
func (w *shutdownWatch) waitForSignal() {
	if w.signals == nil {
		<-w.done
		return
	}
	select {
	case <-w.done:
	case sig := <-w.signals:
		w.mu.Lock()
		w.escSig = sig
		w.mu.Unlock()
		close(w.escalate)
	}
}

// waitForCancel notes cancellation of the Run context after a signal already
// requested shutdown.
func (w *shutdownWatch) waitForCancel() {
	select {
	case <-w.done:
	case <-w.ctx.Done():
		w.mu.Lock()
		w.escCancel = true
		w.mu.Unlock()
		close(w.escalate)
	}
}

// waitDrain waits for d, or returns early when shutdown is escalated.
// The request that already started shutdown does not end the wait. When
// nothing has been requested yet, which is a shutdown caused by a service
// failure, the first cancel or signal does.
// A true early result says which one arrived.
func (w *shutdownWatch) waitDrain(d time.Duration) (sig os.Signal, byCancel bool, early bool) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	already := w.fired()
	ch := w.notify
	if already {
		ch = w.escalate
	}
	select {
	case <-timer.C:
		return nil, false, false
	case <-w.done:
		return nil, false, false
	case <-ch:
		if already {
			return w.escalation()
		}
		if sig = w.signal(); sig != nil {
			return sig, false, true
		}
		return nil, true, true
	}
}

func (w *shutdownWatch) escalation() (os.Signal, bool, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.escCancel {
		return nil, true, true
	}
	return w.escSig, false, true
}

func (w *shutdownWatch) recordCancel() {
	w.mu.Lock()
	w.got = true
	w.byCancel = true
	w.mu.Unlock()
}

func (w *shutdownWatch) recordSignal(sig os.Signal) {
	w.mu.Lock()
	w.got = true
	w.sig = sig
	w.mu.Unlock()
}

func (w *shutdownWatch) stop() { close(w.done) }

func (w *shutdownWatch) fired() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.got
}

// signal returns the signal that requested shutdown, or nil when the Run
// context was canceled or nothing has requested shutdown yet.
func (w *shutdownWatch) signal() os.Signal {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.got || w.byCancel {
		return nil
	}
	return w.sig
}

func (w *shutdownWatch) abortError() error {
	if sig := w.signal(); sig != nil {
		return fmt.Errorf("%w: signal %s", ErrStartupAborted, sig)
	}
	return fmt.Errorf("%w: context canceled", ErrStartupAborted)
}

// interruptible runs fn with a child of parent.
//
// The child is canceled when the Run context is canceled or a signal arrives
// while fn is in progress, including when that has already happened. A nil
// error leaves the child open until parent is canceled, so a service can keep
// the context Start passed it. aborted is true when fn returned a context
// error because of that cancellation: startup stops, and services that
// already started are stopped.
func (w *shutdownWatch) interruptible(parent context.Context, fn func(context.Context) error) (aborted bool, err error) {
	ctx, cancel := context.WithCancel(parent)
	keep := false
	defer func() {
		if keep {
			// Parent cancellation still ends the child. Until then the
			// service owns this context.
			context.AfterFunc(parent, cancel)
			return
		}
		cancel()
	}()

	done := make(chan struct{})
	defer close(done)
	// stopped wins the race between "fn succeeded, keep the context" and
	// "a shutdown arrived, cancel it".
	var stopped atomic.Bool
	if w.fired() {
		stopped.Store(true)
		cancel()
	} else {
		go func() {
			select {
			case <-done:
			case <-w.notify:
				if stopped.CompareAndSwap(false, true) {
					cancel()
				}
			}
		}()
	}

	err = fn(ctx)
	if err != nil {
		aborted = w.fired() && isContextErr(err)
		return aborted, err
	}
	if ctx.Err() == nil && !w.fired() && stopped.CompareAndSwap(false, true) {
		if ctx.Err() == nil && !w.fired() {
			keep = true
		}
	}
	return false, nil
}

func isContextErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func takeErr(ch <-chan error) error {
	select {
	case err := <-ch:
		return err
	default:
		return nil
	}
}

func reversed[T any](in []T) []T {
	out := slices.Clone(in)
	slices.Reverse(out)
	return out
}

// Main is the body of main. It builds an App with opts, calls fn, and exits
// the process. A nil error exits 0. Any error is logged and exits 1.
// fn should register services and call Run.
func Main(fn func(context.Context, *App) error, opts ...Option) {
	os.Exit(exitCode(fn, opts...))
}

func exitCode(fn func(context.Context, *App) error, opts ...Option) int {
	if fn == nil {
		slog.Error("nil function passed to app.Main")
		return 1
	}
	a := New(opts...)
	if err := fn(context.Background(), a); err != nil {
		a.loggerOrDefault().Error("exiting", "err", err)
		return 1
	}
	return 0
}

func (a *App) loggerOrDefault() *slog.Logger {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.logger == nil {
		return slog.Default()
	}
	return a.logger
}
