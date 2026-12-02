package supervisor

// Kind is what happened to the supervised core. The zero value is not an event.
type Kind int

const (
	// Started: the launch client is connected and its session is open.
	Started Kind = iota + 1
	// Stopped: the connected client exited, or closed its stdout, on its own.
	Stopped
	// Restarting: the supervisor is waiting Delay before attempt Attempt of Max.
	Restarting
	// Recovered: a replacement client is connected and the chat was re-opened.
	Recovered
	// GaveUp: no further spawn. Permanent reports whether retrying could have helped.
	GaveUp
)

// String names the kind for a log line or a test failure.
func (k Kind) String() string {
	switch k {
	case Started:
		return "started"
	case Stopped:
		return "stopped"
	case Restarting:
		return "restarting"
	case Recovered:
		return "recovered"
	case GaveUp:
		return "gave-up"
	}
	return "unknown"
}
