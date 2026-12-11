package recipe

import "time"

// ClearForeground identifies the foreground, including the root's working
// directory where an adapter routes delivery using both values.
type ClearForeground struct {
	ID        string
	Directory string
}

// ClearConsumer is an AIRC registration, read from the named client.
type ClearConsumer struct {
	Kind  string
	PID   int
	Since time.Time
	Wake  string
}

func (c ClearConsumer) valid() bool {
	return (c.Kind == "subscribe" || c.Kind == "wait") && c.PID > 0 && !c.Since.IsZero()
}

// ClearBinding is an adapter's acknowledgment of its own live registration.
// The adapter checks process identity before reporting a PID.
type ClearBinding struct {
	Foreground ClearForeground
	PID        int
	Since      time.Time
}

// ClearEvidence is a read of one exact holder and its enrolled AIRC client.
type ClearEvidence struct {
	Foreground   ClearForeground
	Binding      ClearBinding
	Consumer     ClearConsumer
	Connected    bool
	StatusRead   bool
	Enrollment   string
	Wake         string
	Kind         string
	ReadAt       time.Time
	ForegroundAt time.Time
	Home         bool
	Pending      bool
	Waiter       bool
	CanRestart   bool
	Remedy       string
}

func (e ClearEvidence) ownsConsumer() bool {
	return e.StatusRead && e.Connected && e.Consumer.valid() &&
		e.Foreground.ID != "" && e.Binding.Foreground == e.Foreground &&
		e.Binding.PID == e.Consumer.PID && e.Binding.Since.Equal(e.Consumer.Since)
}

type clearProof struct {
	old            ClearForeground
	consumer       ClearConsumer
	checkedAt      time.Time
	armAt          time.Time
	kind           string
	wake           string
	enrollment     string
	restartAllowed bool
	restarted      bool
	armSubmitted   bool
	switchSubmit   *submission
	fresh          bool
}

func (p clearProof) sameClient(e ClearEvidence) bool {
	return e.StatusRead && e.Connected && e.Enrollment == p.enrollment
}

func (p clearProof) switched(current ClearForeground) bool {
	return current.ID != "" && current.ID != p.old.ID
}

func (p clearProof) armed(fresh ClearForeground, e ClearEvidence) bool {
	return e.Enrollment == p.enrollment && !e.Waiter && p.switched(fresh) && e.Foreground == fresh && e.ownsConsumer() &&
		e.Consumer.Kind == p.kind && e.Consumer.Wake == p.wake &&
		!e.Consumer.Since.Before(p.checkedAt) && !e.Consumer.Since.Before(p.armAt) &&
		(e.Consumer.PID != p.consumer.PID || e.Consumer.Since.After(p.consumer.Since))
}
