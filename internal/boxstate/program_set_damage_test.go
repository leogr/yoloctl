package boxstate

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
)

// A box whose reasons need a new container gets one more reason on a damaged
// copy of the box programs; its drift, plan and other reasons stay. One
// resolution asks at most once for all its boxes, and not at all when no box
// needs a new container. Case 1: an image drift is asked about although the
// box's own program bind passes.
func TestProgramSetDamageIsOneMoreReason(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, name := range []string{"fresh", "stale", "old", "fine", "policy"} {
		saveBox(t, "default", name)
	}
	r := testResolver([]container.Container{
		{Name: "stale", Status: "Up"}, {Name: "old", Status: "Up"}, {Name: "fine", Status: "Up"}, {Name: "policy", Status: "Exited (0)"},
	})
	inspect := r.InspectActual
	helper := ""
	r.InspectActual = func(ctx context.Context, cfg *agentbox.Config) (agentbox.ActualState, error) {
		a, err := inspect(ctx, cfg)
		a.BrowserMountKnown, a.BrowserMountCurrent, a.BrowserMountVerified = true, true, true
		switch cfg.Name {
		case "stale":
			a.Image = "old-image"
		case "policy":
			a.PolicyContent = []byte("old policy")
		case "fine":
			a.InstalledHelper = helper
		}
		return a, err
	}
	r.Launcher = func(_ context.Context, _, name string) (agentbox.LauncherSupport, error) {
		return agentbox.LauncherSupport{NeedsRecreate: name == "old"}, nil
	}
	calls := 0
	damage := errors.New("This VM's copy of the box programs is damaged. Run yoloctl space recreate default.")
	r.ProgramSetDamage = func(space string) error {
		calls++
		if space != "default" {
			t.Errorf("asked about space %q", space)
		}
		return damage
	}
	boxes, err := r.ResolveSpace(t.Context(), "default", FullDiff)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		drift  DriftState
		other  ReasonCode
		damage bool
	}{
		"fresh":  {DriftNeedsCreate, ReasonDriftNeedsCreate, true},
		"stale":  {DriftNeedsRecreate, ReasonDriftNeedsRecreate, true},
		"old":    {DriftInSync, ReasonLauncherRecreate, true},
		"fine":   {DriftInSync, ReasonContainerRunning, false},
		"policy": {DriftNeedsRestart, ReasonDriftNeedsRestart, false},
	}
	for _, b := range boxes {
		w := want[b.Name]
		hasOther := slices.ContainsFunc(b.Reasons, func(r Reason) bool { return r.Code == w.other })
		if b.Drift != w.drift || !hasOther || (ProgramSetDamageMessage(b.Reasons) == damage.Error()) != w.damage {
			t.Errorf("%s: drift %s, reasons %+v", b.Name, b.Drift, b.Reasons)
		}
	}
	if calls != 1 {
		t.Fatalf("one resolution asked %d times", calls)
	}
	// No box that needs a new container: nothing is asked.
	if _, err := r.ResolveNamed(t.Context(), "default", []string{"fine", "policy"}, FullDiff); err != nil || calls != 1 {
		t.Fatalf("resolution without a new container: %v, asked %d times", err, calls)
	}
	// A helper change found by the read-only view needs a new container too.
	helper = "go"
	b, err := r.ResolveOneView(t.Context(), "default", "fine", FullDiff)
	if err != nil || ProgramSetDamageMessage(b.Reasons) != damage.Error() || calls != 2 || b.ProgramSetDamage() != damage || calls != 2 {
		t.Fatalf("helper view: %v, reasons %+v, asked %d times", err, b.Reasons, calls)
	}
	// The healthy control: no reason, every other reason unchanged.
	helper = ""
	r.ProgramSetDamage = func(string) error { return nil }
	boxes, err = r.ResolveSpace(t.Context(), "default", FullDiff)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range boxes {
		if ProgramSetDamageMessage(b.Reasons) != "" || b.Drift != want[b.Name].drift {
			t.Errorf("healthy %s: drift %s, reasons %+v", b.Name, b.Drift, b.Reasons)
		}
	}
}
