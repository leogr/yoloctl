package main

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/capabilities"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/termio"
)

// Each step is the command a person could type, with the expect flags the
// dialog's snapshot gave.
func TestManageStepArgv(t *testing.T) {
	base := chatui.ManageStep{Room: "room-1", Generation: 7}
	with := func(s chatui.ManageStep) chatui.ManageStep {
		s.Room, s.Generation = base.Room, base.Generation
		return s
	}
	for _, tc := range []struct {
		step chatui.ManageStep
		want string
	}{
		{with(chatui.ManageStep{Kind: chatui.ManageCreateChannel, Channel: "#docs", Members: []string{"ivy", "pip"}, Coordinator: "lead"}),
			"chat channel create #docs --member ivy --member pip --coordinator lead --expect-room room-1 --expect-generation 7 --space dev"},
		{with(chatui.ManageStep{Kind: chatui.ManageCreateChannel, Channel: "#solo"}),
			"chat channel create #solo --expect-room room-1 --expect-generation 7 --space dev"},
		{with(chatui.ManageStep{Kind: chatui.ManageArchive, Channel: "#research", ChannelID: "c-1"}),
			"chat channel archive #research --expect-room room-1 --expect-generation 7 --expect-channel c-1 --space dev"},
		{with(chatui.ManageStep{Kind: chatui.ManageRestore, Channel: "#parser", ChannelID: "c-2", Members: []string{"ivy"}}),
			"chat channel restore #parser --member ivy --expect-room room-1 --expect-generation 7 --expect-channel c-2 --space dev"},
		{with(chatui.ManageStep{Kind: chatui.ManagePurge, Channel: "#parser", ChannelID: "c-2"}),
			"chat channel purge #parser --yes --expect-room room-1 --expect-generation 7 --expect-channel c-2 --space dev"},
		{with(chatui.ManageStep{Kind: chatui.ManageEnroll, Box: "pip"}), "chat enroll pip --space dev"},
		{with(chatui.ManageStep{Kind: chatui.ManageRecreate, Box: "pip"}), "chat enroll pip --recreate --space dev"},
		{with(chatui.ManageStep{Kind: chatui.ManageAdd, Box: "pip", Channel: "#research", ChannelID: "c-1"}),
			"chat channel add pip #research --expect-room room-1 --expect-generation 7 --expect-channel c-1 --space dev"},
		{with(chatui.ManageStep{Kind: chatui.ManageRemove, Box: "ivy", Channel: "#research", ChannelID: "c-1"}),
			"chat channel remove ivy #research --expect-room room-1 --expect-generation 7 --expect-channel c-1 --space dev"},
		{with(chatui.ManageStep{Kind: chatui.ManageStart, Box: "pip"}), "box start pip --no-attach --space dev"},
		{with(chatui.ManageStep{Kind: chatui.ManageDestroy, Box: "pip"}), "box destroy pip --space dev"},
	} {
		argv, err := manageStepArgv("dev", tc.step)
		if err != nil || strings.Join(argv, " ") != tc.want {
			t.Errorf("%s: %q, %v", tc.step.Kind, strings.Join(argv, " "), err)
		}
	}
	if _, err := manageStepArgv("dev", chatui.ManageStep{Kind: "other"}); err == nil {
		t.Error("an unknown step was accepted")
	}
}

// A clean refusal ran nothing; any other failure is an unknown outcome.
func TestManageOutcome(t *testing.T) {
	refused := exec.Command("sh", "-c", "exit 1").Run()
	runtime := exec.Command("sh", "-c", "exit 2").Run()
	killed := exec.Command("sh", "-c", "kill -9 $$").Run()
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"done", nil, chatui.ManageDone},
		{"user refusal", refused, chatui.ManageRefused},
		{"runtime failure", runtime, chatui.ManageUncertain},
		{"killed", killed, chatui.ManageUncertain},
		{"could not start", errors.New("exec: not found"), chatui.ManageUncertain},
	} {
		if got := manageOutcome(tc.err); got != tc.want {
			t.Errorf("%s: %s", tc.name, got)
		}
	}
}

// Destroy carries a ⚠ Confirm claim on the shown declaration and the
// destroy losses; without a host window disk it runs nothing. Every result
// reads the facts again.
func TestManageRunDestroyAndRead(t *testing.T) {
	previous := runManageStepFn
	t.Cleanup(func() { runManageStepFn = previous })
	var ran [][]string
	var envs [][]string
	runManageStepFn = func(_ context.Context, argv, env []string) (string, error) {
		ran, envs = append(ran, argv), append(envs, env)
		return "", nil
	}
	reads := 0
	read := func(context.Context) (*chatui.ManageSnapshot, error) {
		reads++
		return &chatui.ManageSnapshot{Room: "room-1"}, nil
	}
	step := chatui.ManageStep{Kind: chatui.ManageDestroy, Box: "pip", BoxID: testBoxID}
	msg := manageRun(t.Context(), "dev", "", read)(step)().(chatui.ManageResultMsg)
	if msg.State != chatui.ManageRefused || len(ran) != 0 || !strings.Contains(msg.Err.Error(), "needs the host TUI window") {
		t.Fatalf("no disk: %+v ran %v", msg, ran)
	}
	msg = manageRun(t.Context(), "dev", testDisk, read)(step)().(chatui.ManageResultMsg)
	if msg.State != chatui.ManageDone || msg.Snapshot == nil || reads != 1 || len(ran) != 1 {
		t.Fatalf("destroy: %+v reads %d", msg, reads)
	}
	var claimEnv string
	for _, kv := range envs[0] {
		if strings.HasPrefix(kv, presentEnv+"=") {
			claimEnv = strings.TrimPrefix(kv, presentEnv+"=")
		}
	}
	claim, err := decodePresent(claimEnv)
	if err != nil || claim.Class != controller.PresentConfirm || claim.BoxID != testBoxID || claim.DiskID != testDisk || claim.Space != "dev" ||
		!slices.Equal(claim.Warning, presentWarning("box.destroy", nil, runTarget{})) {
		t.Fatalf("claim %+v (%v)", claim, err)
	}
	if !slices.Contains(envs[0], termio.WindowDiskEnv+"="+testDisk) {
		t.Fatal("no window disk for the claim", envs[0])
	}
	// Any other step carries no claim.
	_ = manageRun(t.Context(), "dev", testDisk, read)(chatui.ManageStep{Kind: chatui.ManageStart, Box: "pip"})()
	if len(envs[1]) != 0 {
		t.Fatal("a start carried", envs[1])
	}
}

func TestManageFailedLifecycleKeepsTheChildDiagnostic(t *testing.T) {
	old := runManageStepFn
	t.Cleanup(func() { runManageStepFn = old })
	const diagnostic = "The agent session for box pip was not launched. No agent credentials."
	childErr := exec.Command("sh", "-c", "exit 2").Run()
	runManageStepFn = func(context.Context, []string, []string) (string, error) {
		return diagnostic, childErr
	}
	read := func(context.Context) (*chatui.ManageSnapshot, error) {
		return &chatui.ManageSnapshot{Room: "room-1"}, nil
	}
	for _, kind := range []string{chatui.ManageStart, chatui.ManageRecreate} {
		got := manageRun(t.Context(), "work", testDisk, read)(chatui.ManageStep{Kind: kind, Box: "pip"})().(chatui.ManageResultMsg)
		if got.State != chatui.ManageUncertain || got.Err == nil || got.Err.Error() != diagnostic || got.Snapshot == nil {
			t.Fatalf("%s: %+v", kind, got)
		}
	}
}

// A template box is declared only, with the preview's digest; the preview
// maps every setting with its origin, and refuses one that would create a
// container.
func TestManageTemplatePreview(t *testing.T) {
	argv, err := manageStepArgv("dev", chatui.ManageStep{Kind: chatui.ManageCreateBox, Box: "quinn", Template: "user/parser-dev", Account: "mop", Preview: "dg-1"})
	if want := "box create quinn --template user/parser-dev --account mop --manifest-only --expect-preview dg-1 --space dev"; err != nil || strings.Join(argv, " ") != want {
		t.Fatalf("%q %v", strings.Join(argv, " "), err)
	}
	// The sample is written by S4's own preview printer, so it has the
	// exact shape box create --preview --json prints.
	var out bytes.Buffer
	if err := printTemplatePreview(&out, templatePreview{
		Digest: "dg-1", ManifestOnly: true, Agent: "claude", Account: "mop",
		Workdir:      templatePreviewWorkdir{Mode: "host", Source: "/home/p/parser", Writable: true},
		Resources:    templatePreviewResources{CPUs: "4", Memory: "8GiB"},
		Features:     []templatePreviewFeature{{Name: "gh", Origins: []string{"template"}}},
		Capabilities: []inspectEffectiveCap{{Name: "net.github", Origins: []string{"feature gh"}}},
		Mounts:       []templatePreviewMount{{Source: "/home/p/data", Target: "/data", ReadOnly: true}},
		Network: templatePreviewNetwork{Mode: "proxy", Egress: []templatePreviewEgress{{
			Capability: "net.github", Policy: "github",
			Endpoints: []templatePreviewEndpoint{{Host: "github.com", Ports: []int{443}}, {Host: "api.github.com", Ports: []int{443}, AllowEncodedSlash: true}},
			Binaries:  []string{"/usr/bin/git", "/usr/bin/gh"},
		}}},
		Skill: templatePreviewSkill{NoDefaultPrompt: true},
		Role:  "dev",
		Origins: map[string]string{
			"agent": "template", "account": "--account", "workdir": "template", "workdir-mode": "--workdir-mode",
			"unconfined-network": "template", "operator": "operator", "mount": "--mount", "cpus": "template", "memory": "--memory",
			"no-default-prompt": "--no-default-prompt",
		},
	}, true); err != nil {
		t.Fatal(err)
	}
	raw := out.Bytes()
	p, err := templatePreviewLines(raw)
	if err != nil || p.Digest != "dg-1" {
		t.Fatal(p, err)
	}
	var got []string
	for _, l := range p.Lines {
		got = append(got, l.Label+"="+l.Value+"|"+l.Origin)
	}
	joined := strings.Join(got, "\n")
	for _, want := range []string{
		"Agent=claude|template", "Account=mop|--account", "Workdir=host /home/p/parser (writable)|template, --workdir-mode",
		"Resources=4 CPU, 8GiB memory|template, --memory", "Features=gh|template", "Capabilities=net.github|feature gh",
		"Mount=/home/p/data → /data (read-only)|--mount", "Network=proxy|template", "Space operator=no|operator",
		"Egress=github: github.com:443 api.github.com:443 (encoded slashes allowed) (by /usr/bin/git, /usr/bin/gh)|net.github", "Privileged=no|",
		"Team skill=yes|", "Default prompt=no|--no-default-prompt", "Role=dev|",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in\n%s", want, joined)
		}
	}
	if _, err := templatePreviewLines([]byte(`{"preview_digest":"dg-1","manifest_only":false}`)); err == nil {
		t.Error("a preview that creates a container was accepted")
	}
}

func TestGitHubActionsStoragePreview(t *testing.T) {
	cap, err := capabilities.Lookup("network.github")
	if err != nil {
		t.Fatal(err)
	}
	preview := templatePreview{Digest: "dg-1", ManifestOnly: true}
	for _, grant := range cap.Network {
		preview.Network.Egress = append(preview.Network.Egress, previewNetworkGrant(cap.Name, grant))
	}
	var out bytes.Buffer
	if err := printTemplatePreview(&out, preview, true); err != nil {
		t.Fatal(err)
	}
	p, err := templatePreviewLines(out.Bytes())
	if err != nil || p.Digest != "dg-1" {
		t.Fatal(p, err)
	}
	var egress []string
	for _, line := range p.Lines {
		if line.Label == "Egress" && line.Origin == "network.github" {
			egress = append(egress, line.Value)
		}
	}
	want := []string{
		"github: github.com:443 *.github.com:443 *.githubusercontent.com:443 (by /usr/bin/git, /usr/bin/gh)",
		"github-actions-storage: productionresultssa*.blob.core.windows.net:443 (by /usr/bin/gh)",
	}
	if !slices.Equal(egress, want) {
		t.Errorf("preview egress = %q, want %q", egress, want)
	}

	out.Reset()
	if err := writeCapabilityShow(&out, cap.Name); err != nil {
		t.Fatal(err)
	}
	const storageRule = "  productionresultssa*.blob.core.windows.net ports=[443]\n    binaries: [/usr/bin/gh]\n"
	if !strings.HasSuffix(out.String(), storageRule) {
		t.Errorf("capability show missing storage rule:\n%s", &out)
	}
}

// The template hooks run the read-only commands and answer for the inputs
// they were asked about.
func TestManageTemplateHooks(t *testing.T) {
	previous := runManageOutputFn
	t.Cleanup(func() { runManageOutputFn = previous })
	var ran []string
	runManageOutputFn = func(_ context.Context, argv []string) ([]byte, error) {
		ran = append(ran, strings.Join(argv, " "))
		if argv[1] == "template" {
			return []byte(`["builtin/project-dev","user/parser-dev"]`), nil
		}
		return []byte(`{"preview_digest":"dg-1","manifest_only":true,"agent":"claude","account":"mop"}`), nil
	}
	list := manageTemplates(t.Context(), "dev")()().(chatui.TemplatesMsg)
	if list.Err != nil || strings.Join(list.Templates, ",") != "builtin/project-dev,user/parser-dev" {
		t.Fatalf("%+v", list)
	}
	req := chatui.TemplateRequest{Box: "quinn", Template: "user/parser-dev", Account: "mop"}
	got := manageTemplatePreview(t.Context(), "dev")(req)().(chatui.TemplatePreviewMsg)
	if got.Err != nil || got.Request != req || got.Preview.Digest != "dg-1" {
		t.Fatalf("%+v", got)
	}
	want := []string{"box template list --json --space dev", "box create quinn --template user/parser-dev --account mop --manifest-only --preview --json --space dev"}
	if !slices.Equal(ran, want) {
		t.Fatalf("ran %q", ran)
	}
}

// The dialog's facts join the channel list, the room status and the boxes:
// enrollment by an unrevoked member identity of the box's name, its box ID
// kept apart to refuse a mismatch, the declaration ID from run-target, a
// pending recreate and the applied generation.
func TestManageSnapshotRead(t *testing.T) {
	previousOut, previousTargets := runManageOutputFn, manageRunTargetsFn
	t.Cleanup(func() { runManageOutputFn, manageRunTargetsFn = previousOut, previousTargets })
	var ran []string
	runManageOutputFn = func(_ context.Context, argv []string) ([]byte, error) {
		ran = append(ran, strings.Join(argv, " "))
		switch argv[0] + " " + argv[1] {
		case "chat channel":
			return []byte(`{"room_id":"room-1","generation":8,"applied_generation":8,"default_channel":"#space",
				"channels":[{"id":"c-space","name":"#space","members":["m-lead","m-ivy"]},{"id":"c-r","name":"#research","members":["m-lead"]}],
				"archived_channels":[{"id":"c-p","name":"#parser","members":["m-ivy"]}],
				"operators":{"c-space":["h-1","m-lead"],"c-r":["h-1","m-lead"]},
				"identities":[{"id":"h-1","name":"human","role":"human","account":"a-h"},
					{"id":"m-lead","name":"lead","role":"member","box_id":"d-lead","account":"a-lead"},
					{"id":"m-ivy","name":"ivy","role":"member","box_id":"d-old","account":"a-ivy"},
					{"id":"m-gone","name":"pip","role":"member","box_id":"d-pip","revoked":true}],
				"pending_lifecycle":{"action":"archive","channel_id":"c-r","name":"#research"}}`), nil
		case "chat status":
			return []byte(`{"members":[{"id":"m-ivy","recreate_pending":true}]}`), nil
		}
		return []byte(`[{"name":"lead","dimensions":{"declaration":"declared","runtime":"running"}},
			{"name":"ivy","dimensions":{"declaration":"declared","runtime":"stopped"}},
			{"name":"pip","dimensions":{"declaration":"declared","runtime":"missing"}},
			{"name":"ghost","dimensions":{"declaration":"missing","runtime":"running"}}]`), nil
	}
	manageRunTargetsFn = func(_ context.Context, space string, names []string) (runTargetReply, error) {
		if space != "dev" || strings.Join(names, ",") != "lead,ivy,pip" {
			t.Errorf("run-target read %s %v", space, names)
		}
		return runTargetReply{Boxes: []runTarget{{Name: "lead", ID: "d-lead"}, {Name: "ivy", ID: "d-ivy"}, {Name: "pip", ID: "d-pip"}}}, nil
	}
	s, err := readManageSnapshot(t.Context(), "dev")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"chat channel list --json --space dev", "chat status --json --space dev", "box list --json --space dev"}; !slices.Equal(ran, want) {
		t.Fatalf("ran %q", ran)
	}
	if s.Room != "room-1" || s.Generation != 8 || s.Applied != 8 || s.Pending == nil || s.Pending.ChannelID != "c-r" || len(s.Channels) != 3 || !s.Channels[0].Protected || !s.Channels[2].Archived {
		t.Fatalf("snapshot %+v", s)
	}
	byName := map[string]chatui.ManagedBox{}
	for _, b := range s.Boxes {
		byName[b.Name] = b
	}
	if len(s.Boxes) != 3 {
		t.Fatalf("boxes %+v", s.Boxes)
	}
	lead, ivy, pip := byName["lead"], byName["ivy"], byName["pip"]
	if lead.ID != "d-lead" || lead.Member != "m-lead" || !lead.SpaceOperator || !lead.Running || lead.Account != "a-lead" {
		t.Errorf("lead %+v", lead)
	}
	if ivy.MemberBox != "d-old" || ivy.ID != "d-ivy" || !ivy.RecreatePending || ivy.Running || !ivy.Container || ivy.SpaceOperator {
		t.Errorf("ivy %+v", ivy)
	}
	if pip.Member != "" || pip.Container {
		t.Errorf("a revoked identity enrolled pip: %+v", pip)
	}
}

// Each Team member shows its box role.
func TestManageRoles(t *testing.T) {
	previous := runManageOutputFn
	t.Cleanup(func() { runManageOutputFn = previous })
	var ran []string
	runManageOutputFn = func(_ context.Context, argv []string) ([]byte, error) {
		ran = append(ran, strings.Join(argv, " "))
		switch argv[3] {
		case "ivy":
			return []byte(`{"role":"/workdir/reviewer"}`), nil
		case "lead":
			return []byte(`{"role":"dev"}`), nil
		}
		return []byte(`{}`), nil
	}
	req := chatui.RolesRequest{Channel: "#research", Boxes: []string{"ivy", "lead", "pip"}, Visit: 3}
	msg := manageRoles(t.Context(), "dev")(req)().(chatui.RolesMsg)
	if msg.Err != nil || !reflect.DeepEqual(msg.Request, req) || msg.Roles["ivy"] != "role /workdir/reviewer" ||
		msg.Roles["lead"] != "role dev" || msg.Roles["pip"] != "no role" {
		t.Fatalf("%+v", msg)
	}
	if ran[0] != "box role show ivy --json --space dev" {
		t.Fatalf("ran %q", ran)
	}
}
