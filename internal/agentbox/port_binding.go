package agentbox

import (
	"fmt"
	"slices"
)

// PortBindingError is a declared port that no forward can serve: every box
// port is TCP on 127.0.0.1.
type PortBindingError struct{ Index int }

func (e *PortBindingError) Error() string {
	return fmt.Sprintf("ports[%d]: a box port is always TCP on 127.0.0.1; remove protocol and host_ip from this entry", e.Index)
}

// CheckPortBindings refuses a new port with another protocol or address. A
// port the saved declaration already has stays, so an older box remains
// editable. saved is nil for a new box.
func CheckPortBindings(saved, next *Config) error {
	for i, p := range next.Ports {
		if p.ResolvedProtocol() == DefaultPortProtocol && p.ResolvedHostIP() == DefaultPortHostIP ||
			saved != nil && slices.Contains(saved.Ports, p) {
			continue
		}
		return &PortBindingError{Index: i}
	}
	return nil
}
