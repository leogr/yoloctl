package agentbox

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/containerd/containerd/v2/pkg/identifiers"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/openshell"
)

// nativeSweepReads are the two reads of every container the sweep compares;
// tests replace them.
type nativeSweepReads struct {
	list   func(context.Context) ([]container.Container, error)
	mounts func(context.Context) ([]container.NativeMountEntry, error)
	sweep  func(context.Context, openshell.NativeIncarnationReferences) error
}

// nativeSweepNotice reports why a sweep was skipped; tests replace it.
var nativeSweepNotice = func(text string) {
	nativeCreateCleanupNotice(fmt.Errorf("the space's unreferenced box folders were not cleaned: %s", text))
}

// sweepNativeIncarnations runs at the start of every native create of a
// box's container, before its reservation, and at the end of every destroy.
// The caller holds the space's exclusive operation lock. It fails only when
// cancelled: a read that fails or disagrees skips the sweep with a warning.
func (a LiveApplier) sweepNativeIncarnations(ctx context.Context) error {
	return runNativeSweep(ctx, nativeSweepReads{list: a.Client.ListAllFull, mounts: a.Client.NativeMountInventory, sweep: openshell.SweepUnreferencedIncarnations})
}

// SweepNativeIncarnations is the sweep that ends every destroy, with the
// box's container present or already gone.
func (a LiveApplier) SweepNativeIncarnations(ctx context.Context) error {
	return a.sweepNativeIncarnations(ctx)
}

func runNativeSweep(ctx context.Context, reads nativeSweepReads) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	skip := func(text string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		nativeSweepNotice(text)
		return nil
	}
	listed, err := reads.list(ctx)
	if err != nil {
		return skip(fmt.Sprintf("the container list failed: %v", err))
	}
	inventory, err := reads.mounts(ctx)
	if err != nil {
		return skip(fmt.Sprintf("the container mount inventory failed: %v", err))
	}
	refs, err := nativeSweepReferences(listed, inventory)
	if err != nil {
		return skip(err.Error())
	}
	return reads.sweep(ctx, refs)
}

// nativeSweepReferences joins the two reads: they must show the same
// containers by full ID. Every incarnation label and every absolute mount
// source is a reference; a label that is missing or names another folder
// does not unprotect a folder a bind still uses.
func nativeSweepReferences(listed []container.Container, inventory []container.NativeMountEntry) (openshell.NativeIncarnationReferences, error) {
	var refs openshell.NativeIncarnationReferences
	ids := map[string]bool{}
	for _, c := range listed {
		if identifiers.Validate(c.ID) != nil || ids[c.ID] {
			return refs, fmt.Errorf("the container list has an incomplete or repeated ID %q", c.ID)
		}
		ids[c.ID] = true
		if label := containerLabel(c.Labels, openshell.LabelIncarnation); label != "" {
			refs.LabelledIncarnations = append(refs.LabelledIncarnations, label)
		}
	}
	if len(inventory) != len(ids) {
		return refs, fmt.Errorf("the container list (%d) and the mount inventory (%d) show different containers", len(ids), len(inventory))
	}
	for _, entry := range inventory {
		if !ids[entry.ContainerID] {
			return refs, fmt.Errorf("the container list and the mount inventory show different containers")
		}
		delete(ids, entry.ContainerID)
		for _, m := range entry.Mounts {
			if filepath.IsAbs(m.Source) {
				refs.BindSources = append(refs.BindSources, m.Source)
			}
		}
	}
	slices.Sort(refs.LabelledIncarnations)
	refs.LabelledIncarnations = slices.Compact(refs.LabelledIncarnations)
	slices.Sort(refs.BindSources)
	refs.BindSources = slices.Compact(refs.BindSources)
	return refs, nil
}

// containerLabel reads one label from nerdctl's comma-joined summary.
func containerLabel(labels, key string) string {
	for _, field := range strings.Split(labels, ",") {
		if value, ok := strings.CutPrefix(field, key+"="); ok {
			return value
		}
	}
	return ""
}
