package agentbox

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/resources"
)

func TestNativeCreateRouteDoesNotFallBackToLegacyAfterQualificationRefusal(t *testing.T) {
	c, _, release := nativeContainerPlanFixture(t)
	client, log := nativeImageClientFixture(t, "[]", 97)
	a := (LiveApplier{Client: client}).WithNativeCreationRelease(release, nil)
	selections := 0
	ctx := agentboximage.WithPreparedImage(t.Context(), func(context.Context, agentboximage.PreparedContext) (agentboximage.RuntimeImage, bool, error) {
		selections++
		return agentboximage.RuntimeImage{Reference: "sha256:" + strings.Repeat("a", 64)}, true, nil
	})
	err := a.Create(ctx, c, []byte("desired policy"))
	if !errors.Is(err, errNativeInfrastructure) || selections != 0 {
		t.Fatal("ordinary create failed to select native qualification", err, selections)
	}
	if raw, readErr := os.ReadFile(log); !errors.Is(readErr, os.ErrNotExist) || len(raw) != 0 {
		t.Fatal("native refusal staged legacy policy, ran a container or retried", string(raw), readErr)
	}
}

func TestNativeCreateSelectionPreservesPrivilegedGuardBeforeImageSelection(t *testing.T) {
	c, _, release := nativeContainerPlanFixture(t)
	c.Privileged = true
	want := errors.New("privileged endpoint not qualified")
	old := InspectEndpointBinaryFn
	t.Cleanup(func() { InspectEndpointBinaryFn = old })
	InspectEndpointBinaryFn = func(context.Context, *container.Client) (EndpointBinary, error) {
		return EndpointBinary{}, want
	}
	ctx := agentboximage.WithPreparedImage(t.Context(), func(context.Context, agentboximage.PreparedContext) (agentboximage.RuntimeImage, bool, error) {
		t.Fatal("privileged guard ran after image/native setup")
		return agentboximage.RuntimeImage{}, true, nil
	})
	a := (LiveApplier{}).WithNativeCreationRelease(release, nil)
	if err := a.Create(ctx, c, nil); !errors.Is(err, want) {
		t.Fatal("native selection bypassed privileged endpoint guard", err)
	}
}

func TestPrivilegedReplacementStaysUnstartedUntilExplicitStart(t *testing.T) {
	cfg, _, _ := nativeContainerPlanFixture(t)
	cfg.Privileged = true
	endpoint := EndpointBinary{SHA256: strings.Repeat("b", 64)}
	old := InspectEndpointBinaryFn
	t.Cleanup(func() { InspectEndpointBinaryFn = old })
	InspectEndpointBinaryFn = func(context.Context, *container.Client) (EndpointBinary, error) {
		return endpoint, nil
	}
	id, image := strings.Repeat("d", 64), "sha256:"+strings.Repeat("a", 64)
	opts, err := buildRunOptions(cfg, image, &endpoint)
	if err != nil {
		t.Fatal(err)
	}
	mounts := make([]map[string]any, 0, len(opts.Mounts))
	for _, mount := range opts.Mounts {
		mounts = append(mounts, map[string]any{"Source": mount.Source, "Destination": mount.Destination, "RW": !mount.ReadOnly})
	}
	mountPlaces, clearPlaces := container.MountPlacesFn, container.ClearPlacesFn
	t.Cleanup(func() { container.MountPlacesFn, container.ClearPlacesFn = mountPlaces, clearPlaces })
	container.MountPlacesFn = func(context.Context, string, []container.Place, func(container.Place) bool) error { return nil }
	container.ClearPlacesFn = func(string) error { return nil }
	client, log := nativeImageClientFixture(t, "[]", 0)
	root := filepath.Dir(log)
	for _, running := range []bool{false, true} {
		name := "created.json"
		state := map[string]any{"Status": "created", "Running": false, "Pid": 0, "StartedAt": ""}
		if running {
			name = "running.json"
			state = map[string]any{"Status": "running", "Running": true, "Pid": 423, "StartedAt": "2026-12-15T12:00:00Z"}
		}
		raw, err := json.Marshal([]any{map[string]any{
			"Id": id, "Name": cfg.Name, "State": state, "Config": map[string]any{"Labels": opts.Labels},
			"HostConfig": map[string]any{"Privileged": true}, "Mounts": mounts, "Path": opts.Command[0], "Args": opts.Command[1:],
		}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("YOLOCTL_TEST_STOPPED_ID", id)
	budget, err := resources.Workloads(4 * resources.GiB)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("YOLOCTL_TEST_STOPPED_POOL", strconv.FormatUint(budget.Max, 10))
	script := `#!/bin/sh
set -eu
cd "$YOLOCTL_IMAGE_PREFLIGHT_FIXTURE"
case "$*" in
    *'sudo mkdir -p '*|*'sudo chmod '*) ;;
    *'sudo tee '*) cat >/dev/null ;;
    *'cat /sys/fs/cgroup/'*) printf '%s\nmax\n0\nMemTotal: 4194304 kB\nMemAvailable: 100 kB\n' "$YOLOCTL_TEST_STOPPED_POOL" ;;
    *'nerdctl '*'create '*) printf 'create\n' >> commands.log; printf '%s\n' "$YOLOCTL_TEST_STOPPED_ID" ;;
    *'nerdctl inspect '*) if [ -f started ]; then cat running.json; else cat created.json; fi ;;
    *"nerdctl start $YOLOCTL_TEST_STOPPED_ID") printf 'start\n' >> commands.log; touch started ;;
    *) exit 91 ;;
esac
`
	if err := os.WriteFile(filepath.Join(root, "limactl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx := agentboximage.WithPreparedImage(t.Context(), func(context.Context, agentboximage.PreparedContext) (agentboximage.RuntimeImage, bool, error) {
		return agentboximage.RuntimeImage{Reference: image}, true, nil
	})
	applier := LiveApplier{Client: client}
	if err := applier.PreflightRecreate(ctx, cfg, nil); err != nil {
		t.Fatal(err)
	}
	if err := applier.Create(WithStoppedCreation(ctx), cfg, nil); err != nil {
		t.Fatal(err)
	}
	if steps, err := os.ReadFile(log); err != nil || string(steps) != "create\n" {
		t.Fatalf("stopped replacement invoked %q: %v", steps, err)
	}
	if err := client.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	details, err := client.Inspect(ctx, id)
	if err != nil || details.ID != id || !details.Running {
		t.Fatalf("explicit start did not launch the acknowledged container: %+v, %v", details, err)
	}
	if steps, err := os.ReadFile(log); err != nil || string(steps) != "create\nstart\n" {
		t.Fatalf("explicit start steps = %q: %v", steps, err)
	}
}
