package agentbox

import (
	"context"
	"fmt"
	"slices"
)

// ReconcileResult summarizes what Reconcile did. Useful for dry-run
// output, logging, and tests asserting that Reconcile is idempotent
// (a second call against already-applied state returns an all-false
// result).
type ReconcileResult struct {
	ContainerCreated    bool
	ContainerRecreated  bool
	ContainerRestarted  bool
	PortForwardsAdded   []Port
	PortForwardsRemoved []Port
	// PortsWaitForStart reports forwards left to a stopped box's next start.
	PortsWaitForStart bool
}

// HasChanges reports whether the result represents any work taken.
func (r ReconcileResult) HasChanges() bool {
	return r.ContainerCreated || r.ContainerRecreated || r.ContainerRestarted ||
		len(r.PortForwardsAdded) > 0 || len(r.PortForwardsRemoved) > 0
}

// Applier executes the per-strategy actions Diff selects. The split
// of Inspector + Applier + pure Diff is what makes Reconcile
// unit-testable: tests pass fakes, the live wiring (LiveInspector /
// LiveApplier built on internal/container + internal/port +
// internal/sandbox) lands separately.
//
// Create / Recreate / Restart are atomic per-strategy: each one
// handles port-forward teardown, policy file write, container
// stop/start, sandbox-socket wait, and port-forward re-apply
// internally. Reconcile doesn't call AddPortForward / RemovePortForward
// when those strategies fire — they're for the live-update-only path
// (no container disturbance).
type Applier interface {
	// Create brings up a new agentbox: writes the policy file,
	// runs the container, waits for the sandbox socket, and applies
	// every declared port forward in c.Ports.
	Create(ctx context.Context, c *Config, desiredPolicy []byte) error

	// Recreate replaces an existing agentbox: tears down current
	// port forwards, stops + removes the container, then does what
	// Create does. Used when an immutable container property changed
	// (image, resources, workdir read-only state, env, mounts).
	Recreate(ctx context.Context, c *Config, desiredPolicy []byte) error

	// Restart swaps the policy on a running container: snapshots the
	// current policy.yaml for rollback, tears down port forwards,
	// stops the container, writes the new policy, starts the
	// container, waits for the sandbox socket, and re-applies port
	// forwards. Used when policy content changed but nothing else
	// requires a recreate.
	Restart(ctx context.Context, c *Config, desiredPolicy []byte) error

	// AddPortForward installs one forward against a running
	// container. Used only in the live-update-only path.
	AddPortForward(ctx context.Context, c *Config, pf Port) error

	// RemovePortForward tears down one forward. Used only in the
	// live-update-only path.
	RemovePortForward(ctx context.Context, c *Config, pf Port) error
}

// Reconcile applies the desired state declared in c against the
// actual state observed via inspector, dispatching to applier for
// the per-strategy execution. Sequence:
//
//  1. Validate(c). Fail fast on invalid input before any I/O.
//  2. Inspect actual state from inspector.
//  3. Compose desired policy for the inspected container or a new allocation.
//  4. Diff(c, actual, desiredImage, desiredPolicy) selects the strategy.
//     Account CONTENT is not a diff input — only an account
//     RE-POINT (desired name vs recorded label) is, as a recreate reason.
//  5. Dispatch: Applier.Create / Recreate / Restart, or live-update
//     loop (RemovePortForward then AddPortForward).
//
// Idempotent: Reconcile against already-applied state returns an
// all-false ReconcileResult and performs no Applier calls.
//
// Concurrency safety (flock on the YAML path) is the caller's
// responsibility — Reconcile does not lock. The CLI layer that
// owns the YAML file will acquire the lock around the
// Load → mutate → Save → Reconcile cycle.
func Reconcile(ctx context.Context, c *Config, inspector StateInspector, applier Applier) (ReconcileResult, error) {
	return reconcile(ctx, c, inspector, applier, false, nil)
}

// ReconcileWithPreflight calls prepare once with the inspected strategy before
// applying it. Only create and recreate allocate a new container.
func ReconcileWithPreflight(ctx context.Context, c *Config, inspector StateInspector, applier Applier, prepare func(allocating bool) error) (ReconcileResult, error) {
	return reconcile(ctx, c, inspector, applier, false, prepare)
}

// ReconcileForStart materializes missing containers and applies policy/port
// changes, but never replaces an existing container. Start/restart must preserve
// private container files even when an edit or faulty inspector reports drift.
func ReconcileForStart(ctx context.Context, c *Config, inspector StateInspector, applier Applier) (ReconcileResult, error) {
	return reconcile(ctx, c, inspector, applier, true, nil)
}

// CheckStart refuses recreate-only drift before a start/restart changes runtime
// state. Callers must still use ReconcileForStart afterward: the inspected state
// may change between preflight and application.
func CheckStart(ctx context.Context, c *Config, inspector StateInspector) error {
	plan, _, err := planReconcile(ctx, c, inspector, true)
	if err != nil {
		return err
	}
	if err := newContainerDamage(c, plan); err != nil {
		return err
	}
	return checkStartPlan(c, plan)
}

// newContainerDamage asks, only when the plan needs a new container, whether
// this VM's copy of the box programs is damaged. Every refusal and step that
// follows it either advises a box recreate or creates a container, which
// installs the set: neither can work on a damaged copy.
func newContainerDamage(c *Config, plan DiffPlan) error {
	if !plan.NeedsCreate && !plan.NeedsRecreate {
		return nil
	}
	return DamagedProgramSet(c.Space)
}

func checkStartPlan(c *Config, plan DiffPlan) error {
	if !plan.BlocksStart() {
		return nil
	}
	return StartRecreateError(c, plan.RecreateReason)
}

// StartRecreateError is the start/restart refusal for recreate-only drift. Only
// the host starts a stopped privileged box.
func StartRecreateError(c *Config, reason string) error {
	host := ""
	if c.Privileged {
		host = ", on the host,"
	}
	return fmt.Errorf("box %q requires recreation (%s); start/restart preserves the existing container: inspect with yoloctl box inspect %s --space %s, then%s explicitly use yoloctl box recreate %s --space %s if replacement is intended",
		c.Name, reason, c.Name, c.Space, host, c.Name, c.Space)
}

func planReconcile(ctx context.Context, c *Config, inspector StateInspector, starting bool) (DiffPlan, []byte, error) {
	if err := c.Validate(); err != nil {
		return DiffPlan{}, nil, fmt.Errorf("validate config: %w", err)
	}
	if err := c.ValidateSecretInjection(); err != nil {
		return DiffPlan{}, nil, fmt.Errorf("validate config: %w", err)
	}
	actual, err := inspector.Inspect(ctx, c)
	if err != nil {
		return DiffPlan{}, nil, fmt.Errorf("inspect actual state: %w", err)
	}
	return planReconcileActual(c, actual, starting)
}

func planReconcileActual(c *Config, actual ActualState, starting bool) (DiffPlan, []byte, error) {
	desiredPolicy, err := ComposePolicyForContainer(c, actual)
	if err != nil {
		return DiffPlan{}, nil, err
	}
	desiredImage, _, err := ResolvedImage(c)
	if err != nil {
		return DiffPlan{}, nil, err
	}
	return diff(c, actual, desiredImage, desiredPolicy, starting), desiredPolicy, nil
}

func reconcile(ctx context.Context, c *Config, inspector StateInspector, applier Applier, preserveContainer bool, prepare func(bool) error) (ReconcileResult, error) {
	var result ReconcileResult
	requested, limited := RequestedChangeFrom(ctx)
	var plan DiffPlan
	var desiredPolicy []byte
	var err error
	if limited && !preserveContainer {
		plan, desiredPolicy, err = planRequestedReconcile(ctx, c, inspector, requested)
	} else {
		plan, desiredPolicy, err = planReconcile(ctx, c, inspector, preserveContainer)
	}
	if err != nil {
		return result, err
	}
	if err := newContainerDamage(c, plan); err != nil {
		return result, err
	}
	if plan.SecretInjectionChanged {
		return result, &SecretInjectionChange{Box: c.Name, Space: c.Space}
	}
	if preserveContainer {
		if err := checkStartPlan(c, plan); err != nil {
			return result, err
		}
	}
	if plan.RecreateReason == browserMountRecreateReason {
		return result, browserRecreateError(c)
	}
	skillChange := limited && requested.HasCause("skills")
	if plan.SkillMountsChanged && !ChatRecreateAllowed(ctx) && !skillChange {
		return result, &SkillMountChange{Box: c.Name, Space: c.Space}
	}
	if plan.NeedsRecreate {
		desiredPolicy, err = ComposePolicy(c)
		if err != nil {
			return result, err
		}
	}
	if prepare != nil {
		if err := prepare(plan.NeedsCreate || plan.NeedsRecreate); err != nil {
			return result, err
		}
	}
	switch {
	case plan.NeedsCreate:
		if err := applier.Create(ctx, c, desiredPolicy); err != nil {
			return result, fmt.Errorf("create container: %w", err)
		}
		result.ContainerCreated = true
		result.PortForwardsAdded = plan.PortForwardsToAdd
	case plan.NeedsRecreate:
		if err := applier.Recreate(ctx, c, desiredPolicy); err != nil {
			return result, fmt.Errorf("recreate container: %w", err)
		}
		result.ContainerRecreated = true
		result.PortForwardsAdded = plan.PortForwardsToAdd
		result.PortForwardsRemoved = plan.PortForwardsToRemove
	case plan.NeedsRestart:
		if err := applier.Restart(ctx, c, desiredPolicy); err != nil {
			return result, fmt.Errorf("restart container: %w", err)
		}
		result.ContainerRestarted = true
		result.PortForwardsAdded = plan.PortForwardsToAdd
		result.PortForwardsRemoved = plan.PortForwardsToRemove
	default:
		result.PortsWaitForStart = plan.PortsWaitForStart
		// Live-update only: just port-forward diffs. Remove
		// first so a "change container port for same host port"
		// rebuild doesn't collide on the host listener.
		for _, pf := range plan.PortForwardsToRemove {
			if err := applier.RemovePortForward(ctx, c, pf); err != nil {
				return result, fmt.Errorf("remove port forward %d:%d: %w", pf.Published, pf.Target, err)
			}
			result.PortForwardsRemoved = append(result.PortForwardsRemoved, pf)
		}
		for _, pf := range plan.PortForwardsToAdd {
			if err := applier.AddPortForward(ctx, c, pf); err != nil {
				return result, fmt.Errorf("add port forward %d:%d: %w", pf.Published, pf.Target, err)
			}
			result.PortForwardsAdded = append(result.PortForwardsAdded, pf)
		}
	}
	return result, nil
}

// A set or edit may apply the changes it requested, but never a replacement
// needed by the previous declaration. Inspect that declaration first; the
// observed chat allocation belongs to it, including an absent membership.
func planRequestedReconcile(ctx context.Context, c *Config, inspector StateInspector, request RequestedChange) (DiffPlan, []byte, error) {
	if err := c.Validate(); err != nil {
		return DiffPlan{}, nil, err
	}
	if err := c.ValidateSecretInjection(); err != nil {
		return DiffPlan{}, nil, err
	}
	if !request.RuntimeChange() {
		return DiffPlan{}, nil, nil
	}
	previous := *request.previous
	var actual ActualState
	var prior DiffPlan
	if request.observed != nil {
		actual, prior = *request.observed, request.drift
	} else {
		var err error
		actual, err = inspector.Inspect(ctx, &previous)
		if err != nil {
			return DiffPlan{}, nil, err
		}
		prior, _, err = planReconcileActual(&previous, actual, false)
		if err != nil {
			return DiffPlan{}, nil, err
		}
	}
	if prior.NeedsRecreate {
		return DiffPlan{}, nil, RequestedRecreateError(c, prior.RecreateReason)
	}
	if err := request.ExplicitRecreateError(c); err != nil {
		return DiffPlan{}, nil, err
	}
	plan, policy, err := planReconcileActual(c, actual, false)
	if err != nil {
		return plan, policy, err
	}
	if !actual.Exists {
		return plan, policy, nil
	}
	if len(request.Replacement) != 0 {
		// An effective chat feature change is a request even when the box has
		// no allocated membership yet. A replacement installs the final role.
		if !plan.NeedsRecreate {
			plan = DiffPlan{NeedsRecreate: true, RecreateReason: request.Replacement[0].Reason, RecreateCauses: request.Replacement, PortForwardsToAdd: slices.Clone(c.Ports), PortForwardsToRemove: slices.Clone(actual.PortForwards)}
		}
		return plan, policy, nil
	}
	if plan.NeedsRecreate {
		return DiffPlan{}, nil, RequestedRecreateError(c, plan.RecreateReason)
	}
	if request.Restart && plan.NeedsRestart {
		return plan, policy, nil
	}
	// Only ports changed by this request may be applied here. An unrelated
	// older policy or port difference is still drift.
	plan = DiffPlan{}
	if request.Ports {
		add, remove := portForwardDiff(c.Ports, previous.Ports)
		actualAdd, actualRemove := portForwardDiff(c.Ports, actual.PortForwards)
		plan.PortForwardsToAdd = slices.DeleteFunc(actualAdd, func(p Port) bool { return !slices.ContainsFunc(add, func(q Port) bool { return SameForward(p, q) }) })
		// An earlier change may be saved but not applied, so the live forward on
		// a listener this request changes can have another target.
		changed := slices.Concat(add, remove)
		plan.PortForwardsToRemove = slices.DeleteFunc(actualRemove, func(p Port) bool {
			return !slices.ContainsFunc(changed, func(q Port) bool { return sameListener(p, q) })
		})
		if actual.Stopped && len(plan.PortForwardsToAdd) > 0 {
			plan.PortForwardsToAdd, plan.PortsWaitForStart = nil, true
		}
	}
	return plan, policy, nil
}

// SameForward reports whether two declarations name the same forward: an
// omitted protocol or host address equals its default.
func SameForward(a, b Port) bool {
	return a.Target == b.Target && sameListener(a, b)
}

func sameListener(a, b Port) bool {
	return a.Published == b.Published && a.ResolvedProtocol() == b.ResolvedProtocol() && a.ResolvedHostIP() == b.ResolvedHostIP()
}
