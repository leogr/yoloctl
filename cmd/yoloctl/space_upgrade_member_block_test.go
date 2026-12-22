package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

func TestSpaceUpgradeMemberBlockNamesTheBuildOfTheSpace(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLOCTL_HOME", "")
	old := strings.Repeat("a", 32)
	path := filepath.Join(home, ".local", "share", "yoloctl", "bundles", "v0.5.0-"+runtime.GOOS+"-"+runtime.GOARCH+"-"+old, "yoloctl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	const (
		gemini   = "Box gem uses Gemini, which this build no longer has, so space work can't be upgraded yet."
		gone     = "Box codex-box no longer exists, but it's still a member of the chat, so space work can't be upgraded yet."
		same     = " Nothing in the space was changed."
		booted   = " The space was started to check its chat room and is running."
		edit     = "\nIn the editor, change agent, for example to pi. If they are there, remove gemini under features and the mount at /home/sandbox/.gemini. Then run yoloctl space upgrade work again."
		again    = "\nThen run yoloctl space upgrade work again."
		stays    = " with the yoloctl that this space still runs:\n  "
		download = " with yoloctl v0.5.0. Download it from https://github.com/leogr/yoloctl/releases/tag/v0.5.0, unpack it, and run this in the unpacked folder, without installing it:\n  ./yoloctl "
	)
	usesGemini, isGone := &upgradeMemberBlock{Box: "gem"}, &upgradeMemberBlock{Box: "codex-box", Gone: true}
	release := retainedChatReader{upgradeVersion: "v0.5.0", upgradeRelease: true}
	started := release
	started.started = true
	for _, tc := range []struct {
		name      string
		block     *upgradeMemberBlock
		reader    retainedChatReader
		installed bool
		invoking  string
		want      string // empty keeps the general refusal
	}{
		{"Gemini", usesGemini, release, true, "new",
			gemini + same + " Choose another agent" + stays + path + " box edit gem --space work" + edit},
		{"Gemini, space was stopped", usesGemini, started, true, "new",
			gemini + same + booted + " Choose another agent" + stays + path + " box edit gem --space work" + edit},
		{"Gemini, old build is gone", usesGemini, release, false, "new",
			gemini + same + " Choose another agent" + download + "box edit gem --space work" + edit},
		{"no box", isGone, release, true, "new",
			gone + same + " Remove the member" + stays + path + " chat revoke codex-box --space work" + again},
		{"no box, space was stopped, old build is gone", isGone, started, false, "new",
			gone + same + booted + " Remove the member" + download + "chat revoke codex-box --space work" + again},
		{"own build", isGone, retainedChatReader{upgradeVersion: "v0.5.0"}, true, "new",
			gone + same + " Remove the member" + stays + path + " chat revoke codex-box --space work" + again},
		{"own build is not installed", isGone, retainedChatReader{upgradeVersion: "v0.5.0"}, false, "new", ""},
		{"space runs this build", isGone, retainedChatReader{}, false, old, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.installed {
				if err := os.WriteFile(path, nil, 0o700); err != nil {
					t.Fatal(err)
				}
				defer func() { _ = os.Remove(path) }()
			}
			where, program, named := tc.reader.selectedProgram(&spaceconfig.Bootstrap{Name: "work", Bundle: old}, tc.invoking)
			if named != (tc.want != "") {
				t.Fatalf("named the build: %v", named)
			}
			if !named {
				return
			}
			err := tc.reader.memberBlockError("work", where, program, tc.block)
			if err.Error() != tc.want || !IsUserError(err) {
				t.Fatalf("got:\n%s\nwant:\n%s", err, tc.want)
			}
		})
	}
}

// chat revoke reads a name of 32 hex characters as a member ID, here another
// member's, so the command gives the ID of the member that blocks.
func TestSpaceUpgradeMemberBlockRevokesTheMemberItNames(t *testing.T) {
	other, gone := strings.Repeat("a", 32), strings.Repeat("b", 32)
	for name, want := range map[string]string{"codex-box": "codex-box", other: gone} {
		room := &managedchat.Room{Members: []managedchat.Member{{ID: other, Name: "worker"}, {ID: gone, Name: name}}}
		block := findUpgradeMemberBlock([]boxstate.Box{{Name: "worker"}}, room)
		if block == nil {
			t.Fatalf("no block for %s", name)
		}
		text := (&retainedChatReader{}).memberBlockError("work", "it:", "yoloctl", block).Error()
		_, command, _ := strings.Cut(text, " chat revoke ")
		target, _, _ := strings.Cut(command, " ")
		member, err := room.RevokeTarget(target)
		if err != nil || member.ID != gone || target != want || !strings.HasPrefix(text, "Box "+name+" no longer exists,") {
			t.Fatalf("revokes %+v, %v: %s", member, err, text)
		}
	}
}

// The host asks for the block only when it can name the command, and turns the
// reply of the VM into the message.
func TestSpaceUpgradeSaysTheMemberBlockOfTheVM(t *testing.T) {
	realRead := readRetainedChatInventory
	boot := retainedUpgradeFixture(t, "lima", false)
	readRetainedChatInventory = realRead
	pingDeployedController = func(context.Context, *spaceconfig.Bootstrap, string, io.Writer) error { return nil }
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	request, reply := filepath.Join(bin, "request"), filepath.Join(bin, "reply")
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte("#!/bin/sh\ncat > '"+request+"'\ncat '"+reply+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, release := range []bool{true, false} {
		snapshot := chatUpgradeInventory{Plan: chatDataUpgradePlan{Disk: boot.DiskID}}
		if release {
			snapshot.MemberBlock = &upgradeMemberBlock{Box: "codex-box", Gone: true}
		}
		raw, err := json.Marshal(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(reply, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		reader := &retainedChatReader{selected: boot, binary: "inspector", upgradeSource: boot, upgradeVersion: "v0.5.0", upgradeRelease: release}
		_, err = readRetainedChatInventory(t.Context(), reader, boot, true, chatDataUpgradePlan{}, io.Discard)
		if release && (err == nil || !strings.HasPrefix(err.Error(), "Box codex-box no longer exists,") || !strings.Contains(err.Error(), "\n  YOLOCTL_HOME="+os.Getenv("YOLOCTL_HOME")+" ./yoloctl chat revoke codex-box --space "+boot.Name+"\n")) || !release && err != nil {
			t.Fatalf("release %v: %v", release, err)
		}
		var sent chatUpgradeInventoryRequest
		if raw, err := os.ReadFile(request); err != nil || json.Unmarshal(raw, &sent) != nil || sent.MemberBlock != release || !sent.Participants {
			t.Fatalf("release %v sent %+v, %v", release, sent, err)
		}
	}
}

func TestSpaceUpgradeNamesTheWayOutOfMaintenance(t *testing.T) {
	boot := retainedUpgradeFixture(t, "firecracker", false)
	controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{Status: "Running"}, true, nil
	}
	readRetainedChatInventory = func(ctx context.Context, _ *retainedChatReader, b *spaceconfig.Bootstrap, _ bool, _ chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
		return chatUpgradeInventory{}, retainedChatReadError(ctx, b, &controller.ExitError{Status: 1, Message: controller.InMaintenance})
	}
	const want = "Space fixture is still closed by an earlier command that didn't finish. Wait until running work is done, such as an image build. Then run yoloctl space stop fixture && yoloctl space upgrade fixture. Stopping the space ends everything that still runs in it."
	for _, answer := range []string{"y\n", "n\n"} { // the room check runs after either VM answer
		if err := runRetainedUpgrade(t.Context(), boot.Name, strings.NewReader(answer), io.Discard); err == nil || err.Error() != want {
			t.Fatalf("answer %q: %v", answer, err)
		}
	}
}
