package controller

import (
	"context"
	"errors"
	"sync"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/trigger"
)

type LifecycleEvent = trigger.Event

const (
	BoxStarted     = trigger.BoxStarted
	BoxStopped     = trigger.BoxStopped
	SessionStarted = trigger.SessionStarted
)

// LifecycleFact is private evidence from one successful effect. Its origin
// is attached by the parent, which owns both release and deduplication.
type LifecycleFact struct {
	Event         LifecycleEvent
	DiskID        string
	Space         string
	Box           string
	DeclarationID string
	Agent         string
	Account       string
	Workdir       string
	State         string
	Run           container.Run
	Holder        string
	LaunchToken   string
	Generation    uint64
	Mode          string
	Entries       trigger.List
	Origin        string `json:"-"`
}

type lifecycleRecorderKey struct{}

type LifecycleRecorder func(context.Context, LifecycleFact) error

type LifecycleCapture struct {
	DiskID string
	Record LifecycleRecorder
}

func WithLifecycleRecorder(ctx context.Context, capture LifecycleCapture) context.Context {
	return context.WithValue(ctx, lifecycleRecorderKey{}, capture)
}

func LifecycleCaptureFrom(ctx context.Context) LifecycleCapture {
	capture, _ := ctx.Value(lifecycleRecorderKey{}).(LifecycleCapture)
	return capture
}

// LifecycleScheduler dispatches released facts in publication order. The
// scheduler's lifetime is the controller's, independent of the client that
// initiated the transition. Dispatch can admit child operations on that same
// controller, so it never runs while holding a scheduler lock.
type LifecycleScheduler struct {
	ctx      context.Context
	cancel   context.CancelFunc
	dispatch func(context.Context, LifecycleFact)
	done     chan struct{}
	wake     chan struct{}
	mu       sync.Mutex
	pending  []LifecycleFact
	stops    map[stoppedRun]struct{}
}

type stoppedRun struct {
	disk, declaration, id, startedAt string
	pid                              int
}

func NewLifecycleScheduler(ctx context.Context, dispatch func(context.Context, LifecycleFact)) *LifecycleScheduler {
	ctx, cancel := context.WithCancel(ctx)
	s := &LifecycleScheduler{
		ctx: ctx, cancel: cancel, dispatch: dispatch,
		wake: make(chan struct{}, 1), done: make(chan struct{}),
		stops: make(map[stoppedRun]struct{}),
	}
	go s.run()
	return s
}

func (s *LifecycleScheduler) Close() {
	s.cancel()
	<-s.done
}

func (s *LifecycleScheduler) enqueue(facts []LifecycleFact) {
	if len(facts) == 0 || s.ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	for _, fact := range facts {
		if fact.Event == BoxStopped {
			key := stoppedRun{fact.DiskID, fact.DeclarationID, fact.Run.ID, fact.Run.StartedAt, fact.Run.PID}
			if _, duplicate := s.stops[key]; duplicate {
				continue
			}
			s.stops[key] = struct{}{}
		}
		s.pending = append(s.pending, fact)
	}
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *LifecycleScheduler) run() {
	defer close(s.done)
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.wake:
		}
		s.mu.Lock()
		facts := s.pending
		s.pending = nil
		s.mu.Unlock()
		for _, fact := range facts {
			if s.ctx.Err() != nil {
				return
			}
			s.dispatch(s.ctx, fact)
		}
	}
}

// operationLifecycle belongs to the single private worker checkpoint stream.
// The setup acknowledgement or the return from Execute drains its facts once.
type operationLifecycle struct {
	scheduler   *LifecycleScheduler
	disk, space string
	origin      string
	facts       []LifecycleFact
	released    bool
}

func (s *Server) lifecycleFacts(requestID string) *operationLifecycle {
	return &operationLifecycle{scheduler: s.Lifecycle, disk: s.DiskID, space: s.Hello.Space, origin: requestID}
}

func (o *operationLifecycle) record(_ context.Context, fact LifecycleFact) error {
	if o.scheduler == nil {
		return nil
	}
	if o.released || fact.DiskID == "" || fact.DiskID != o.disk || fact.Space != o.space ||
		fact.Box == "" || fact.DeclarationID == "" || container.ValidateContainerID(fact.Run.ID) != nil || fact.Run.StartedAt == "" {
		return errors.New("invalid lifecycle observation")
	}
	if len(fact.Entries) == 0 {
		return errors.New("lifecycle observation has no matching trigger entries")
	}
	for _, entry := range fact.Entries {
		if entry.On != fact.Event {
			return errors.New("trigger entry does not match the observed lifecycle event")
		}
	}
	switch fact.Event {
	case BoxStarted:
		if fact.State != "running" {
			return errors.New("invalid box start observation")
		}
	case BoxStopped:
		if fact.State != "stopped" || fact.Run.PID < 2 {
			return errors.New("invalid box stop observation")
		}
	case SessionStarted:
		if fact.Holder == "" || fact.LaunchToken == "" {
			return errors.New("invalid session start observation")
		}
	default:
		return errors.New("unknown lifecycle event")
	}
	fact.Origin = o.origin
	o.facts = append(o.facts, fact)
	return nil
}

func (o *operationLifecycle) release() {
	if o.released {
		return
	}
	o.released = true
	if o.scheduler != nil {
		o.scheduler.enqueue(o.facts)
	}
	o.facts = nil
}
