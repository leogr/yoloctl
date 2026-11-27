package session

import "fmt"

// boxProcess is a process as the bridge sees it inside the box.
type boxProcess struct {
	PID   int    `json:"pid"`
	Start uint64 `json:"start"`
}

// ownerReport records each read separately. Values: ok, mismatch, refused
// (permission denied), absent, ambiguous, gone, timeout, error, unavailable.
type ownerReport struct {
	Run, Bridge, Helper, Caller, NetNS, Table, Files, Listen string
	Client, Accepted                                         string
	Start                                                    string // box and VM start times: match or differ
	Levels                                                   int    // NSpid levels of the helper
	caller                                                   procEntry
	bridge                                                   procEntry
}

type procEntry struct {
	pid   int
	ppid  int
	tick  uint64
	nspid []int
}

// line is the holder's log line for one checked request: each read's
// outcome, never the URL.
func (r ownerReport) line(port int) string {
	v := func(s string) string {
		if s == "" {
			return "-"
		}
		return s
	}
	return fmt.Sprintf("browser callback check: port=%d run=%s bridge=%s helper=%s caller=%s netns=%s table=%s files=%s listen=%s client=%s accepted=%s start=%s nspid_levels=%d",
		port, v(r.Run), v(r.Bridge), v(r.Helper), v(r.Caller), v(r.NetNS), v(r.Table), v(r.Files), v(r.Listen), v(r.Client), v(r.Accepted), v(r.Start), r.Levels)
}
