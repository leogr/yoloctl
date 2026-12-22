package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/capabilities"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/trigger"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/spf13/cobra"
)

// execCmd runs a freshly-constructed command with the given stdin + args,
// capturing stdout/stderr/error. Mirrors execAccount in account_cmd_test.go.
func execCmd(t *testing.T, cmd *cobra.Command, stdin string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	defer bindCLITestLogger(t, &errBuf)()
	cmd.SetOut(&outBuf)
	cmd.SetErr(&errBuf)
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetArgs(args)
	err = cmd.Execute()
	return outBuf.String(), errBuf.String(), err
}

// TestCapabilityCatalogLs: `capability ls` lists both built-in and custom
// items, tagging each with its source.
func TestCapabilityCatalogLs(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	// Add a custom capability by copying a built-in.
	if _, _, err := execCmd(t, newCapabilityCmd(), "", "copy", "network.github", "network.mine"); err != nil {
		t.Fatalf("copy: %v", err)
	}
	out, _, err := execCmd(t, newCapabilityCmd(), "", "ls")
	if err != nil {
		t.Fatalf("ls: %v", err)
	}
	if !strings.Contains(out, "network.github") || !strings.Contains(out, "(built-in)") {
		t.Errorf("ls output missing built-in capability:\n%s", out)
	}
	if !strings.Contains(out, "network.mine") || !strings.Contains(out, "(custom)") {
		t.Errorf("ls output missing custom capability:\n%s", out)
	}
}

func TestCapabilityCatalogShowsEncodedSlashGrant(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	out, _, err := execCmd(t, newCapabilityCmd(), "", "show", "network.opencode")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "registry.npmjs.org ports=[443] allow_encoded_slash=true") || strings.Count(out, "allow_encoded_slash") != 1 {
		t.Fatalf("show lost or broadened the registry parsing permission: %s", out)
	}
	out, _, err = execCmd(t, newCapabilityCmd(), "", "show", "network.opencode", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Network []struct {
			Endpoints []struct {
				Host              string `json:"host"`
				AllowEncodedSlash bool   `json:"allow_encoded_slash"`
			} `json:"endpoints"`
		} `json:"network"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	var allowed []string
	for _, grant := range doc.Network {
		for _, endpoint := range grant.Endpoints {
			if endpoint.AllowEncodedSlash {
				allowed = append(allowed, endpoint.Host)
			}
		}
	}
	if len(allowed) != 1 || allowed[0] != "registry.npmjs.org" {
		t.Fatalf("JSON show lost or broadened the registry parsing permission: %s", out)
	}
}

// TestCapabilityCatalogCopyThenLookup: `capability copy` of a built-in writes a
// custom item the registry then loads (the grants shape round-trips).
func TestCapabilityCatalogCopyThenLookup(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if _, _, err := execCmd(t, newCapabilityCmd(), "", "copy", "network.github", "network.mygh"); err != nil {
		t.Fatalf("copy: %v", err)
	}
	got, err := capabilities.Lookup("network.mygh")
	if err != nil {
		t.Fatalf("Lookup copied capability: %v", err)
	}
	if capabilities.IsBuiltin("network.mygh") {
		t.Error("copy must produce a custom capability")
	}
	want := []capabilities.NetworkGrant{
		{
			PolicyName: "mygh-0",
			Endpoints: []capabilities.Endpoint{
				{Host: "github.com", Ports: []int{443}},
				{Host: "*.github.com", Ports: []int{443}},
				{Host: "*.githubusercontent.com", Ports: []int{443}},
			},
			Binaries: []string{"/usr/bin/git", "/usr/bin/gh"},
		},
		{
			PolicyName: "mygh-1",
			Endpoints:  []capabilities.Endpoint{{Host: "productionresultssa*.blob.core.windows.net", Ports: []int{443}}},
			Binaries:   []string{"/usr/bin/gh"},
		},
	}
	if !reflect.DeepEqual(got.Network, want) {
		t.Errorf("copied capability network = %+v, want %+v", got.Network, want)
	}
	// Re-copying onto an existing custom name is rejected.
	if _, _, err := execCmd(t, newCapabilityCmd(), "", "copy", "network.github", "network.mygh"); err == nil {
		t.Error("copy onto an existing custom name should be rejected")
	}
	// Copying onto a built-in name is rejected.
	if _, _, err := execCmd(t, newCapabilityCmd(), "", "copy", "network.github", "network.openai"); err == nil {
		t.Error("copy onto a built-in name should be rejected")
	}
}

// TestCapabilityCatalogPTYAllocate: the fs.pty.allocate built-in is listed,
// `show` prints its exact filesystem grants, and `copy` round-trips it through
// the high-level grants.pty.allocate authoring kind (a filesystem grant with no
// authoring representation would make `copy` fail with "no representable
// grants").
func TestCapabilityCatalogPTYAllocate(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	out, _, err := execCmd(t, newCapabilityCmd(), "", "ls")
	if err != nil {
		t.Fatalf("ls: %v", err)
	}
	if !strings.Contains(out, capabilities.PTYAllocateCapability) {
		t.Errorf("ls output missing %s:\n%s", capabilities.PTYAllocateCapability, out)
	}
	out, _, err = execCmd(t, newCapabilityCmd(), "", "show", capabilities.PTYAllocateCapability)
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	for _, want := range []string{"built-in", "/dev/pts (read_write)", "/dev/tty (read_write)"} {
		if !strings.Contains(out, want) {
			t.Errorf("show output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "/dev/ptmx") {
		t.Errorf("show output must not grant /dev/ptmx:\n%s", out)
	}
	if _, _, err := execCmd(t, newCapabilityCmd(), "", "copy", capabilities.PTYAllocateCapability, "my.pty"); err != nil {
		t.Fatalf("copy: %v", err)
	}
	got, err := capabilities.Lookup("my.pty")
	if err != nil {
		t.Fatalf("Lookup copied capability: %v", err)
	}
	if len(got.Filesystem) != 2 || got.Filesystem[0].Path != "/dev/pts" || got.Filesystem[1].Path != "/dev/tty" {
		t.Errorf("copied capability filesystem = %+v, want /dev/pts + /dev/tty", got.Filesystem)
	}
}

// TestCapabilityCatalogEditDestroyRejectBuiltin: edit/destroy refuse a built-in
// NAME with a copy-first hint.
func TestCapabilityCatalogEditDestroyRejectBuiltin(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	_, _, err := execCmd(t, newCapabilityCmd(), "", "edit", "network.github")
	if err == nil || !strings.Contains(err.Error(), "built-in") {
		t.Errorf("edit of a built-in should be rejected mentioning built-in, got %v", err)
	}
	_, _, err = execCmd(t, newCapabilityCmd(), "", "destroy", "network.github")
	if err == nil || !strings.Contains(err.Error(), "built-in") {
		t.Errorf("destroy of a built-in should be rejected mentioning built-in, got %v", err)
	}
}

// TestCapabilityCatalogDestroyCustom: `destroy --force` removes a custom capability.
func TestCapabilityCatalogDestroyCustom(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if _, _, err := execCmd(t, newCapabilityCmd(), "", "copy", "network.github", "network.tmp"); err != nil {
		t.Fatalf("copy: %v", err)
	}
	if _, _, err := execCmd(t, newCapabilityCmd(), "", "destroy", "--force", "network.tmp"); err != nil {
		t.Fatalf("destroy --force: %v", err)
	}
	if _, err := capabilities.Lookup("network.tmp"); err == nil {
		t.Error("capability should be gone after destroy")
	}
	// Destroying an unknown custom item errors.
	if _, _, err := execCmd(t, newCapabilityCmd(), "", "destroy", "--force", "network.tmp"); err == nil {
		t.Error("destroy of a missing custom capability should error")
	}
}

// TestFeatureCatalogCopyAndDestroy: a built-in feature copies to a custom item
// that Lookup loads, then destroy removes it; edit/destroy reject built-ins.
func TestFeatureCatalogCopyAndDestroy(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if _, _, err := execCmd(t, newFeatureCmd(), "", "copy", "claude", "my-claude"); err != nil {
		t.Fatalf("copy: %v", err)
	}
	got, err := features.Lookup("my-claude")
	if err != nil {
		t.Fatalf("Lookup copied feature: %v", err)
	}
	if got.Install == nil || got.Install.Kind != features.InstallNpm {
		t.Errorf("copied feature install = %+v, want npm", got.Install)
	}

	// ls shows both.
	out, _, err := execCmd(t, newFeatureCmd(), "", "ls")
	if err != nil {
		t.Fatalf("ls: %v", err)
	}
	if !strings.Contains(out, "github\t(built-in)") || !strings.Contains(out, "my-claude\t(custom)") {
		t.Errorf("feature ls missing built-in/custom rows:\n%s", out)
	}

	// edit/destroy reject built-ins.
	if _, _, err := execCmd(t, newFeatureCmd(), "", "edit", "github"); err == nil {
		t.Error("edit of a built-in feature should be rejected")
	}
	if _, _, err := execCmd(t, newFeatureCmd(), "", "destroy", "github"); err == nil {
		t.Error("destroy of a built-in feature should be rejected")
	}

	// destroy the custom one.
	if _, _, err := execCmd(t, newFeatureCmd(), "", "destroy", "--force", "my-claude"); err != nil {
		t.Fatalf("destroy custom: %v", err)
	}
	if _, err := features.Lookup("my-claude"); err == nil {
		t.Error("feature should be gone after destroy")
	}
}

// TestFeatureCatalogShow: `feature show` works for a built-in.
func TestFeatureCatalogShow(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	out, _, err := execCmd(t, newFeatureCmd(), "", "show", "github")
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	if !strings.Contains(out, "github") || !strings.Contains(out, "built-in") {
		t.Errorf("feature show output unexpected:\n%s", out)
	}
	if !strings.Contains(out, "network.github") {
		t.Errorf("feature show should list the required capability:\n%s", out)
	}
}

// TestAgentCatalogViaAgentCmd: the agent catalog verbs hang off `agent` and
// behave the same (ls shows embedded built-ins; copy makes a custom;
// edit/destroy reject built-ins).
func TestAgentCatalogViaAgentCmd(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// ls includes the built-in agents.
	out, _, err := execCmd(t, newAgentCmd(), "", "ls")
	if err != nil {
		t.Fatalf("agent ls: %v", err)
	}
	if !strings.Contains(out, "claude\t(built-in)") || !strings.Contains(out, "codex\t(built-in)") {
		t.Errorf("agent ls missing built-ins:\n%s", out)
	}

	// copy a built-in to a custom name; it then resolves and is not built-in.
	if _, _, err := execCmd(t, newAgentCmd(), "", "copy", "claude", "my-claude"); err != nil {
		t.Fatalf("agent copy: %v", err)
	}
	out, _, err = execCmd(t, newAgentCmd(), "", "ls")
	if err != nil {
		t.Fatalf("agent ls: %v", err)
	}
	if !strings.Contains(out, "my-claude\t(custom)") {
		t.Errorf("agent ls missing the custom copy:\n%s", out)
	}

	// edit/destroy reject the built-in.
	if _, _, err := execCmd(t, newAgentCmd(), "", "edit", "claude"); err == nil {
		t.Error("agent edit of a built-in should be rejected")
	}
	if _, _, err := execCmd(t, newAgentCmd(), "", "destroy", "claude"); err == nil {
		t.Error("agent destroy of a built-in should be rejected")
	}

	// destroy the custom one.
	if _, _, err := execCmd(t, newAgentCmd(), "", "destroy", "--force", "my-claude"); err != nil {
		t.Fatalf("agent destroy custom: %v", err)
	}
	out, _, err = execCmd(t, newAgentCmd(), "", "ls")
	if err != nil {
		t.Fatalf("agent ls: %v", err)
	}
	if strings.Contains(out, "my-claude") {
		t.Errorf("custom agent should be gone after destroy:\n%s", out)
	}
}

// TestAgentCopyKeepsTheWholeProfile: a copy of each built-in keeps every
// field, its adapter included, under its own name, and selects the same
// built-in behaviour as its source.
func TestAgentCopyKeepsTheWholeProfile(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	names, err := agentprofile.BuiltinNames()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		copyName := name + "-local"
		if _, _, err := execCmd(t, newAgentCmd(), "", "copy", name, copyName); err != nil {
			t.Fatalf("agent copy %s %s: %v", name, copyName, err)
		}
		custom, err := agentprofile.Lookup(copyName)
		if err != nil {
			t.Fatalf("reload %s: %v", copyName, err)
		}
		stock, err := agentprofile.Lookup(name)
		if err != nil {
			t.Fatalf("reload %s: %v", name, err)
		}
		if custom.Adapter != name || agentprofile.AdapterOf(copyName) != name {
			t.Fatalf("%s: adapter %q, resolved %q; want %q", copyName, custom.Adapter, agentprofile.AdapterOf(copyName), name)
		}
		custom.Name = stock.Name
		if !reflect.DeepEqual(custom, stock) {
			t.Fatalf("%s differs from %s apart from its name:\n%+v\n%+v", copyName, name, custom, stock)
		}
		if agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(copyName)) != agentprofile.BuiltinRecipeAdapter(name) ||
			agentprofile.BuiltinTeamAdapter(agentprofile.AdapterOf(copyName)) != agentprofile.BuiltinTeamAdapter(name) ||
			agentprofile.BuiltinAIRCResume(agentprofile.AdapterOf(copyName)) != agentprofile.BuiltinAIRCResume(name) ||
			agentprofile.ModelAdapterFor(agentprofile.AdapterOf(copyName)) != agentprofile.ModelAdapterFor(name) {
			t.Fatalf("%s does not select %s's built-in behaviour", copyName, name)
		}
	}
	custom, err := agentprofile.Lookup("pi-local")
	if err != nil {
		t.Fatal(err)
	}
	if custom.Session == nil || !custom.Session.Resumes() {
		t.Fatal("a Pi copy lost its holder session")
	}
	if got := custom.HolderFailure.Category(agentprofile.PiHolderFailureSource, "anthropic_refusal", ""); got != "policy_refusal" {
		t.Fatalf("Pi copy refusal category = %q", got)
	}
	custom.Adapter = ""
	if err := custom.Validate(); err == nil || !strings.Contains(err.Error(), "holder_failure") {
		t.Fatalf("a Pi copy without its adapter must name holder_failure: %v", err)
	}
}

// Fixtures for the destroy reference guard. The box lives in a bundle without
// a space.yaml: the scan walks box manifests, not space configs.
const (
	refCapability = "network.tmp"
	refFeature    = "my-gh"
	refAgent      = "my-agent"
)

func seedRefCapability(t *testing.T) {
	t.Helper()
	if _, _, err := execCmd(t, newCapabilityCmd(), "", "copy", "network.github", refCapability); err != nil {
		t.Fatalf("seed capability: %v", err)
	}
}

func seedRefFeature(t *testing.T, requires ...string) {
	t.Helper()
	f, err := features.Lookup("github")
	if err != nil {
		t.Fatalf("lookup github feature: %v", err)
	}
	f.Name = refFeature
	f.RequiresCapabilities = requires
	if err := features.SaveUser(f); err != nil {
		t.Fatalf("seed feature: %v", err)
	}
}

func seedRefAgent(t *testing.T, requires ...string) {
	t.Helper()
	p, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatalf("lookup claude agent: %v", err)
	}
	p.Name = refAgent
	p.RequiresFeatures = requires
	// Its reporter must be required too; this custom agent declares none.
	p.Session.Observe = nil
	if err := p.Save(); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
}

func seedRefRecipe(t *testing.T) {
	t.Helper()
	if _, _, err := execCmd(t, newRecipeCmd(), "", "copy", "workdir-changes", "my-changes"); err != nil {
		t.Fatalf("seed recipe: %v", err)
	}
}

// refSpace is one configured space whose controller tells its boxes, or that
// is stopped, or whose controller does not answer, or whose start record
// cannot be read.
type refSpace struct {
	name             string
	stopped, mute    bool
	unreadable       bool
	features, grants []string
	agent, invalid   string
	triggers         trigger.List
}

// seedRefSpaces configures spaces as the host sees them: only the start record
// is below the config folder, the declarations come from the controller. The
// fixture's own space is one more, with a box that names nothing.
func seedRefSpaces(t *testing.T, spaces ...refSpace) {
	t.Helper()
	first := imageUpdateFixture(t)
	identity, err := controller.ExecutableIdentity()
	if err != nil {
		t.Fatal(err)
	}
	first.Bundle = identity
	if err := first.Save(); err != nil {
		t.Fatal(err)
	}
	byName := map[string]refSpace{}
	for i, space := range spaces {
		boot := *first
		boot.Name, boot.DiskID = space.name, strings.Repeat(strconv.Itoa(i+2), 32)
		if err := boot.Save(); err != nil {
			t.Fatal(err)
		}
		byName[space.name] = space
		if space.unreadable {
			path, err := layout.SpaceConfigPath(space.name)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			// A link to itself fails every lookup, for root too.
			if err := os.Symlink(filepath.Base(path), path); err != nil {
				t.Fatal(err)
			}
		}
	}
	lookup, call := controllerSpaceLookup, callControllerView
	t.Cleanup(func() { controllerSpaceLookup, callControllerView = lookup, call })
	controllerSpaceLookup = func(_ context.Context, name string) (vmhost.Instance, bool, error) {
		if byName[name].stopped {
			return vmhost.Instance{Name: name, Status: "Stopped"}, true, nil
		}
		return vmhost.Instance{Name: name, Status: "Running"}, true, nil
	}
	callControllerView = func(_ context.Context, boot *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
		if req.Method != "box.inventory" {
			t.Errorf("unexpected request %s", req.Method)
		}
		space := byName[boot.Name]
		if space.mute {
			return errors.New("no answer")
		}
		view := controllerBoxView{State: boxstate.Box{Space: boot.Name, Name: "coder", Declaration: boxstate.DeclarationDeclared}}
		if space.invalid != "" {
			view.State.Declaration, view.State.ConfigError = boxstate.DeclarationInvalid, space.invalid
		} else {
			view.Config = &agentbox.Config{Name: "coder", Space: boot.Name, Agent: space.agent, Features: space.features, Capabilities: space.grants, Triggers: space.triggers}
		}
		return json.NewEncoder(streams.Out).Encode([]controllerBoxView{view})
	}
}

// A custom catalog item that something still names is not destroyed: the
// dangling name would make every box that reaches it fail to compose its
// policy, and the manifest save guard would then refuse any `box set` that does
// not also remove it. Same rule as `account destroy`: name the referrers,
// refuse, and let --force override.
func TestCatalogDestroyRefusesWhileReferenced(t *testing.T) {
	for _, tc := range []struct {
		name     string
		cmd      func() *cobra.Command
		item     string
		seed     func(t *testing.T)
		referrer string
	}{
		{"capability granted by a box", newCapabilityCmd, refCapability, func(t *testing.T) {
			seedRefSpaces(t, refSpace{name: "lab"}, refSpace{name: "prod", grants: []string{refCapability}})
			seedRefCapability(t)
		}, "box prod/coder"},
		{"capability required by a custom feature", newCapabilityCmd, refCapability, func(t *testing.T) {
			seedRefCapability(t)
			seedRefFeature(t, refCapability)
		}, "feature " + refFeature},
		{"feature declared by a box", newFeatureCmd, refFeature, func(t *testing.T) {
			seedRefSpaces(t, refSpace{name: "lab"}, refSpace{name: "prod", features: []string{refFeature}})
			seedRefFeature(t)
		}, "box prod/coder"},
		{"feature declared by a box, another space stopped", newFeatureCmd, refFeature, func(t *testing.T) {
			seedRefSpaces(t, refSpace{name: "lab", stopped: true}, refSpace{name: "prod", features: []string{refFeature}})
			seedRefFeature(t)
		}, "box prod/coder"},
		{"feature required by a custom agent", newFeatureCmd, refFeature, func(t *testing.T) {
			seedRefFeature(t)
			seedRefAgent(t, refFeature)
		}, "agent " + refAgent},
		{"agent selected by a box", newAgentCmd, refAgent, func(t *testing.T) {
			seedRefSpaces(t, refSpace{name: "lab"}, refSpace{name: "prod", agent: refAgent})
			seedRefAgent(t)
		}, "box prod/coder"},
		{"recipe run by a box's trigger", newRecipeCmd, "my-changes", func(t *testing.T) {
			seedRefSpaces(t, refSpace{name: "lab"}, refSpace{name: "prod", triggers: trigger.List{{Name: "changes", On: trigger.BoxStarted, Run: trigger.Action{Recipe: "my-changes"}}}})
			seedRefRecipe(t)
		}, "box prod/coder"},
		{"recipe named in a trigger's command", newRecipeCmd, "my-changes", func(t *testing.T) {
			seedRefSpaces(t, refSpace{name: "lab"}, refSpace{name: "prod", triggers: trigger.List{
				{Name: "changes", On: trigger.BoxStarted, Run: trigger.Action{Command: []string{"recipe", "run", "my-changes", "coder"}}},
			}})
			seedRefRecipe(t)
		}, "box prod/coder"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			tc.seed(t)

			// Confirmed at the prompt, yet refused: the references decide.
			_, errOut, err := execCmd(t, tc.cmd(), "y\n", "destroy", tc.item)
			if err == nil {
				t.Fatal("destroy should refuse while the item is still named")
			}
			if !IsUserError(err) {
				t.Errorf("error %q must be a user error (exit 1)", err)
			}
			if !strings.Contains(errOut, tc.referrer) {
				t.Errorf("stderr %q should name the referrer %q", errOut, tc.referrer)
			}
			if out, _, _ := execCmd(t, tc.cmd(), "", "ls"); !strings.Contains(out, tc.item+"\t(custom)") {
				t.Errorf("a refused destroy must keep %s:\n%s", tc.item, out)
			}

			if _, _, err := execCmd(t, tc.cmd(), "", "destroy", "--force", tc.item); err != nil {
				t.Fatalf("destroy --force: %v", err)
			}
			if out, _, _ := execCmd(t, tc.cmd(), "", "ls"); strings.Contains(out, tc.item) {
				t.Errorf("destroy --force should remove %s:\n%s", tc.item, out)
			}
		})
	}
}

// A forced scan can still report fields decoded before a type error. Without
// --force, the unknown reference field must stop deletion.
func TestLooseBoxRefsSurvivesAMisshapenField(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path, err := layout.BoxPath("prod", "broken")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	raw := "account: personal\nfeatures: not-a-list\ncapabilities: [" + refCapability + "]\n"
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := looseBoxRefs("prod", "broken")
	if err == nil {
		t.Fatal("misshapen reference field should report an incomplete read")
	}
	if got.Account != "personal" || len(got.Capabilities) != 1 || got.Capabilities[0] != refCapability {
		t.Errorf("looseBoxRefs = %+v, want the account and the capability despite the misshapen features", got)
	}
}

// Without an answer about every box, the item may still be named. The refusal
// names what to do; --force goes on and says what it did not see.
func TestCatalogDestroyRefusesWhenBoxesAreUnknown(t *testing.T) {
	kinds := []struct {
		kind, item string
		cmd        func() *cobra.Command
		seed       func(*testing.T)
	}{
		{"capability", refCapability, newCapabilityCmd, func(t *testing.T) { seedRefCapability(t) }},
		{"feature", refFeature, newFeatureCmd, func(t *testing.T) { seedRefFeature(t) }},
		{"agent", refAgent, newAgentCmd, func(t *testing.T) { seedRefAgent(t) }},
		{"recipe", "my-changes", newRecipeCmd, seedRefRecipe},
	}
	for _, tc := range []struct {
		name   string
		spaces []refSpace
		want   string // %s is the kind and the quoted item
		warns  string
	}{
		{
			"a stopped space", []refSpace{{name: "lab", stopped: true}, {name: "prod"}},
			"refusing to destroy %s: the boxes of space lab could not be checked. Fix what the warning above says, or pass --force",
			"space lab unavailable: Space lab is stopped. Start it with: yoloctl space start lab",
		},
		{
			"a stopped space and one without an answer", []refSpace{{name: "lab", stopped: true}, {name: "prod", mute: true}},
			"refusing to destroy %s: the boxes of spaces lab and prod could not be checked. Fix what the warnings above say, or pass --force",
			"space prod unavailable: ",
		},
		{
			"a space whose file cannot be read", []refSpace{{name: "lab", unreadable: true}, {name: "prod"}},
			"refusing to destroy %s: the boxes of space lab could not be checked. Fix what the warning above says, or pass --force",
			"space lab unavailable: ",
		},
		{
			"an invalid declaration", []refSpace{{name: "lab"}, {name: "prod", invalid: "unknown field"}},
			"cannot determine references in box prod/coder manifest: unknown field (repair it or pass --force)",
			"box prod/coder references could not be fully read (unknown field)",
		},
	} {
		for _, k := range kinds {
			t.Run(tc.name+"/"+k.kind, func(t *testing.T) {
				seedRefSpaces(t, tc.spaces...)
				k.seed(t)
				want := strings.Replace(tc.want, "%s", k.kind+" "+strconv.Quote(k.item), 1)
				_, stderr, err := execCmd(t, k.cmd(), "y\n", "destroy", k.item)
				if err == nil || !IsUserError(err) || err.Error() != want {
					t.Fatalf("destroy error = %v\nwant a user error: %s", err, want)
				}
				if strings.Contains(want, "above") && !strings.Contains(stderr, tc.warns) {
					t.Errorf("the refusal points to a warning, but stderr is %q", stderr)
				}
				if out, _, _ := execCmd(t, k.cmd(), "", "ls"); !strings.Contains(out, k.item+"\t(custom)") {
					t.Fatalf("a refused destroy must keep %s:\n%s", k.item, out)
				}
				_, stderr, err = execCmd(t, k.cmd(), "", "destroy", "--force", k.item)
				if err != nil {
					t.Fatalf("forced destroy: %v", err)
				}
				if !strings.Contains(stderr, tc.warns) {
					t.Errorf("forced destroy says %q, want %q", stderr, tc.warns)
				}
				if out, _, _ := execCmd(t, k.cmd(), "", "ls"); strings.Contains(out, k.item) {
					t.Errorf("forced destroy kept %s:\n%s", k.item, out)
				}
			})
		}
	}
}

// `box list --all-spaces` shares the walk: it names a space whose file cannot
// be read and still lists the others.
func TestBoxListAllSpacesNamesAnUnreadableSpace(t *testing.T) {
	seedRefSpaces(t, refSpace{name: "lab", unreadable: true}, refSpace{name: "prod"})
	stubOperatorClient(t, nil)
	cmd := &cobra.Command{RunE: func(cmd *cobra.Command, _ []string) error { return controllerAllSpaces(cmd, "box.list") }}
	cmd.Flags().Bool("json", true, "")
	out, stderr, err := execCmd(t, cmd, "")
	if err == nil || !strings.Contains(err.Error(), "partial results: 1 space(s) unavailable") {
		t.Fatalf("error = %v", err)
	}
	if !strings.Contains(stderr, "space lab unavailable: ") || !strings.Contains(out, `"space": "prod"`) {
		t.Fatalf("stderr %q\nstdout %q", stderr, out)
	}
}

func TestCatalogDestroyHelpSaysWhatAMissingItemDoes(t *testing.T) {
	const policy = "a dangling name makes every box that reaches it fail to compose its policy."
	for _, tc := range []struct {
		cmd  *cobra.Command
		does string
	}{{newCapabilityCmd(), policy}, {newFeatureCmd(), policy}, {newAgentCmd(), policy}, {newRecipeCmd(), "a trigger that names a missing recipe fails at its next event."}} {
		destroy, _, err := tc.cmd.Find([]string{"destroy"})
		if err != nil {
			t.Fatal(err)
		}
		want := "The " + tc.cmd.Name() + " is kept while something names it, or while a box or a space cannot be checked, unless --force is given: " + tc.does + " Confirmation is required unless --force is passed."
		if got := strings.Join(strings.Fields(destroy.Long), " "); !strings.HasSuffix(got, want) {
			t.Errorf("%s destroy help ends with\n%s\nwant\n%s", tc.cmd.Name(), got, want)
		}
	}
}

// A box with the recipe's name in a trigger's command is no reference.
func TestRecipeDestroyIgnoresABoxOfThatName(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	seedRefSpaces(t, refSpace{name: "prod", triggers: trigger.List{{Name: "stop", On: trigger.BoxStarted, Run: trigger.Action{Command: []string{"box", "stop", "my-changes"}}}}})
	seedRefRecipe(t)
	if _, stderr, err := execCmd(t, newRecipeCmd(), "y\n", "destroy", "my-changes"); err != nil {
		t.Fatalf("destroy: %v\n%s", err, stderr)
	}
}
