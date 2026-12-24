package recipe

import "time"

// NewSessionForeground identifies the foreground, including the root's working
// directory where an adapter routes delivery using both values.
type NewSessionForeground struct {
	ID        string
	Directory string
}

// NewSessionConsumer is an AIRC registration, read from the named client.
type NewSessionConsumer struct {
	Kind  string
	PID   int
	Since time.Time
	Wake  string
}

func (c NewSessionConsumer) valid() bool {
	return (c.Kind == "subscribe" || c.Kind == "wait") && c.PID > 0 && !c.Since.IsZero()
}

// NewSessionBinding is an adapter's acknowledgment of its own live registration.
// The adapter checks process identity before reporting a PID.
type NewSessionBinding struct {
	Foreground NewSessionForeground
	PID        int
	Since      time.Time
}

// NewSessionEvidence is a read of one exact holder and its enrolled AIRC client.
type NewSessionEvidence struct {
	Foreground NewSessionForeground
	// ForegroundState is set by the adapter that can show an editable
	// composer during work or a decision. Others use their screen.
	ForegroundState string
	Binding         NewSessionBinding
	Consumer        NewSessionConsumer
	Connected       bool
	Stopped         bool
	StatusRead      bool
	Enrollment      string
	Wake            string // Default from the target's saved role.
	Kind            string
	ReadAt          time.Time
	ForegroundAt    time.Time
	Home            bool
	Pending         bool
	Waiter          bool
	WaiterUnknown   bool
	// ListenerSeen records a live registration from before an internal
	// status recheck, whose current state may have changed.
	ListenerSeen bool
	// AwaitingForeground means the same holder has yet to report startup.
	AwaitingForeground bool
	CanRestart         bool
}

func (e NewSessionEvidence) ownsConsumer() bool {
	return e.StatusRead && e.Connected && e.Consumer.valid() &&
		e.Foreground.ID != "" && e.Binding.Foreground == e.Foreground &&
		e.Binding.PID == e.Consumer.PID && e.Binding.Since.Equal(e.Consumer.Since)
}

// clientSilent means the enrolled client gave no usable status.
func (e NewSessionEvidence) clientSilent() bool {
	return e.Enrollment != "" && !e.Stopped && (!e.StatusRead || !e.Connected || e.WaiterUnknown)
}

func (e NewSessionEvidence) canHandOffListener() bool {
	return !e.Waiter && (e.Consumer == (NewSessionConsumer{}) || e.Consumer.Kind == e.Kind && e.ownsConsumer())
}

type newSessionProof struct {
	old            NewSessionForeground
	oldHome        bool
	oldAt          time.Time
	freshRoute     NewSessionForeground
	freshHome      bool
	freshAt        time.Time
	consumer       NewSessionConsumer
	checkedAt      time.Time
	armAt          time.Time
	kind           string
	wake           string
	enrollment     string
	restartAllowed bool
	restarted      bool
	armSubmitted   bool
	fresh          bool
}

// A routed composer must name its location, including Home before OpenCode has
// created a conversation. ForegroundAt is the time of the newest sample.
func (e NewSessionEvidence) routedForegroundReady() bool {
	return e.Foreground.Directory != "" && !e.ForegroundAt.IsZero() &&
		(e.Home && e.Foreground.ID == "" || !e.Home && e.Foreground.ID != "")
}

func (p newSessionProof) sameOldRoute(e NewSessionEvidence) bool {
	return e.routedForegroundReady() && e.Foreground == p.old &&
		e.Home == p.oldHome && !e.ForegroundAt.Before(p.oldAt)
}

func (p newSessionProof) sameFreshRoute(e NewSessionEvidence) bool {
	return e.routedForegroundReady() && e.Foreground == p.freshRoute &&
		e.Home == p.freshHome && !e.ForegroundAt.Before(p.freshAt)
}

// Home can acquire its first root on the single kickoff. A previously
// selected root must instead remain the same root and directory throughout handoff.
func (p newSessionProof) routedHandoff(e NewSessionEvidence) bool {
	if !e.routedForegroundReady() || e.Home || e.Foreground.Directory != p.freshRoute.Directory {
		return false
	}
	if p.freshHome {
		return p.armSubmitted && p.switched(e.Foreground) && !e.ForegroundAt.Before(p.checkedAt) && !e.ForegroundAt.Before(p.freshAt)
	}
	return p.sameFreshRoute(e)
}

func (p newSessionProof) sameClient(e NewSessionEvidence) bool {
	return e.StatusRead && e.Connected && e.Enrollment == p.enrollment
}

func (p newSessionProof) switched(current NewSessionForeground) bool {
	return current.ID != "" && current.ID != p.old.ID
}

func (p newSessionProof) armed(fresh NewSessionForeground, e NewSessionEvidence) bool {
	return e.Consumer.Wake == p.wake && p.ownsReplacementConsumer(fresh, e)
}

func (p newSessionProof) ownsReplacementConsumer(fresh NewSessionForeground, e NewSessionEvidence) bool {
	return e.Enrollment == p.enrollment && !e.Waiter && p.switched(fresh) && e.Foreground == fresh && e.ownsConsumer() &&
		e.Consumer.Kind == p.kind &&
		!e.Consumer.Since.Before(p.checkedAt) && !e.Consumer.Since.Before(p.armAt) &&
		(e.Consumer.PID != p.consumer.PID || e.Consumer.Since.After(p.consumer.Since))
}
