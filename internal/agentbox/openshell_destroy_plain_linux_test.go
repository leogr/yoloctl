package agentbox

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/openshell"
)

// destroyFixture records every engine call and folder delete of one destroy.
func destroyFixture(calls *[]string, fail map[string]error) *nativeDestroy {
	step := func(name string) func(context.Context) error {
		return func(context.Context) error {
			*calls = append(*calls, name)
			return fail[name]
		}
	}
	var d *nativeDestroy
	d = &nativeDestroy{
		owned: step("owned"), engineStop: step("stop"), inactive: step("inactive"), engineRemove: step("rm"),
		remaining: step("remaining"), folders: step("folders"),
		// The endpoints' own storage check, inside the withdrawal, is a
		// guard, as in the live wiring.
		endpoints: func(ctx context.Context) error {
			*calls = append(*calls, "endpoints")
			return d.guarded(step("endpoint-storage"))(ctx)
		},
		notice: func(err error) { *calls = append(*calls, "notice") },
	}
	return d
}

// today is today's removal: it stops, checks the container again through
// the protocol's own guard, removes, checks storage through the protocol's
// own guard, withdraws and deletes its own files; failAt cuts it at one of
// its steps. Its guards fail through the fixture's fail map.
func today(d *nativeDestroy, calls *[]string, failAt string, fail map[string]error) func(context.Context) error {
	guard := func(name string) func(context.Context) error {
		return d.guarded(func(context.Context) error {
			*calls = append(*calls, name)
			return fail[name]
		})
	}
	return func(ctx context.Context) error {
		cut := errors.New("today's removal failed at " + failAt)
		if failAt == "inventory" {
			return cut
		}
		if err := d.stop(ctx); err != nil {
			return err
		}
		if err := guard("protocol-inactive")(ctx); err != nil {
			return err
		}
		if failAt == "retire" {
			return cut
		}
		if err := d.remove(ctx); err != nil {
			return err
		}
		if err := guard("protocol-remaining")(ctx); err != nil {
			return err
		}
		if failAt == "metadata" {
			return cut
		}
		*calls = append(*calls, "today-files")
		return d.withdraw(ctx)
	}
}

// Rows 22, 33 and 38: exactly one engine stop and one removal whichever path
// makes them; a stop or removal the engine did not confirm ends the destroy
// with no file deleted, and so does a failed check after the stop or after
// the removal (archyNino r1 (1)); any other failure goes on with the plain
// path from where it is, and the cause is warned once.
func TestNativeDestroyMakesOneStopAndOneRemovalOnEitherPath(t *testing.T) {
	lost := context.DeadlineExceeded
	refused := errors.New("removal admission refused: runtime folder entry")
	for _, tc := range []struct {
		name   string
		plain  error
		failAt string
		fail   map[string]error
		want   string
		err    bool
	}{
		{name: "today", want: "stop inactive protocol-inactive rm protocol-remaining today-files remaining endpoints endpoint-storage"},
		{name: "admission refused", plain: refused, want: "notice owned stop inactive rm remaining endpoints endpoint-storage folders"},
		{name: "inventory failed", failAt: "inventory", want: "notice owned stop inactive rm remaining endpoints endpoint-storage folders"},
		{name: "retirement failed after the stop", failAt: "retire", want: "stop inactive protocol-inactive notice rm remaining endpoints endpoint-storage folders"},
		{name: "metadata failed after the removal", failAt: "metadata", want: "stop inactive protocol-inactive rm protocol-remaining notice remaining endpoints endpoint-storage folders"},
		{name: "lost stop reply", fail: map[string]error{"stop": lost}, want: "stop", err: true},
		{name: "lost stop reply on the plain path", plain: refused, fail: map[string]error{"stop": lost}, want: "notice owned stop", err: true},
		{name: "engine removal refused", fail: map[string]error{"rm": errors.New("engine refused rm")}, want: "stop inactive protocol-inactive rm", err: true},
		{name: "engine removal refused on the plain path", plain: refused, fail: map[string]error{"rm": errors.New("engine refused rm")}, want: "notice owned stop inactive rm", err: true},
		{name: "not this box's container", plain: refused, fail: map[string]error{"owned": errors.New("binding changed")}, want: "notice owned", err: true},
		{name: "a folder delete fails", plain: refused, fail: map[string]error{"folders": errors.New("unlink x: operation not permitted")}, want: "notice owned stop inactive rm remaining endpoints endpoint-storage folders", err: true},
		{name: "inactive check fails after a confirmed stop", fail: map[string]error{"inactive": errors.New("still running")}, want: "stop inactive", err: true},
		{name: "inactive check fails after a confirmed stop on the plain path", plain: refused, fail: map[string]error{"inactive": errors.New("still running")}, want: "notice owned stop inactive", err: true},
		{name: "storage fails after the removal", fail: map[string]error{"remaining": errors.New("storage changed")}, want: "stop inactive protocol-inactive rm protocol-remaining today-files remaining", err: true},
		// archyNino r2: the protocol's own second inactivity check fails
		// after the first passed: no rm, no plain path.
		{name: "the protocol's inactivity check fails after the first passed", fail: map[string]error{"protocol-inactive": errors.New("container identity changed")}, want: "stop inactive protocol-inactive", err: true},
		// archyNino r2: the protocol's storage guard after the rm fails
		// once: nothing runs after it.
		// archyNino r3: storage passes right after the rm and fails inside
		// the endpoints' withdrawal: no folder is deleted, no fallback.
		{name: "storage fails inside the withdrawal", fail: map[string]error{"endpoint-storage": errors.New("storage changed")}, want: "stop inactive protocol-inactive rm protocol-remaining today-files remaining endpoints endpoint-storage", err: true},
		{name: "storage fails inside the withdrawal on the plain path", plain: refused, fail: map[string]error{"endpoint-storage": errors.New("storage changed")}, want: "notice owned stop inactive rm remaining endpoints endpoint-storage", err: true},
		{name: "the protocol's storage guard fails once after the removal", fail: map[string]error{"protocol-remaining": errors.New("storage changed")}, want: "stop inactive protocol-inactive rm protocol-remaining", err: true},
		{name: "storage fails after the removal on the plain path", plain: refused, fail: map[string]error{"remaining": errors.New("storage changed")}, want: "notice owned stop inactive rm remaining", err: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			d := destroyFixture(&calls, tc.fail)
			err := d.run(t.Context(), tc.plain, today(d, &calls, tc.failAt, tc.fail))
			got := strings.Join(calls, " ")
			if got != tc.want || (err != nil) != tc.err {
				t.Fatalf("calls %q, err %v; want %q, error %t", got, err, tc.want, tc.err)
			}
			if strings.Count(got, "stop") > 1 || strings.Count(got, "rm") > 1 || strings.Count(got, "notice") > 1 {
				t.Fatal("a second engine stop, removal or warning", got)
			}
		})
	}
}

// A cancelled destroy ends where it is.
func TestNativeDestroyCancelledEndsWithoutThePlainPath(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	var calls []string
	d := destroyFixture(&calls, nil)
	err := d.run(ctx, nil, func(context.Context) error { cancel(); return context.Canceled })
	if !errors.Is(err, context.Canceled) || len(calls) != 0 {
		t.Fatal("a cancelled destroy went on", calls, err)
	}
}

func sweepContainer(id, labels string) container.Container {
	return container.Container{ID: strings.Repeat(id, 64), Labels: labels}
}

// Rows 41 and 43: the sweep runs only on two reads that show the same
// containers; a label and every absolute mount source are references, also
// of a stopped container without its label.
func TestNativeSweepComparesTheTwoReads(t *testing.T) {
	inc := "0123456789abcdef"
	listed := []container.Container{
		sweepContainer("a", "nerdctl/name=coder,"+openshell.LabelIncarnation+"="+inc+",yoloctl.kind=agentbox"),
		sweepContainer("b", ""),
	}
	inventory := []container.NativeMountEntry{
		{ContainerID: strings.Repeat("a", 64), Mounts: []container.NativeMount{{Type: "bind", Source: "/var/lib/x/containers/" + inc}, {Type: "proc", Source: "proc"}}},
		{ContainerID: strings.Repeat("b", 64), Mounts: []container.NativeMount{{Type: "bind", Source: "/var/lib/x/containers/fedcba9876543210/generations"}}},
	}
	// Keep the bind source even when an unlabelled BuildKit executor has a
	// different full identifier format than the retained box beside it.
	buildID := "0tk329eehy2mkaxbroovfu8hk"
	mixedList := slices.Clone(listed)
	mixedList[1].ID = buildID
	mixedInventory := slices.Clone(inventory)
	mixedInventory[1].ContainerID = buildID
	failure := errors.New("engine unavailable")
	for _, tc := range []struct {
		name      string
		listed    []container.Container
		listErr   error
		inventory []container.NativeMountEntry
		mountErr  error
		swept     bool
	}{
		{name: "same containers", listed: listed, inventory: inventory, swept: true},
		{name: "full BuildKit ID retains its mounted folder", listed: mixedList, inventory: mixedInventory, swept: true},
		{name: "failed list", listErr: failure, inventory: inventory},
		{name: "failed mount inventory", listed: listed, mountErr: failure},
		{name: "one container more in the list", listed: append(slices.Clone(listed), sweepContainer("c", "")), inventory: inventory},
		{name: "another container in the inventory", listed: listed, inventory: []container.NativeMountEntry{inventory[0], {ContainerID: strings.Repeat("c", 64)}}},
		{name: "a truncated ID", listed: []container.Container{{ID: "aaaaaaaaaaaa"}}, inventory: inventory[:1]},
		{name: "invalid containerd ID", listed: []container.Container{{ID: "../outside"}}, inventory: []container.NativeMountEntry{{ContainerID: "../outside"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var notices []string
			old := nativeSweepNotice
			nativeSweepNotice = func(text string) { notices = append(notices, text) }
			defer func() { nativeSweepNotice = old }()
			var refs *openshell.NativeIncarnationReferences
			err := runNativeSweep(t.Context(), nativeSweepReads{
				list:   func(context.Context) ([]container.Container, error) { return tc.listed, tc.listErr },
				mounts: func(context.Context) ([]container.NativeMountEntry, error) { return tc.inventory, tc.mountErr },
				sweep: func(_ context.Context, r openshell.NativeIncarnationReferences) error {
					refs = &r
					return nil
				},
			})
			if err != nil || (refs != nil) != tc.swept || tc.swept == (len(notices) == 1) {
				t.Fatal("the sweep ran on reads that differ, or skipped without one warning", err, refs, notices)
			}
			if tc.swept && (!slices.Equal(refs.LabelledIncarnations, []string{inc}) || !slices.Equal(refs.BindSources, []string{"/var/lib/x/containers/" + inc, "/var/lib/x/containers/fedcba9876543210/generations"})) {
				t.Fatal("references lost a label or a bind source", refs)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := runNativeSweep(ctx, nativeSweepReads{}); !errors.Is(err, context.Canceled) {
		t.Fatal("a cancelled create went on", err)
	}
}
