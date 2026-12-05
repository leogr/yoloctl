package agentbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"

	"github.com/leogr/yoloctl/internal/operator"
)

// prepareOperatorRegistrationRemoval is the SDK's original-registration
// observation; tests replace it.
var prepareOperatorRegistrationRemoval = func(ctx context.Context, identity operator.RegistrationIdentity, owned func(context.Context) error) (operatorRegistrationWithdrawal, error) {
	p, err := operator.PrepareRegistrationRemoval(ctx, identity, owned)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, errors.New("operator registration observation unavailable")
	}
	return p, nil
}

// operatorRegistrationWithdrawal is one retained original registration: a
// one-use withdrawal and its release.
type operatorRegistrationWithdrawal interface {
	Withdraw(context.Context, func(context.Context) error) error
	Close() error
}

// nativeOperatorRegistrationRemoval retains a removed box's original operator
// registrations, observed before any lifecycle effect, and withdraws exactly
// those after the original Stop and fixed-CID rm acknowledgements. It never
// re-observes, adopts a later registration or reports an empty success.
type nativeOperatorRegistrationRemoval struct {
	identities []operator.RegistrationIdentity
	prepared   []operatorRegistrationWithdrawal
	withdrawn  bool
	failed     bool
}

func prepareNativeOperatorRegistrationRemoval(ctx context.Context, identities []operator.RegistrationIdentity, owned func(context.Context) error) (_ *nativeOperatorRegistrationRemoval, err error) {
	if len(identities) == 0 || owned == nil {
		return nil, errors.New("native operator registration removal needs original identities and an owner check")
	}
	r := &nativeOperatorRegistrationRemoval{identities: slices.Clone(identities)}
	defer func() {
		if err != nil {
			err = errors.Join(err, r.Close())
		}
	}()
	for _, identity := range identities {
		p, err := prepareOperatorRegistrationRemoval(ctx, identity, owned)
		if err != nil {
			return nil, err
		}
		r.prepared = append(r.prepared, p)
	}
	return r, nil
}

// retained reports whether found lists only the original registrations not
// yet withdrawn, so checks before the withdrawal can accept them.
func (r *nativeOperatorRegistrationRemoval) retained(found []operator.RegistrationIdentity) bool {
	if r == nil || r.withdrawn || r.failed {
		return false
	}
	for _, f := range found {
		if !slices.Contains(r.identities, f) {
			return false
		}
	}
	return true
}

// withdraw is one use, after the caller's original rm acknowledgement; current
// proves storage and the remaining inventories without these registrations.
func (r *nativeOperatorRegistrationRemoval) withdraw(ctx context.Context, removed bool, current func(context.Context) error) error {
	switch {
	case !removed:
		return errors.New("native operator registration withdrawal lacks the original rm acknowledgement")
	case r.withdrawn || r.failed:
		return errors.New("native operator registration withdrawal replayed")
	}
	for _, p := range r.prepared {
		if err := p.Withdraw(ctx, current); err != nil {
			r.failed = true
			return err
		}
	}
	r.withdrawn = true
	return nil
}

func (r *nativeOperatorRegistrationRemoval) Close() error {
	var result error
	for _, p := range r.prepared {
		result = errors.Join(result, p.Close())
	}
	r.prepared = nil
	return result
}

// liveNativeOperatorIdentity selects the enabled box's current native
// registration from the original inventory, or nil when there is none (for
// example a legacy or missing registration): then there is no controller
// listener to retire and removal continues as on the old path.
func liveNativeOperatorIdentity(identities []operator.RegistrationIdentity, endpoint operator.Endpoint) *operator.RegistrationIdentity {
	for i := range identities {
		if identities[i].Endpoint == endpoint && identities[i].Mode == operator.RegistrationOpenShellNative {
			id := identities[i]
			return &id
		}
	}
	return nil
}

// nativeOperatorSteps are a removed box's operator effects: the one retire
// of its live listener before the engine stop, and the withdrawal of its
// original registrations after the rm. Tests replace them.
type nativeOperatorSteps interface {
	retireListener(ctx context.Context)
	// withdraw returns a failure of current, the storage check, which
	// ends the removal; a registration's own failure is a notice.
	withdraw(ctx context.Context, removed bool, current func(context.Context) error) error
	Close() error
}

// nativeOperatorCleanup is what the ordinary removal has always prepared:
// the container's operator projection, the registrations of the box, its
// live listener, and their retained withdrawal. The ownership check is a
// parameter: the ordinary removal passes its selection-based check, the
// plain path its check of the container by its own labels.
type nativeOperatorCleanup struct {
	name            string
	registrations   *operator.RegistrationInventory
	retained        *nativeOperatorRegistrationRemoval
	live            *operator.RegistrationIdentity
	listenerRetired bool
}

func (a LiveApplier) prepareNativeOperatorCleanup(ctx context.Context, name, cid string, owned func(context.Context) error) (nativeOperatorSteps, error) {
	projection, err := a.Client.NativeOperatorProjection(ctx, cid, name)
	if err != nil {
		return nil, err
	}
	choice, err := projection.Selection()
	if err != nil {
		return nil, err
	}
	// Keep the selected box/CID association before any lifecycle effects.
	if choice.ContainerID != cid || choice.Box != name {
		return nil, errors.New("native operator projection differs from original CID/box")
	}
	o := &nativeOperatorCleanup{name: name}
	// Discover registrations to withdraw, without turning unavailable or missing
	// bookkeeping into a cleanup fence. Each actual withdrawal still reports
	// its own result; no post-cleanup census is required.
	o.registrations, err = operator.ObserveRegistrationInventory(ctx, a.VerifyStorage)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			o.warn("operator registrations could not be listed for cleanup", err)
		}
		o.registrations = nil
	}
	if o.registrations != nil {
		identities, e := o.registrations.IdentitiesForBox(name, "")
		if e != nil {
			o.warn("operator registrations could not be selected for cleanup", e)
		} else {
			if choice.Enabled {
				o.live = liveNativeOperatorIdentity(identities, choice.Endpoint)
			}
			if len(identities) != 0 {
				o.retained, e = prepareNativeOperatorRegistrationRemoval(ctx, identities, owned)
				o.warn("operator registrations could not be prepared for cleanup", e)
			}
		}
	}
	return o, nil
}

func (o *nativeOperatorCleanup) warn(resource string, failure error) {
	if failure != nil {
		slog.Warn(fmt.Sprintf("box %s: %s: %v", o.name, resource, failure), slog.String("actor", "box"), slog.String("executor", "openshell"))
	}
}

// retireListener retires the live listener once, never retried. As on the
// old path, its own error is a notice and the removal continues.
func (o *nativeOperatorCleanup) retireListener(ctx context.Context) {
	if o.live == nil || o.listenerRetired {
		return
	}
	o.listenerRetired = true
	if err := operator.RetireNativeListener(ctx, *o.live); err != nil {
		slog.Warn(fmt.Sprintf("box %s: operator listener %s was not retired: %v", o.name, o.live.Incarnation, err), slog.String("actor", "box"), slog.String("executor", "openshell"))
	}
}

// withdraw withdraws the retained registrations; each one's own result
// decides, and a leftover is named, never a re-scan condition. A failed
// storage check (current) is returned instead: nothing may follow it.
func (o *nativeOperatorCleanup) withdraw(ctx context.Context, removed bool, current func(context.Context) error) error {
	if o.retained == nil {
		return nil
	}
	var storage error
	check := func(c context.Context) error {
		if err := current(c); err != nil {
			if storage == nil {
				storage = err
			}
			return err
		}
		return nil
	}
	if err := o.retained.withdraw(ctx, removed, check); err != nil && storage == nil {
		slog.Warn(fmt.Sprintf("box %s: operator registration was not fully removed: %v", o.name, err), slog.String("actor", "box"), slog.String("executor", "openshell"))
	}
	return storage
}

func (o *nativeOperatorCleanup) Close() error {
	if o.registrations != nil {
		o.warn("operator inventory observer could not be closed", o.registrations.Close())
	}
	if o.retained != nil {
		o.warn("operator registration cleanup could not be closed", o.retained.Close())
	}
	return nil
}
