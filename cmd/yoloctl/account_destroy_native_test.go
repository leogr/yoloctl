package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/accountstate"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/spf13/cobra"
)

const accountDestroyChild = "YOLOCTL_TEST_ACCOUNT_DESTROY"

// `account destroy` runs in the space's controller, which keeps the box
// declarations in its own folder. A box that selects the account, or whose
// account is unknown, blocks the destroy without --force, also when it is
// stopped: the native login and the account stay. The native controller is
// configured once per process, so a child runs it.
func TestAccountDestroyInTheControllerSeesTheSpacesBoxes(t *testing.T) {
	if os.Getenv(accountDestroyChild) == "" {
		runNativeChild(t, t.Name(), accountDestroyChild)
		return
	}
	nativeChatFenceSpace(t) // no box of space work has a container
	previous, ensure, stop := accountStateOperation, accountEnsureSpace, accountStopUsers
	t.Cleanup(func() { accountStateOperation, accountEnsureSpace, accountStopUsers = previous, ensure, stop })
	accountEnsureSpace = func(context.Context, string) error { return nil }
	accountStopUsers = func(context.Context, string, string, bool, io.Writer) error { return nil }
	selecting := func(name string) string {
		return "schema_version: 1\nname: writer\nspace: work\nagent: claude\naccount: " + name + "\nunknown_field: true\n"
	}
	for _, tc := range []struct {
		name, raw string // the declaration of box writer; empty: a valid one that selects personal
		force     bool
		refusal   string // empty: the account is destroyed
	}{
		{name: "stopped box", refusal: "refusing to destroy account personal while boxes select it"},
		{name: "stopped box, forced", force: true},
		{name: "unreadable, selects it", raw: selecting("personal"), refusal: "refusing to destroy account personal while boxes select it"},
		{name: "unreadable, selects another", raw: selecting("other")},
		{name: "unreadable, names no account", raw: "name: writer\nspace: work\nagent: claude\n", refusal: "cannot determine references in box work/writer manifest"},
		{name: "empty", raw: "\n", refusal: "cannot determine references in box work/writer manifest"},
		{name: "unreadable, no agent", raw: "name: writer\nspace: work\nagent: none\nunknown_field: true\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var state []string
			accountStateOperation = func(_ context.Context, _ string, req accountstate.Request) (accountstate.Result, error) {
				state = append(state, req.Action+" "+req.Account)
				return accountstate.Result{}, nil
			}
			if err := account.New("work", "personal").Save(); err != nil {
				t.Fatal(err)
			}
			path, err := layout.BoxPath("work", "writer")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Remove(path) })
			if tc.raw == "" {
				box := &agentbox.Config{Name: "writer", Space: "work", ID: agentbox.NewIdentity(), Agent: "claude", Account: "personal",
					Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir()}
				if err := box.Save(); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tc.raw), 0o600); err != nil {
					t.Fatal(err)
				}
				if _, err := agentbox.Load("work", "writer"); err == nil {
					t.Fatal("control: the declaration can be read")
				}
			}
			var stderr bytes.Buffer
			defer bindCLITestLogger(t, &stderr)()
			cmd := &cobra.Command{}
			cmd.SetContext(t.Context())
			cmd.SetErr(&stderr)
			err = runAccountDestroy(cmd, "work", "personal", tc.force, true)
			exists, _ := account.Exists("work", "personal")
			if tc.refusal == "" {
				if err != nil || exists || len(state) != 1 || state[0] != "remove personal" {
					t.Fatalf("want the account destroyed: %v, still there %v, native state %v", err, exists, state)
				}
				return
			}
			if err == nil || !IsUserError(err) || !strings.Contains(err.Error(), tc.refusal) || !strings.Contains(stderr.String(), "work/writer") {
				t.Errorf("error %v, want %q and the box named in %q", err, tc.refusal, stderr.String())
			}
			if !exists || len(state) != 0 {
				t.Errorf("a refused destroy changed something: account still there %v, native state %v", exists, state)
			}
		})
	}
}
