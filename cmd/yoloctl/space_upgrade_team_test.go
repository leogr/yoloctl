package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/manifestio"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/strictyaml"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
)

// anyResourcesVM is the fake Lima, which doesn't know its VM's type.
type anyResourcesVM struct{ controllerDeploymentVM }

func (anyResourcesVM) SetResources(context.Context, string, vmapi.Resources) error { return nil }

// What an upgrade leaves in the boxes doesn't depend on how many runs it took,
// or on the command that chose this build first.
func TestEveryWayToThisBuildEndsWithTheSameBoxes(t *testing.T) {
	const added = "Box box-a now declares yolo.team.\nBox box-b now declares yolo.team.\n"
	for _, tc := range []struct {
		name   string
		before []string // the command that chooses this build first
		cut    bool     // the first upgrade ends after its first box
	}{
		{name: "space upgrade alone"},
		{name: "space upgrade, interrupted and run again", cut: true},
		{name: "space recreate first", before: []string{"space", "recreate", "work", "--force"}},
		{name: "space start --update-controller first", before: []string{"space", "start", "work", "--update-controller"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The shares lie elsewhere in a new VM, as this build puts them.
			place := vmapi.SharePlace
			t.Cleanup(func() { vmapi.SharePlace = place })
			vmapi.SharePlace = func(share string) string { return "/mnt/host" + share }
			limaChatReplacementFixture(t, "Running")
			template := string(vmhost.TemplateWithAccountDisk(nil, "", false))
			limaStackFixture(t, "work", template, template)
			// The VM is running, but its controller isn't, and it never had the
			// chat service.
			bin := t.TempDir()
			guest := "#!/bin/sh\ncase \"$*\" in\n*ActiveState*) echo inactive ;;\n*chat-profile*) echo absent ;;\n*provision-state*) echo installed ;;\n*) PATH=${PATH#*:}; exec limactl \"$@\" ;;\nesac\n"
			if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(guest), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			boot, err := spaceconfig.LoadBootstrap("work")
			if err != nil {
				t.Fatal(err)
			}
			// The space has been in use: its disk is formatted.
			disks, err := filepath.Glob(filepath.Join(os.Getenv("LIMA_HOME"), "_disks", "*", "datadisk"))
			if err != nil || len(disks) != 1 {
				t.Fatalf("disks %q, %v", disks, err)
			}
			if err := os.WriteFile(disks[0], []byte("fake ext4"), 0o600); err != nil {
				t.Fatal(err)
			}
			current := boot.Bundle
			boot.Bundle = strings.Repeat("b", 32) // the build of release/version.json
			if err := boot.Save(); err != nil {
				t.Fatal(err)
			}
			// The boxes' files are on the VM's disk, apart from the host's.
			host, disk := os.Getenv("YOLOCTL_HOME"), t.TempDir()
			t.Setenv("YOLOCTL_HOME", disk)
			raw := upgradeFixtureBytes(t, "release/released.yaml")
			boxes := map[string][]string{"box-a": {"yolo.chat.skill", "yolo.team"}, "box-b": {"yolo.chat.skill", "yolo.team"}, "solo": nil}
			for name := range boxes {
				path, err := layout.BoxPath("work", name)
				if err != nil {
					t.Fatal(err)
				}
				body := bytes.ReplaceAll(raw, []byte("released"), []byte(name))
				if name == "solo" {
					body, _, _ = bytes.Cut(body, []byte("features:"))
				}
				if err := manifestio.Write(path, body, 0o600); err != nil {
					t.Fatal(err)
				}
			}

			t.Setenv("YOLOCTL_HOME", host)

			vm := newDeploymentVM
			t.Cleanup(func() { newDeploymentVM = vm })
			newDeploymentVM = func() controllerDeploymentVM { return anyResourcesVM{vm()} }
			oldView, oldPing, oldInstall, oldDeploy := callControllerView, pingDeployedController, installControllerBinary, deployControllerInfrastructure
			oldVersion, oldChat := readInstalledUpgradeVersion, readRetainedChatInventory
			t.Cleanup(func() {
				callControllerView, pingDeployedController, installControllerBinary, deployControllerInfrastructure = oldView, oldPing, oldInstall, oldDeploy
				readInstalledUpgradeVersion, readRetainedChatInventory = oldVersion, oldChat
			})
			installControllerBinary = func(context.Context, string) error { return nil }
			deployControllerInfrastructure = func(context.Context, string, string, any, io.Writer, io.Writer) error { return nil }
			pingDeployedController = func(context.Context, *spaceconfig.Bootstrap, string, io.Writer) error { return nil }
			readInstalledUpgradeVersion = func(context.Context, *spaceconfig.Bootstrap, io.Writer) ([]byte, error) {
				return upgradeFixtureBytes(t, "release/version.json"), nil
			}
			readRetainedChatInventory = func(ctx context.Context, r *retainedChatReader, b *spaceconfig.Bootstrap, _ bool, _ chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
				return chatUpgradeInventory{Plan: chatDataUpgradePlan{Disk: b.DiskID}}, r.observeSource(ctx, b, current)
			}
			lost := errors.New("lost connection")
			cut := tc.cut
			callControllerView = func(ctx context.Context, b *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
				out := json.NewEncoder(streams.Out)
				switch req.Method {
				case upgradeDeclarationsMethod:
					if b.Bundle != current || len(req.Flags) != 0 {
						t.Fatalf("converted by build %s with flags %v", b.Bundle, req.Flags)
					}
					t.Setenv("YOLOCTL_HOME", disk)
					defer t.Setenv("YOLOCTL_HOME", host)
					var reply declarationUpgradeResult
					for _, name := range []string{"box-a", "box-b", "solo"} {
						row, err := upgradeOneDeclaration(ctx, "work", name, managedchat.Box{}, nil, func() error { return nil })
						if err != nil || row.Kept != "" {
							t.Fatalf("%+v, %v", row, err)
						}
						reply.Boxes = append(reply.Boxes, row)
						if err := reportDeclarationUpgrade(streams.Err, row); err != nil {
							return err
						}
						if cut {
							cut = false
							return lost
						}
					}
					return out.Encode(reply)
				case "control.drain":
					return nil
				case "chat.status":
					return out.Encode(managedchat.Status{})
				case "box.inventory":
					return out.Encode([]controllerBoxView{})
				case chatMigrateMethod:
					return out.Encode(false)
				}
				t.Fatalf("unexpected controller request: %s", req.Method)
				return nil
			}

			var said bytes.Buffer
			if tc.before != nil {
				if out, err := executeSpaceLookupCLI(t, tc.before...); err != nil {
					t.Fatalf("%q: %v\n%s", tc.before, err, out)
				}
				if saved, err := spaceconfig.LoadBootstrap("work"); err != nil || saved.Bundle != current {
					t.Fatalf("%q left the build %+v, %v", tc.before, saved, err)
				}
			}
			if tc.cut {
				if err := runRetainedUpgrade(t.Context(), "work", strings.NewReader(""), &said); !errors.Is(err, lost) {
					t.Fatalf("the interrupted upgrade: %v", err)
				}
				t.Setenv("YOLOCTL_HOME", disk)
				if _, err := agentbox.Load("work", "box-b"); !errors.Is(err, agentbox.ErrSchemaOne) {
					t.Fatalf("box-b after the interruption: %v", err)
				}
				t.Setenv("YOLOCTL_HOME", host)
			}
			for range 2 { // the second one has nothing left to say
				if err := runRetainedUpgrade(t.Context(), "work", strings.NewReader(""), &said); err != nil {
					t.Fatalf("%v\n%s", err, &said)
				}
			}
			var lines string
			for line := range strings.Lines(said.String()) {
				if strings.Contains(line, "yolo.team") {
					lines += line
				}
			}
			if lines != added {
				t.Errorf("said %q, want %q", lines, added)
			}
			t.Setenv("YOLOCTL_HOME", disk)
			for name, want := range boxes {
				if cfg, err := agentbox.Load("work", name); err != nil || !slices.Equal(cfg.Features, want) {
					t.Errorf("%s: %+v, %v", name, cfg, err)
				}
			}
		})
	}
}

// A box that an upgrade keeps gets yolo.team when it's converted later. If its
// file has to be corrected by hand, that edit converts it, so the message names
// yolo.team, and names it again as long as the box is kept.
func TestAKeptBoxGetsTeamWhenItIsConverted(t *testing.T) {
	for _, byHand := range []bool{false, true} {
		t.Run(map[bool]string{false: "the space allows its folder", true: "its file is corrected"}[byHand], func(t *testing.T) {
			f := sessionStepFixture(t, "claude")
			fakeVMCommands(t)
			project, other := canonicalTempDir(t), canonicalTempDir(t)
			allow := func(folders ...string) {
				var mounts []spaceconfig.Mount
				for _, folder := range folders {
					mounts = append(mounts, spaceconfig.Mount{Source: folder, Writable: true})
				}
				saveSpaceForTest(t, "work", project, mounts...)
			}
			allow(project)
			f.cfg.Workdir = agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: other, Canonical: other}
			f.cfg.Mounts, f.cfg.AgentSession, f.cfg.Features = nil, nil, []string{"yolo.chat.skill"}
			current, err := strictyaml.Marshal(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			stored := bytes.Replace(current, []byte("schema_version: 2"), []byte("schema_version: 1"), 1)
			path, err := layout.BoxPath("work", "coder")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, stored, 0o600); err != nil {
				t.Fatal(err)
			}
			upgrade := func() upgradedDeclaration {
				t.Helper()
				row, err := upgradeOneDeclaration(t.Context(), "work", "coder", managedchat.Box{}, nil, func() error { return nil })
				if err != nil {
					t.Fatal(err)
				}
				return row
			}
			for range 2 {
				if row := upgrade(); row.AddedTeam || !strings.Contains(row.Kept, "is not under any mount grant") || !strings.Contains(row.Kept, "to correct the retained settings, add yolo.team to features, then run") {
					t.Fatalf("the kept box: %+v", row)
				}
			}
			if byHand {
				apply, _ := editFixture(t, stored)
				edited := strings.NewReplacer(other, project, "    - yolo.chat.skill\n", "    - yolo.chat.skill\n    - yolo.team\n").Replace(string(current))
				if err := apply(controller.Principal{}, []byte(edited)); err != nil {
					t.Fatalf("the edit that the upgrade names: %v", err)
				}
			} else {
				allow(project, other)
			}
			if row := upgrade(); row.Kept != "" || row.AddedTeam == byHand {
				t.Fatalf("the next upgrade: %+v", row)
			}
			if saved, err := agentbox.Load("work", "coder"); err != nil || !slices.Equal(saved.Features, []string{"yolo.chat.skill", "yolo.team"}) {
				t.Fatalf("saved %+v, %v", saved, err)
			}
		})
	}
}

// The program in the VM only names itself for a member that blocks the upgrade.
// Without its answer the upgrade goes on, and such a member gets the refusal of
// the VM as it is.
func TestSpaceUpgradeGoesOnWithoutTheEarlierProgramsAnswer(t *testing.T) {
	realRead := readRetainedChatInventory
	boot := retainedUpgradeFixture(t, "lima", false)
	pingDeployedController = func(context.Context, *spaceconfig.Bootstrap, string, io.Writer) error { return nil }
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	request, reply := filepath.Join(bin, "request"), filepath.Join(bin, "reply")
	plan, err := json.Marshal(chatUpgradeInventory{Plan: chatDataUpgradePlan{Disk: boot.DiskID}})
	if err != nil {
		t.Fatal(err)
	}
	const refusal = "box codex-box declaration does not match its active membership"
	for name, tc := range map[string]struct {
		answer  string
		err     error
		vm      string
		blocked bool
	}{
		"no answer":                   {err: errors.New("exit status 1"), vm: "cat '" + reply + "'"},
		"not a version":               {answer: "yoloctl", vm: "cat '" + reply + "'"},
		"another build":               {answer: `{"bundle":"another","channel":"release","yoloctl":"v0.5.0"}`, vm: "cat '" + reply + "'"},
		"no answer and such a member": {err: errors.New("exit status 1"), vm: "echo '" + refusal + "' >&2; exit 1", blocked: true},
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(reply, plan, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte("#!/bin/sh\ncat >'"+request+"'\n"+tc.vm+"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			readInstalledUpgradeVersion = func(context.Context, *spaceconfig.Bootstrap, io.Writer) ([]byte, error) {
				return []byte(tc.answer), tc.err
			}
			reader := &retainedChatReader{selected: boot, binary: "inspector"}
			var said bytes.Buffer
			_, err := realRead(t.Context(), reader, boot, true, chatDataUpgradePlan{}, &said)
			if (err != nil) != tc.blocked || strings.Contains(said.String(), refusal) != tc.blocked {
				t.Fatalf("%v\n%s", err, &said)
			}
			var sent chatUpgradeInventoryRequest
			if raw, err := os.ReadFile(request); err != nil || json.Unmarshal(raw, &sent) != nil || sent.MemberBlock || !sent.Participants {
				t.Fatalf("sent %+v, %v", sent, err)
			}
		})
	}
}
