package agentbox

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/capabilities"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

func TestRequestedChangeWithoutAChatReservation(t *testing.T) {
	const child = "YOLOCTL_TEST_REQUESTED_CHANGE_NATIVE"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRequestedChangeWithoutAChatReservation$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native fixture: %v\n%s", err, out)
		}
		return
	}
	disk := t.TempDir()
	config := filepath.Join(disk, "config")
	if err := os.Mkdir(config, 0o700); err != nil {
		t.Fatal(err)
	}
	uid, gid := os.Geteuid(), os.Getegid()
	if uid == 0 {
		uid = 1000
	}
	if gid == 0 {
		gid = 1000
	}
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "work", DiskID: NewIdentity(), DiskUUID: "fixture", DiskMount: disk,
		ConfigDir: config, CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"), UID: uid, GID: gid, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(filepath.Join(disk, "catalogs"))
	plain := Config{Name: "worker", ID: NewIdentity(), Space: "work", Agent: "none", Account: "none", Image: agentboximage.RefAgentbox, Workdir: NewEphemeralWorkdir()}
	chat := plain
	chat.Features = []string{participantChatFeature}
	codex := plain
	codex.Agent, codex.Account = "codex", "shared"
	soloChat := codex
	soloChat.Features = []string{participantChatFeature}
	team := codex
	team.Features = []string{"yolo.team"}
	agentlessTeam := plain
	agentlessTeam.Features = slices.Clone(team.Features)
	withData := plain
	withData.DataMounts = boxdata.Declarations{"state": boxdata.ReadWrite}
	withData.Mounts = []Mount{{Type: MountTypeTmpfs, Target: "/tmp", Size: "8g"}}
	withData.Resources = Resources{CPUs: "2", Memory: "2g"}
	privileged := plain
	privileged.Privileged = true
	for _, cfg := range []*Config{&plain, &chat, &codex, &soloChat, &team, &agentlessTeam, &withData, &privileged} {
		actual, err := ExpectedActual(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if causes := recreateCauses(cfg, actual, actual.Image, false); len(causes) != 0 {
			t.Fatalf("expected state of %+v: %+v", cfg, causes)
		}
		change, err := requestedContainerChange(cfg, cfg)
		if err != nil || len(change.Replacement) != 0 || change.Restart || change.NextSession || change.Triggers {
			t.Fatalf("repeat %+v: %+v, %v", cfg, change, err)
		}
	}
	change, err := requestedContainerChange(&plain, &chat)
	if err != nil || causeReason(change.Replacement, "chat") == "" || causeReason(change.Replacement, "image") == "" || causeReason(change.Replacement, "data-mounts") == "" {
		t.Fatalf("adding chat: %+v, %v", change, err)
	}
	change, err = requestedContainerChange(&chat, &plain)
	if err != nil || causeReason(change.Replacement, "chat") == "" {
		t.Fatalf("removing chat: %+v, %v", change, err)
	}
	mode, err := PlanChange(&soloChat, &team, PromptRecord{Version: "0123456789ab"})
	if err != nil || mode.Mode != ModeEnterTeam || mode.HasCause("chat") || !mode.HasCause("skills") {
		t.Fatalf("explicit chat to team: %+v %v", mode, err)
	}
	mode, err = PlanChange(&codex, &team, PromptRecord{Version: "0123456789ab"})
	if err != nil || mode.Mode != ModeEnterTeam || !mode.HasCause("chat") || !mode.HasCause("skills") {
		t.Fatalf("solo to team: %+v %v", mode, err)
	}
	for _, tc := range []struct {
		old, next *Config
		want      ModeSwitch
	}{
		{&agentlessTeam, &team, ModeEnterTeam},
		{&team, &agentlessTeam, ModeLeaveTeam},
		{&plain, &agentlessTeam, ModeUnchanged},
		{&team, &team, ModeUnchanged},
	} {
		change, err := PlanChange(tc.old, tc.next, PromptRecord{Version: "0123456789ab"})
		if err != nil || change.Mode != tc.want {
			t.Fatalf("mode %s -> %s: %+v %v", Mode(tc.old), Mode(tc.next), change, err)
		}
		if (tc.want == ModeEnterTeam || tc.want == ModeLeaveTeam) && change.HasCause("chat") {
			t.Fatal("same explicit chat feature changed its binding request")
		}
	}
	for _, forbidden := range []string{layout.ChatEndpointReservation, layout.ChatState, layout.BoxDataRoot} {
		if _, err := os.Lstat(filepath.Join(disk, forbidden)); !os.IsNotExist(err) {
			t.Fatalf("planning wrote %s: %v", forbidden, err)
		}
	}
	resize := withData
	resize.Mounts = []Mount{{Type: MountTypeTmpfs, Target: "/tmp", Size: "8192MiB"}}
	resize.Resources.Memory = "2048m"
	change, err = requestedContainerChange(&withData, &resize)
	if err != nil || len(change.Replacement) != 0 || change.Restart {
		t.Fatalf("equivalent resize: %+v, %v", change, err)
	}
	resize.Mounts[0].Size = "4g"
	change, err = requestedContainerChange(&withData, &resize)
	if err != nil || len(change.Replacement) != 1 || change.Replacement[0].Key != "mounts" {
		t.Fatalf("requested resize: %+v, %v", change, err)
	}
}

func TestRequestedChangeDoesNotAuthorizeEarlierDrift(t *testing.T) {
	cfg := &Config{Name: "worker", Space: "default", Agent: "none", Account: "none", Image: "alpine:3", Workdir: NewEphemeralWorkdir(), Resources: Resources{CPUs: "2", Memory: "2g"}}
	actual, err := ExpectedActual(cfg)
	if err != nil {
		t.Fatal(err)
	}
	actual.CPUs = "1"
	actual.Image = "alpine:2"
	actual.Env = []string{"DEBUG=1"}
	actual.ManagedEnvKeys = []string{"DEBUG"}
	drift := recreateCauses(cfg, actual, "alpine:3", false)
	var driftKeys []string
	for _, cause := range drift {
		driftKeys = append(driftKeys, cause.Key)
	}
	if !reflect.DeepEqual(driftKeys, []string{"image", "cpus", "env"}) {
		t.Fatalf("drift %+v", drift)
	}
	next := *cfg
	next.Capabilities = []string{"network.github"}
	change, err := requestedContainerChange(cfg, &next)
	if err != nil || len(change.Replacement) != 0 || !change.Restart {
		t.Fatalf("policy request %+v, %v", change, err)
	}
	next.Capabilities = []string{capabilities.WorkdirWriteCapability}
	change, err = requestedContainerChange(cfg, &next)
	if err != nil || len(change.Replacement) != 1 || !strings.Contains(change.Replacement[0].Reason, "workdir read-only") {
		t.Fatalf("requested causes %+v, %v", change, err)
	}
}

func TestRequestedReconcileUsesPriorCauses(t *testing.T) {
	old := &Config{Name: "worker", Space: "default", Agent: "none", Account: "none", Image: "alpine:3", Workdir: NewEphemeralWorkdir(), Mounts: []Mount{{Type: MountTypeTmpfs, Target: "/tmp", Size: "8g"}}}
	for _, tc := range []struct {
		name    string
		drift   func(*ActualState)
		request func(*Config)
		blocked bool
		replace bool
		restart bool
	}{
		{"earlier image drift", func(a *ActualState) { a.Image = "alpine:2" }, func(c *Config) { c.Mounts = []Mount{{Type: MountTypeTmpfs, Target: "/tmp", Size: "4g"}} }, true, false, false},
		{"earlier skills drift", func(a *ActualState) {
			a.SkillMounts = []Mount{{Source: "/opt/yoloctl/box-skills/none", Target: "/opt/yoloctl/box-skills", ReadOnly: true}}
		}, func(c *Config) { c.Image = "alpine:4" }, true, false, false},
		{"requested resize", func(*ActualState) {}, func(c *Config) { c.Mounts = []Mount{{Type: MountTypeTmpfs, Target: "/tmp", Size: "4g"}} }, false, true, false},
		{"equivalent resize", func(a *ActualState) { a.Mounts = []Mount{{Type: MountTypeTmpfs, Target: "/tmp", Size: "4g"}} }, func(c *Config) { c.Mounts = []Mount{{Type: MountTypeTmpfs, Target: "/tmp", Size: "8192MiB"}} }, false, false, false},
		{"next session only", func(a *ActualState) { a.PolicyContent = []byte("older policy") }, func(c *Config) { c.SessionCommand = []string{"echo", "hello"} }, false, false, false},
		{"requested policy", func(*ActualState) {}, func(c *Config) { c.Capabilities = []string{"network.github"} }, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			actual, err := ExpectedActual(old)
			if err != nil {
				t.Fatal(err)
			}
			tc.drift(&actual)
			next := *old
			tc.request(&next)
			rc, err := PlanChange(old, &next, PromptRecord{})
			if err != nil {
				t.Fatal(err)
			}
			app := &fakeApplier{}
			result, err := Reconcile(WithRequestedChange(t.Context(), rc), &next, &fakeInspector{state: actual}, app)
			if tc.blocked {
				var blocked *RequestedRecreateRequired
				if !errors.As(err, &blocked) || result.HasChanges() {
					t.Fatalf("blocked: %+v %v", result, err)
				}
			} else if err != nil || result.ContainerRecreated != tc.replace || result.ContainerRestarted != tc.restart {
				t.Fatalf("result %+v, %v", result, err)
			}
			if len(app.recreateCalls) > 1 || len(app.restartCalls) > 1 || len(app.createCalls) != 0 {
				t.Fatalf("runtime changed more than requested: %+v", app)
			}
		})
	}
}

func TestPlanChangeRolePair(t *testing.T) {
	old := &Config{Name: "worker", Space: "default", Agent: "codex", Account: "account", Image: "alpine:3", Workdir: NewEphemeralWorkdir(), Role: "dev"}
	installed := PromptRecord{Version: "0123456789ab", Role: "dev"}
	change, err := PlanChange(old, old, installed)
	if err != nil || change.Role {
		t.Fatalf("matching role: %+v %v", change, err)
	}
	installed.mismatched = true
	change, err = PlanChange(old, old, installed)
	if err != nil || !change.Role {
		t.Fatalf("broken pair: %+v %v", change, err)
	}
	installed.mismatched = false
	next := *old
	next.Role = ""
	change, err = PlanChange(old, &next, installed)
	if err != nil || !change.Role {
		t.Fatalf("clear: %+v %v", change, err)
	}
	custom := "old"
	old.Role, old.RoleText = "/workdir/roles/dev", &custom
	installed = PromptRecord{Version: "0123456789ab", Role: old.Role, RoleDigest: roleDigest(old)}
	updated := "refreshed"
	next = *old
	next.RoleText = &updated
	change, err = PlanChange(old, &next, installed)
	if err != nil || !change.Role {
		t.Fatalf("refresh: %+v %v", change, err)
	}

}

func TestRequestedChangeDamagePrecedesDriftRemedy(t *testing.T) {
	old := &Config{Name: "worker", Space: "default", Agent: "none", Account: "none", Image: "alpine:3", Workdir: NewEphemeralWorkdir()}
	actual, err := ExpectedActual(old)
	if err != nil {
		t.Fatal(err)
	}
	actual.Image = "alpine:2"
	next := *old
	next.Image = "alpine:4"
	request, err := PlanChange(old, &next, PromptRecord{})
	if err != nil {
		t.Fatal(err)
	}
	calls := stubSetDamage(t, testSetDamage)
	app := &fakeApplier{}
	result, err := Reconcile(WithRequestedChange(t.Context(), request), &next, &fakeInspector{state: actual}, app)
	if result.HasChanges() || err == nil || err.Error() != wantSetDamage || *calls != 1 {
		t.Fatalf("result %+v, error %v, damage checks %d", result, err, *calls)
	}
}

func TestTeamSwitchRecreateError(t *testing.T) {
	cfg := &Config{Name: "worker", Space: "default", Privileged: true}
	for _, tc := range []struct {
		name   string
		mode   ModeSwitch
		causes []Cause
		want   string
	}{
		{"privilege entry", ModeEnterTeam, []Cause{{Key: "privilege", Reason: "privilege changed"}}, "change privilege alone first with yoloctl box set worker --privileged=true --space default"},
		{"secret exit", ModeLeaveTeam, []Cause{{Key: "secret", Reason: "secret changed"}}, "change secret mappings alone first with yoloctl box edit worker --space default"},
		{"both", ModeEnterTeam, []Cause{{Key: "privilege", Reason: "privilege changed"}, {Key: "secret", Reason: "secret changed"}}, "change privilege and secret mappings alone first"},
		{"privilege only", ModeUnchanged, []Cause{{Key: "privilege", Reason: "privilege changed"}}, ""},
		{"secret only", ModeUnchanged, []Cause{{Key: "secret", Reason: "secret changed"}}, ""},
		{"ordinary switch", ModeLeaveTeam, []Cause{{Key: "skills", Reason: "skills changed"}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := RequestedChange{Mode: tc.mode, Replacement: tc.causes}
			checks := stubSetDamage(t, nil)
			err := request.TeamSwitchRecreateError(cfg)
			if tc.want == "" {
				if err != nil || *checks != 0 {
					t.Fatalf("unrelated request refused: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.HasSuffix(err.Error(), "then run yoloctl box recreate worker --space default, then repeat the team switch") || *checks != 1 {
				t.Fatalf("refusal %v, damage checks %d", err, *checks)
			}
			checks = stubSetDamage(t, testSetDamage)
			if err := request.TeamSwitchRecreateError(cfg); err == nil || err.Error() != wantSetDamage || *checks != 1 {
				t.Fatalf("damage precedence %v, checks %d", err, *checks)
			}
		})
	}
	t.Run("agentless entry damage", func(t *testing.T) {
		request := RequestedChange{
			Mode:        ModeEnterTeam,
			Replacement: []Cause{{Key: "secret", Reason: "secret changed"}},
			previous:    &Config{Agent: "none", Account: "none"},
		}
		checks := stubSetDamage(t, testSetDamage)
		if err := request.TeamSwitchRecreateError(cfg); err == nil || err.Error() != wantSetDamage || *checks != 1 {
			t.Fatalf("damage precedence for agentless entry: %v, checks %d", err, *checks)
		}
	})
}

// Only the host starts a stopped privileged box or makes a box privileged, so
// the advice says where to run the command. A confined box needs no such word.
func TestRecreateAdviceNamesTheHostForAPrivilegedBox(t *testing.T) {
	for _, tc := range []struct {
		privileged   bool
		start, modes string
	}{
		{true, "then, on the host, explicitly use yoloctl box recreate coder --space work if replacement is intended",
			"box coder would change from a confined to a privileged launch; only an explicit `yoloctl box recreate coder --space work` on the host changes the launch mode"},
		{false, "then explicitly use yoloctl box recreate coder --space work if replacement is intended",
			"box coder would change from a privileged to a confined launch; only an explicit `yoloctl box recreate coder --space work` changes the launch mode"},
	} {
		c := &Config{Name: "coder", Space: "work", Privileged: tc.privileged}
		if got := StartRecreateError(c, "image: a -> b").Error(); !strings.HasSuffix(got, tc.start) {
			t.Errorf("start: %s", got)
		}
		change := &PrivilegeModeChange{Box: c.Name, Space: c.Space, Privileged: c.Privileged}
		if got := change.Error(); got != tc.modes {
			t.Errorf("mode: %s", got)
		}
	}
}
