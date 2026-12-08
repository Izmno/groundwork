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

const defaultStopTimeout = 15 * time.Second

// ErrNilContext is returned when Run is called with a nil context.
var ErrNilContext = errors.New("app: nil context")

// ErrRunning is returned when Run is called again before the previous call
// returns. A later Run, after the previous one has finished, is allowed.
var ErrRunning = errors.New("app: run is already in progress")

// ErrStartupAborted is returned when a signal or a canceled Run context
// interrupts a Start or a startup hook before the app reaches StateRunning.
// Services that had already started are stopped first.
//
// A signal or a canceled context after the app is running is a clean
// shutdown. Run returns nil in that case, unless Stop itself fails.
var ErrStartupAborted = errors.New("app: startup aborted")

// App is a process made of services and hooks.
// Register everything before Run. Add during Run does not affect that Run.
// Methods are safe to call from more than one goroutine; Run itself must not
// overlap another Run on the same App.
type App struct {
	mu           sync.Mutex
	logger       *slog.Logger
	startTimeout time.Duration
	stopTimeout  time.Duration
	drainDelay   time.Duration
	signals      []os.Signal
	services     []Service
	beforeStart  []Hook
	afterStart   []Hook
	beforeStop   []Hook
	afterStop    []Hook

	state   atomic.Int32
	running atomic.Bool

	// Seams replaced by tests in this package. Nil uses the real functions.
	notify     func(chan<- os.Signal, ...os.Signal)
	stopNotify func(chan<- os.Signal)
	exit       func(int)
}

// New returns an app that logs to slog.Default, stops services within 15
// seconds, and shuts down on SIGINT or SIGTERM.
func New(opts ...Option) *App {
	a := &App{
		logger:      slog.Default(),
		stopTimeout: defaultStopTimeout,
		signals:     defaultSignals(),
	}
	a.state.Store(int32(StateCreated))
	for _, opt := range opts {
		if opt != nil {
			opt(a)
		}
	}
	if a.logger == nil {
		a.logger = slog.Default()
	}
	return a
}

// Add registers svc. Nil is rejected when Run starts, not here, so a caller
// that builds a list can still see the mistake as a returned error.
func (a *App) Add(svc Service) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.services = append(a.services, svc)
}

// BeforeStart registers a hook that runs before any service starts.
func (a *App) BeforeStart(h Hook) { a.addHook(&a.beforeStart, h) }

// AfterStart registers a hook that runs after every service has started and
// before the app reports StateRunning.
func (a *App) AfterStart(h Hook) { a.addHook(&a.afterStart, h) }

// BeforeStop registers a hook that runs after the drain delay and before
// services stop. Stop hooks run in reverse registration order.
func (a *App) BeforeStop(h Hook) { a.addHook(&a.beforeStop, h) }

// AfterStop registers a hook that runs after every started service has been
// stopped. Stop hooks run in reverse registration order.
func (a *App) AfterStop(h Hook) { a.addHook(&a.afterStop, h) }

func (a *App) addHook(dst *[]Hook, h Hook) {
	a.mu.Lock()
	defer a.mu.Unlock()
	*dst = append(*dst, h)
}

// State returns the current lifecycle phase. It is safe to call from a
// readiness probe.
func (a *App) State() State { return State(a.state.Load()) }

func (a *App) setState(s State) { a.state.Store(int32(s)) }

// Run starts services and blocks until shutdown completes.
//
// Shutdown begins when ctx is canceled, a configured signal arrives, or a
// service fails. Signals are watched from the start of Run. A signal or a
// canceled ctx during startup cancels the in-flight Start or hook, stops
// services that already started, and returns ErrStartupAborted. After the
// app is running, the same events are a clean shutdown.
//
// The context passed to Stop keeps the values from ctx and is not canceled
// when ctx is; each service has its own deadline. A Stop still running at
// that deadline is a timeout. Run waits the same duration again before the
// next service stops, then abandons the call if it has not returned.
// A second signal exits the process with status 1.
//
// WithDrainDelay pauses in StateDraining before services stop. Canceling ctx,
// or a signal, during that pause ends it and stopping continues. The cancel
// or signal that started the shutdown does not shorten the pause.
//
// A clean shutdown returns nil. A service failure is returned as-is when
// every Stop call succeeds, so errors.Is can see it. Stop errors are joined
// onto that failure, and so is ErrStartupAborted.
func (a *App) Run(ctx context.Context) (err error) {
	if ctx == nil {
		return ErrNilContext
	}
	if !a.running.CompareAndSwap(false, true) {
		return ErrRunning
	}
	defer a.running.Store(false)
	return a.run(ctx)
}

type snapshot struct {
	logger       *slog.Logger
	startTimeout time.Duration
	stopTimeout  time.Duration
	drainDelay   time.Duration
	signals      []os.Signal
	services     []Service
	beforeStart  []Hook
	afterStart   []Hook
	beforeStop   []Hook
	afterStop    []Hook
	notify       func(chan<- os.Signal, ...os.Signal)
	stopNotify   func(chan<- os.Signal)
	exit         func(int)
}

func (a *App) snapshot() snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	notify := a.notify
	if notify == nil {
		notify = realNotify
	}
	stop := a.stopNotify
	if stop == nil {
		stop = realStop
	}
	exit := a.exit
	if exit == nil {
		exit = realExit
	}
	logger := a.logger
	if logger == nil {
		logger = slog.Default()
	}
	return snapshot{
		logger:       logger,
		startTimeout: a.startTimeout,
		stopTimeout:  a.stopTimeout,
		drainDelay:   a.drainDelay,
		signals:      slices.Clone(a.signals),
		services:     slices.Clone(a.services),
		beforeStart:  slices.Clone(a.beforeStart),
		afterStart:   slices.Clone(a.afterStart),
		beforeStop:   slices.Clone(a.beforeStop),
		afterStop:    slices.Clone(a.afterStop),
		notify:       notify,
		stopNotify:   stop,
		exit:         exit,
	}
}

func (s snapshot) validate() error {
	for i, svc := range s.services {
		if svc == nil {
			return fmt.Errorf("app: nil service at index %d", i)
		}
	}
	for _, list := range [][]Hook{s.beforeStart, s.afterStart, s.beforeStop, s.afterStop} {
		for _, h := range list {
			if h == nil {
				return errors.New("app: nil hook")
			}
		}
	}
	return nil
}

func (a *App) run(ctx context.Context) error {
	cfg := a.snapshot()
	if err := cfg.validate(); err != nil {
		return err
	}
	logger := cfg.logger
	failCh := make(chan error, 1)
	var once sync.Once
	fail := func(err error) {
		if err == nil {
			return
		}
		once.Do(func() {
			logFailure(logger, err)
			failCh <- err
		})
	}
	// WithoutCancel keeps the caller's values but not its cancellation. A
	// service that has started keeps this context through the drain; Run
	// cancels it when Stop begins. An in-flight Start or hook gets a child
	// that is also canceled when ctx is canceled or a signal arrives, so a
	// blocked startup can return.
	svcCtx, svcCancel := context.WithCancel(withRuntime(context.WithoutCancel(ctx), &runtimeState{
		fail:   fail,
		logger: logger,
	}))
	defer svcCancel()

	// Install the handler before any hook or service runs. A signal during
	// Start would otherwise use the process default and exit without Stop.
	w, stopWatch := beginWatch(ctx, cfg, logger)
	defer stopWatch()

	a.setState(StateStarting)
	aborted, err := w.interruptible(svcCtx, func(ctx context.Context) error {
		return runHooks(ctx, cfg.beforeStart, cfg.startTimeout, false, logger)
	})
	if err != nil {
		if aborted {
			logStartupAbort(logger, w, err)
			a.setState(StateStopped)
			return w.abortError()
		}
		logger.Error("startup hook failed", "err", err)
		a.setState(StateStopped)
		return err
	}

	started, cause := a.startAll(svcCtx, cfg, failCh, w)
	reachedRunning := cause == nil
	if reachedRunning {
		a.setState(StateRunning)
		logger.Info("running", "services", len(started))
		if err := waitForShutdown(failCh, w, logger); err != nil {
			cause = err
		}
	}
	stopErr := a.stopAll(ctx, svcCancel, started, cfg, reachedRunning, w)
	a.setState(StateStopped)
	// A worker may report the first failure only after shutdown has started.
	// RunFunc reports before Stop returns, so collect it before leaving Run.
	if late := takeErr(failCh); late != nil {
		if cause == nil {
			cause = late
		} else {
			cause = errors.Join(cause, late)
		}
	}
	return joinErr(cause, stopErr)
}

func logStartupAbort(logger *slog.Logger, w *shutdownWatch, err error) {
	if sig := w.signal(); sig != nil {
		logger.Info("shutdown requested", "signal", sig.String(), "phase", "startup", "err", err)
		return
	}
	logger.Info("shutdown requested", "reason", "context canceled", "phase", "startup", "err", err)
}

func (a *App) startAll(ctx context.Context, cfg snapshot, failCh <-chan error, w *shutdownWatch) ([]Service, error) {
	var started []Service
	for _, svc := range cfg.services {
		name := serviceName(svc)
		cfg.logger.Info("starting", "service", name)
		aborted, err := w.interruptible(ctx, func(ctx context.Context) error {
			return startOne(ctx, svc, cfg.startTimeout, cfg.stopTimeout, cfg.logger)
		})
		if err != nil {
			if aborted {
				logStartupAbort(cfg.logger, w, err)
				return started, w.abortError()
			}
			cfg.logger.Error("start failed", "service", name, "err", err)
			return started, err
		}
		started = append(started, svc)
		cfg.logger.Info("started", "service", name)
		if err := takeErr(failCh); err != nil {
			return started, err
		}
	}
	aborted, err := w.interruptible(ctx, func(ctx context.Context) error {
		return runHooks(ctx, cfg.afterStart, cfg.startTimeout, false, cfg.logger)
	})
	if err != nil {
		if aborted {
			logStartupAbort(cfg.logger, w, err)
			return started, w.abortError()
		}
		cfg.logger.Error("startup hook failed", "err", err)
		return started, err
	}
	if err := takeErr(failCh); err != nil {
		return started, err
	}
	return started, nil
}

func (a *App) stopAll(ctx context.Context, cancelServices context.CancelFunc, started []Service, cfg snapshot, reachedRunning bool, w *shutdownWatch) error {
	a.setState(StateDraining)
	if reachedRunning && cfg.drainDelay > 0 {
		cfg.logger.Info("draining", "delay", cfg.drainDelay.String())
		if sig, byCancel, early := w.waitDrain(cfg.drainDelay); early {
			logDrainInterrupt(cfg.logger, sig, byCancel)
		}
	}
	// Services keep running through the drain. Cancel their start context
	// only once Stop is about to run.
	cancelServices()
	a.setState(StateStopping)
	return a.stopStarted(ctx, context.WithoutCancel(ctx), started, cfg)
}

func logDrainInterrupt(logger *slog.Logger, sig os.Signal, byCancel bool) {
	switch {
	case sig != nil:
		logger.Info("drain interrupted", "signal", sig.String())
	case byCancel:
		logger.Info("drain interrupted", "reason", "context canceled")
	default:
		logger.Info("drain interrupted")
	}
}

func (a *App) stopStarted(ctx, base context.Context, started []Service, cfg snapshot) error {
	var errs []error
	if err := runHooks(base, reversed(cfg.beforeStop), cfg.stopTimeout, true, cfg.logger); err != nil {
		errs = append(errs, err)
	}
	for i := len(started) - 1; i >= 0; i-- {
		name := serviceName(started[i])
		cfg.logger.Info("stopping", "service", name)
		if err := stopOne(ctx, started[i], cfg.stopTimeout, cfg.logger); err != nil {
			cfg.logger.Error("stop failed", "service", name, "err", err)
			errs = append(errs, err)
		}
	}
	if err := runHooks(base, reversed(cfg.afterStop), cfg.stopTimeout, true, cfg.logger); err != nil {
		errs = append(errs, err)
	}
	cfg.logger.Info("stopped")
	return errors.Join(errs...)
}
