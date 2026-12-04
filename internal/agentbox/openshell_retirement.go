package agentbox

import (
	"context"
	"fmt"
	"sync"
)

// NativeRetirement is one native stop that completed its whole sequence for
// one exact run: ownership checks, the engine stop and its inactive
// acknowledgement, namespace retirement where the run had one, and endpoint
// removal. Only that stop constructs it; a zero value retires nothing. It is
// never stored: box restart hands it to its own start, which then acts only
// on this run. That start skips its second retirement when the run it
// observes inactive is exactly this one, and refuses any other run before any
// effect.
type NativeRetirement struct {
	run *nativeRetiredRun
}

type nativeRetirementKey struct{}

// nativeRetirementSlot is read once: the first native start of the operation
// takes the retirement, so no later start in it can use it.
type nativeRetirementSlot struct {
	mu      sync.Mutex
	retired *NativeRetirement
}

// WithNativeRetirement carries a restart's completed stop to the start of the
// same operation. A nil or zero retirement carries nothing.
func WithNativeRetirement(ctx context.Context, r *NativeRetirement) context.Context {
	if !r.present() {
		return ctx
	}
	return context.WithValue(ctx, nativeRetirementKey{}, &nativeRetirementSlot{retired: r})
}

// present reports a retirement the stop actually completed.
func (r *NativeRetirement) present() bool { return r != nil && r.run != nil }

// HasNativeRetirement reports that ctx carries a restart's completed stop
// that its start has not taken yet: that start then acts only on the
// retired run.
func HasNativeRetirement(ctx context.Context) bool { return peekNativeRetirement(ctx).present() }

// RestartTargetChanged is the restart's refusal when its start finds another
// run behind the box's name than the one its stop retired: replaced, removed
// or launched again since. The restart then changes nothing more; the remedy
// starts the box as it is now.
func RestartTargetChanged(space, name string) error {
	return restartTargetChanged(space, name, "changed (its container was replaced or launched again)", false)
}

func restartTargetChanged(space, name, what string, running bool) error {
	verb := "start"
	if running {
		verb = "restart"
	}
	return fmt.Errorf("box %s %s after this restart stopped it, so the restart changed nothing more; to %s it as it is now: yoloctl box %s %s --space %s",
		name, what, verb, verb, name, space)
}

// peekNativeRetirement returns the operation's retirement without taking it.
func peekNativeRetirement(ctx context.Context) *NativeRetirement {
	slot, _ := ctx.Value(nativeRetirementKey{}).(*nativeRetirementSlot)
	if slot == nil {
		return nil
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	return slot.retired
}

// takeNativeRetirement returns the operation's completed retirement, once.
func takeNativeRetirement(ctx context.Context) *NativeRetirement {
	slot, _ := ctx.Value(nativeRetirementKey{}).(*nativeRetirementSlot)
	if slot == nil {
		return nil
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	r := slot.retired
	slot.retired = nil
	return r
}
