package app

import (
	"errors"
	"log/slog"
)

var (
	// ErrNilContext is returned when Run is called with a nil context.
	ErrNilContext = errors.New("nil context")

	// ErrRunning is returned when Run is called again before the previous call
	// returns. A later Run, after the previous one has finished, is allowed.
	ErrRunning = errors.New("already running")

	// ErrStartupAborted is returned when a signal or a canceled Run context
	// interrupts a Start or a startup hook before the app reaches StateRunning.
	// Services that had already started are stopped first.
	//
	// A signal abort's text includes that signal's name. When the Run context
	// itself ended, the error also wraps that context's error, so errors.Is
	// reports context.Canceled when the context was canceled.
	//
	// A signal or a canceled context after the app is running is a clean
	// shutdown. Run returns nil in that case, unless Stop itself fails.
	ErrStartupAborted = errors.New("startup aborted")

	// ErrStopAbandoned is returned when Stop is still running after its deadline
	// and the extra wait of WithStopTimeout. Run has continued with the next
	// service. The error also wraps the deadline's context error, so
	// errors.Is(err, context.DeadlineExceeded) still holds when a timeout was set.
	ErrStopAbandoned = errors.New("stop abandoned")
)

// Phase is the lifecycle step in which a service failed.
type Phase string

const (
	// PhaseStart is a failure of Start.
	PhaseStart Phase = "start"
	// PhaseStop is a failure of Stop.
	PhaseStop Phase = "stop"
)

// ServiceError reports that a service's Start or Stop failed.
//
// Error returns "<phase> <service>: <cause>". Unwrap returns Err, so
// errors.Is and errors.As reach the cause. LogValue logs Service, Phase, and
// Err as a slog group, so slog output carries them as attributes named
// service, phase, and err.
//
// A caller branches on the phase:
//
//	err := a.Run(ctx)
//	var se *app.ServiceError
//	switch {
//	case err == nil:
//	case errors.Is(err, app.ErrStartupAborted):
//		// interrupted while starting
//	case errors.As(err, &se) && se.Phase == app.PhaseStart:
//		logger.Error("service did not start", "err", se)
//	default:
//		logger.Error("run failed", "err", err)
//	}
type ServiceError struct {
	// Service is the service name.
	Service string
	// Phase is the lifecycle step that failed.
	Phase Phase
	// Err is the cause. errors.Is and errors.As reach it through Unwrap.
	Err error
}

// Error returns "<phase> <service>: <cause>".
// A nil *ServiceError does not panic.
func (e *ServiceError) Error() string {
	if e == nil {
		return ""
	}
	cause := "<nil>"
	if e.Err != nil {
		cause = e.Err.Error()
	}
	return string(e.Phase) + " " + e.Service + ": " + cause
}

// Unwrap returns Err, so errors.Is and errors.As reach the cause.
func (e *ServiceError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// LogValue returns a slog group with attributes service, phase, and err.
// A nil *ServiceError does not panic.
func (e *ServiceError) LogValue() slog.Value {
	if e == nil {
		return slog.GroupValue()
	}
	return slog.GroupValue(
		slog.String("service", e.Service),
		slog.Any("phase", e.Phase),
		slog.Any("err", e.Err),
	)
}

// serviceErr wraps a Start or Stop failure with the service name and phase.
// A nil err is not a failure.
func serviceErr(phase Phase, name string, err error) error {
	if err == nil {
		return nil
	}
	return &ServiceError{Service: name, Phase: phase, Err: err}
}
