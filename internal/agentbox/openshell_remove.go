package agentbox

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/leogr/yoloctl/internal/openshell"
)

// NativeContainerRemoval owns the read-only preparation and one native removal
// attempt. Close is part of the result; a later idempotent Close retains its
// first error. It never deletes declarations, host projects or account state.
type NativeContainerRemoval struct {
	mu                sync.Mutex
	cid               string
	remove            func(context.Context) error
	describe          func(context.Context, error) error // the box's stage text, for destroy and recreate
	failed            bool
	close             func() error
	attempted, closed bool
	closeErr          error
}

func (r *NativeContainerRemoval) Remove(ctx context.Context) error {
	if r == nil {
		return errors.New("native removal preparation unavailable")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.attempted || r.remove == nil {
		return errors.New("native removal already consumed or unavailable")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	r.attempted = true
	err := r.remove(ctx)
	r.failed = err != nil
	return err
}

// DescribeBoxFailure adds what happened to the box after this removal
// failed, from a fresh look at the exact container. Destroy and recreate use
// it; a chat migration, which stopped the old box and withdrew its
// declaration itself, gives its own guidance. Errors from before Remove, or
// after a removal that succeeded, are returned as they are.
func (r *NativeContainerRemoval) DescribeBoxFailure(ctx context.Context, err error) error {
	if err == nil || r == nil {
		return err
	}
	r.mu.Lock()
	describe, failed := r.describe, r.failed
	r.mu.Unlock()
	if !failed || describe == nil {
		return err
	}
	return describe(ctx, err)
}

// RemovalAdmissionRefusal is a refusal of the read-only admission that runs
// before any caller effect. Its text is the reason alone; destroy and
// recreate add what it left alone (DescribeBoxRemovalAdmission).
type RemovalAdmissionRefusal struct {
	Box string
	Err error
}

func (r *RemovalAdmissionRefusal) Error() string { return r.Err.Error() }
func (r *RemovalAdmissionRefusal) Unwrap() error { return r.Err }
func (r *NativeContainerRemoval) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return r.closeErr
	}
	r.closed = true
	if r.close != nil {
		r.closeErr = r.close()
	}
	return r.closeErr
}

// PrepareNativeContainerRemoval classifies actual inspected evidence before
// caller holder/forward effects. False selects only the unchanged legacy or
// privileged route; partial native evidence is an error, never a fallback.
func (a LiveApplier) PrepareNativeContainerRemoval(ctx context.Context, name string, force bool) (*NativeContainerRemoval, bool, error) {
	if a.Client == nil {
		return nil, false, errors.New("removal requires a container client")
	}
	details, err := a.Client.Inspect(ctx, name)
	if err != nil {
		return nil, false, err
	}
	if !hasOpenShellRuntimeSignals(details) {
		return nil, false, nil
	}
	if ClassifyRuntime(details).Mode != RuntimeModeConfined {
		return nil, true, errors.New("native removal refuses mixed or incomplete runtime evidence")
	}
	r, err := a.prepareNativeContainerRemoval(ctx, name, details.ID, force)
	return r, true, err
}

// ContainerID is the exact container this removal was prepared for.
func (r *NativeContainerRemoval) ContainerID() string {
	if r == nil {
		return ""
	}
	return r.cid
}

// DescribeBoxRemovalAdmission says what an admission refusal left alone, for
// destroy and recreate. Recreate may already have saved settings or prepared
// account storage, so only the container, session and forwards are named.
// Any other error is returned as it is.
func DescribeBoxRemovalAdmission(err error) error {
	var admission *RemovalAdmissionRefusal
	if !errors.As(err, &admission) {
		return err
	}
	return describeRemovalAdmission(admission.Box, err)
}

func describeRemovalAdmission(name string, refusal error) error {
	text := "%w. Box %s was not removed; its container, session and port forwards were not touched"
	var bound *openshell.RemovalInventoryBound
	if errors.As(refusal, &bound) {
		text += ". This version of yoloctl has no command that removes it"
	}
	return fmt.Errorf(text, refusal, name)
}
