package container

import "context"

type requiredStopRunKey struct{}

type requiredStopRun struct {
	box  string
	id   string
	next string
}

// WithRequiredStopRun restricts a stop to the admitted run. Use the returned
// context for that stop only. The operation retains its normal run bookkeeping.
func WithRequiredStopRun(ctx context.Context, box string, run Run, next string) context.Context {
	ctx = WithExpectedRuns(ctx)
	ExpectedRunsFrom(ctx).ExpectIfUnset(box, run)
	return context.WithValue(ctx, requiredStopRunKey{}, requiredStopRun{box: box, id: run.ID, next: next})
}

func stopRunFrom(ctx context.Context) requiredStopRun {
	run, _ := ctx.Value(requiredStopRunKey{}).(requiredStopRun)
	return run
}

// RequiresStopRun reports whether a stop must prove that its admitted run is live.
func RequiresStopRun(ctx context.Context) bool {
	return stopRunFrom(ctx).box != ""
}

// CheckRequiredStopRun checks existing stop evidence before a teardown effect.
func CheckRequiredStopRun(ctx context.Context, d *Details) error {
	run := stopRunFrom(ctx)
	if run.box == "" {
		return nil
	}
	if d != nil && (d.Name != run.box || d.ID != run.id) {
		d = nil
	}
	return ExpectedRunsFrom(ctx).Check(run.box, d, run.next)
}

// InspectStopTarget uses the admitted full ID for a run-bound stop. Ordinary
// stops retain their existing selection and idempotent treatment of inactive runs.
func (c *Client) InspectStopTarget(ctx context.Context, target string) (*Details, error) {
	run := stopRunFrom(ctx)
	if run.box == "" {
		return c.Inspect(ctx, target)
	}
	if target != run.box && target != run.id {
		return nil, &StoppedDuringOperation{Box: run.box, Next: run.next}
	}
	if err := ValidateContainerID(run.id); err != nil {
		return nil, &RunUnknown{Box: run.box, Next: run.next}
	}
	details, err := c.Inspect(ctx, run.id)
	if err != nil && isNoSuchContainer(err) {
		return nil, CheckRequiredStopRun(ctx, nil)
	}
	if err != nil {
		return nil, err
	}
	return details, CheckRequiredStopRun(ctx, details)
}

func (c *Client) resolveStopContainerID(ctx context.Context, target string) (string, error) {
	if !RequiresStopRun(ctx) {
		return c.ResolveContainerID(ctx, target)
	}
	details, err := c.InspectStopTarget(ctx, target)
	if err != nil {
		return "", err
	}
	return details.ID, nil
}
