package session

import "strings"

// RunIdentity names the box container run a holder serves, as the session
// starter's container inspect reported it: the container ID and its task's
// VM-visible PID and start time. The browser reply check reads only that
// run's processes, and only after a person chose to receive a reply; a zero
// value leaves the check unavailable.
type RunIdentity struct {
	ContainerID string `yaml:"container_id,omitempty"`
	PID         int    `yaml:"pid,omitempty"`
	StartedAt   string `yaml:"started_at,omitempty"`
	// Tick is the task's start number in the VM's /proc, read once by the
	// holder when it starts; the check compares it exactly, never a clock.
	Tick uint64 `yaml:"tick,omitempty"`
}

// Valid reports whether the starter's fields are present and well formed.
func (r RunIdentity) Valid() bool {
	if len(r.ContainerID) != 64 || strings.Trim(r.ContainerID, "0123456789abcdef") != "" || r.PID < 2 ||
		len(r.StartedAt) == 0 || len(r.StartedAt) > 64 {
		return false
	}
	for _, c := range r.StartedAt {
		if c <= ' ' || c > '~' {
			return false
		}
	}
	return true
}
