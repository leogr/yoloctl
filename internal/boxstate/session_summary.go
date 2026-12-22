package boxstate

import (
	"context"
	"sync"
	"time"

	"github.com/leogr/yoloctl/internal/session"
)

type deferredInventoryDetailsKey struct{}
type holderStatsAttemptKey struct{}

// WithHolderStatsAttempt limits only the next individual holder stats read.
// A recurring sampler can bound one try while its required inventory remains
// on the caller context.
func WithHolderStatsAttempt(ctx context.Context, attempt time.Duration) context.Context {
	return context.WithValue(ctx, holderStatsAttemptKey{}, attempt)
}

func readHolderStats(ctx context.Context, name string) (SessionBuild, session.Stats) {
	if attempt, ok := ctx.Value(holderStatsAttemptKey{}).(time.Duration); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, attempt)
		defer cancel()
	}
	stats, err := session.ReadStats(ctx, session.SocketPath(name))
	return sessionBuild(err), stats
}

func defersInventoryDetails(ctx context.Context) bool {
	return ctx.Value(deferredInventoryDetailsKey{}) == true
}

var sessionSummaryAllowance = time.Minute

// ResolveOneView keeps required details for one box when an optional
// holder or live report source is unavailable.
func (r Resolver) ResolveOneView(ctx context.Context, space, name string, depth Depth) (Box, error) {
	box, err := r.ResolveOneWithSession(ctx, space, name, depth)
	if err == nil && box.DiffPlan != nil {
		box.AddHelperChange(box.DiffPlan.HelperRecreateReason)
	}
	return box, err
}

// ResolveOneWithSession includes optional session details and leaves the drift
// plan as observed. Inspect adds helper advice from its detailed runtime read.
func (r Resolver) ResolveOneWithSession(ctx context.Context, space, name string, depth Depth) (Box, error) {
	baseCtx := context.WithValue(ctx, deferredInventoryDetailsKey{}, true)
	box, err := r.ResolveOne(baseCtx, space, name, depth)
	if err != nil {
		return Box{}, err
	}
	boxes, err := r.enrichSessionSummary(ctx, []Box{box})
	if err != nil {
		return Box{}, err
	}
	return boxes[0], nil
}

// AddHelperChange records a verified family change in a read-only view.
// If another drift read failed, keep its error visible alongside the remedy.
func (b *Box) AddHelperChange(reason string) {
	if reason == "" {
		return
	}
	b.Reasons = append(b.Reasons, Reason{Code: ReasonHelperRecreate, Message: reason})
	b.addProgramSetDamage()
	if b.DiffPlan != nil {
		b.Drift = DriftNeedsRecreate
		b.State = deriveDisplay(*b)
	}
}

// ResolveSpaceSummary enriches required inventory with optional live session
// fields under a shared budget. An unavailable holder does not erase its row.
func (r Resolver) ResolveSpaceSummary(ctx context.Context, space string) ([]Box, error) {
	baseCtx := context.WithValue(ctx, deferredInventoryDetailsKey{}, true)
	boxes, err := r.ResolveSpace(baseCtx, space, RuntimeSummary)
	if err != nil {
		return nil, err
	}
	return r.enrichSessionSummary(ctx, boxes)
}

// ResolveAllSummary shares the optional allowance across native spaces.
func (r Resolver) ResolveAllSummary(ctx context.Context) ([]Box, error) {
	baseCtx := context.WithValue(ctx, deferredInventoryDetailsKey{}, true)
	boxes, err := r.ResolveAll(baseCtx, RuntimeSummary)
	if err != nil {
		return nil, err
	}
	return r.enrichSessionSummary(ctx, boxes)
}

func (r Resolver) enrichSessionSummary(ctx context.Context, boxes []Box) ([]Box, error) {
	optional, cancel := context.WithTimeout(ctx, sessionSummaryAllowance)
	defer cancel()

	// A conversation read must use the completed holder proof for its own
	// row. The same small fan-out keeps an unavailable source from delaying
	// healthy holders' reads until the optional allowance has expired.
	const holderReaders = 8
	pending := make(chan int, len(boxes))
	for i := range boxes {
		pending <- i
	}
	close(pending)
	var readers sync.WaitGroup
	for range min(holderReaders, len(boxes)) {
		readers.Go(func() {
			for i := range pending {
				box := &boxes[i]
				if box.Session.State == SessionRunning && box.Session.Build == SessionBuildUnknown {
					var build SessionBuild
					var stats session.Stats
					if r.HolderStats != nil && optional.Err() == nil {
						build, stats = r.HolderStats(optional, box.Name)
					}
					if box.Session.LaunchPolicy != "" && r.HolderRun != nil && optional.Err() == nil {
						box.Session.matchHolderRun(r.HolderRun(optional, box.Space, box.Name))
					}
					box.Session.acceptHolderStats(build, stats)
				}
				if r.Conversation != nil && box.Config != nil && box.Runtime != RuntimeUnavailable {
					box.Conversation = r.Conversation(optional, *box)
					if box.Conversation != nil && box.Session.State != SessionRunning {
						box.Session.LaunchPolicy = box.Conversation.LaunchPolicy
					}
				}
			}
		})
	}
	readers.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return boxes, nil
}
