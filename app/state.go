package app

// State is the lifecycle phase exposed by App.State.
// Future readiness probes can treat anything other than StateRunning as
// not ready, and StateDraining as still serving while new work is refused.
type State int32

const (
	// StateCreated means New returned and Run has not been called.
	StateCreated State = iota
	// StateStarting means hooks and services are starting.
	StateStarting
	// StateRunning means every service started and the app is waiting.
	StateRunning
	// StateDraining means shutdown has begun and services are still running.
	// The drain delay, when configured, elapses in this state.
	StateDraining
	// StateStopping means services are being stopped.
	StateStopping
	// StateStopped means Run has finished.
	StateStopped
)

// String returns the state name used in logs.
func (s State) String() string {
	switch s {
	case StateCreated:
		return "created"
	case StateStarting:
		return "starting"
	case StateRunning:
		return "running"
	case StateDraining:
		return "draining"
	case StateStopping:
		return "stopping"
	case StateStopped:
		return "stopped"
	default:
		return "unknown"
	}
}
