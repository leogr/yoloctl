package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/accountstate"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/spf13/cobra"
)

// A forced destroy removes a login only after its boxes stopped. A stop error
// that says "not found" is no proof: a tool in the VM may be missing while
// the box runs on.
func TestAccountForcedDestroyNeedsItsBoxesStopped(t *testing.T) {
	const (
		toolMissing = "sudo: systemctl: command not found"
		id          = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		running     = `[{"Id":"` + id + `","Name":"writer","State":{"Status":"running","Running":true,"Pid":7,"StartedAt":"2026-12-22T01:00:00Z"}}]`
		stopped     = `[{"Id":"` + id + `","Name":"writer","State":{"Status":"exited","Running":false,"Pid":0,"StartedAt":"2026-12-22T01:00:00Z"}}]`
	)
	for _, tc := range []struct {
		name, stopError string
		inspect, stderr string // the new lookup: its JSON, or its failure
		destroyed       bool
	}{
		{"another error", "exit status 1", stopped, "", false},
		{"not found, still running", toolMissing, running, "", false},
		{"not found, lookup fails", toolMissing, "", toolMissing, false},
		{"not found, stopped", toolMissing, stopped, "", true},
		{"not found, gone", "no such container: writer", "", "1 errors: [no such object writer]", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeLima(t)
			createTestSpace(t, "work")
			binary, err := exec.LookPath("limactl")
			if err != nil {
				t.Fatal(err)
			}
			script, err := os.ReadFile(binary)
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("FAKE_INSPECT", tc.inspect)
			t.Setenv("FAKE_INSPECT_ERROR", tc.stderr)
			const shell = "elif args[0] == 'shell':"
			if strings.Count(string(script), shell) != 1 {
				t.Fatal("setup: the fake VM has no shell branch")
			}
			script = []byte(strings.Replace(string(script), shell, shell+`
    if 'nerdctl' in args and 'ps' in args:
        print(json.dumps(dict(Names='writer', Status='Up 1 minute', Labels='yoloctl.agent=claude,yoloctl.account=personal,yoloctl.agentbox=writer,yoloctl.space=work')))
        sys.exit(0)
    if args[-5:] == ['nerdctl', 'inspect', '--type', 'container', 'writer']:
        if os.environ['FAKE_INSPECT_ERROR']:
            sys.stderr.write(os.environ['FAKE_INSPECT_ERROR'] + '\n')
            sys.exit(1)
        print(os.environ['FAKE_INSPECT'])
        sys.exit(0)`, 1))
			if err := os.WriteFile(binary, script, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := account.New("work", "personal").Save(); err != nil {
				t.Fatal(err)
			}
			box := &agentbox.Config{Name: "writer", Space: "work", ID: agentbox.NewIdentity(), Agent: "claude", Account: "personal",
				Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir()}
			if err := box.Save(); err != nil {
				t.Fatal(err)
			}

			holder, unforward, stop, reap := lifecycleStopHolderUnit, lifecycleUnforwardAgentbox, lifecycleStopAgentboxContainer, lifecycleReapOrphanedNetns
			state, ensure := accountStateOperation, accountEnsureSpace
			t.Cleanup(func() {
				lifecycleStopHolderUnit, lifecycleUnforwardAgentbox, lifecycleStopAgentboxContainer, lifecycleReapOrphanedNetns = holder, unforward, stop, reap
				accountStateOperation, accountEnsureSpace = state, ensure
			})
			lifecycleStopHolderUnit = func(context.Context, *container.Client, string) error { return nil }
			lifecycleUnforwardAgentbox = func(context.Context, *container.Client, string) error { return errors.New(tc.stopError) }
			lifecycleStopAgentboxContainer = func(context.Context, *container.Client, string) error {
				t.Error("setup: the failed step comes before the container stop")
				return nil
			}
			lifecycleReapOrphanedNetns = func(context.Context, string, io.Writer) error { return nil }
			accountEnsureSpace = func(context.Context, string) error { return nil }
			var removed []string
			accountStateOperation = func(_ context.Context, _ string, req accountstate.Request) (accountstate.Result, error) {
				removed = append(removed, req.Action+" "+req.Account)
				return accountstate.Result{}, nil
			}

			var stderr bytes.Buffer
			defer bindCLITestLogger(t, &stderr)()
			cmd := &cobra.Command{}
			cmd.SetContext(t.Context())
			cmd.SetErr(&stderr)
			err = runAccountDestroy(cmd, "work", "personal", true, true)
			exists, existsErr := account.Exists("work", "personal")
			if existsErr != nil {
				t.Fatal(existsErr)
			}
			if tc.destroyed {
				if err != nil || exists || len(removed) == 0 {
					t.Fatalf("destroy = %v, account still there %v, state requests %q\n%s", err, exists, removed, stderr.String())
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.stopError) || !exists || len(removed) != 0 {
				t.Fatalf("destroy = %v, account still there %v, state requests %q\n%s", err, exists, removed, stderr.String())
			}
		})
	}
}

// In the controller the stop itself looks the box up first. A lookup that
// failed with "not found" stopped nothing, so it is no proof either.
func TestAccountForcedDestroyNeedsTheFirstLookup(t *testing.T) {
	const child = "YOLOCTL_TEST_ACCOUNT_DESTROY_NATIVE"
	if os.Getenv(child) == "" {
		runNativeChild(t, "TestAccountForcedDestroyNeedsTheFirstLookup", child)
		return
	}
	nativeChatFenceSpace(t)
	const (
		id      = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		running = `[{"Id":"` + id + `","Name":"writer","State":{"Status":"running","Running":true,"Pid":7,"StartedAt":"2026-12-22T01:00:00Z"}}]`
		failure = "snapshot not found"
		gone    = "1 errors: [no such object writer]"
	)
	state, ensure := accountStateOperation, accountEnsureSpace
	t.Cleanup(func() { accountStateOperation, accountEnsureSpace = state, ensure })
	accountEnsureSpace = func(context.Context, string) error { return nil }
	for _, tc := range []struct {
		name, first string
		destroyed   bool
	}{{"lookup fails", failure, false}, {"gone", gone, true}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("FAKE_DIR", dir)
			t.Setenv("FAKE_FIRST", tc.first)
			t.Setenv("FAKE_NEXT", running)
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			const nerdctl = `#!/bin/sh
case "$1" in
ps) echo '{"Names":"writer","Status":"Up 1 minute","Labels":"yoloctl.agent=claude,yoloctl.account=personal,yoloctl.agentbox=writer,yoloctl.space=work"}' ;;
inspect)
	echo inspect >>"$FAKE_DIR/calls"
	if [ "$(wc -l <"$FAKE_DIR/calls")" -eq 1 ]; then echo "$FAKE_FIRST" >&2; exit 1; fi
	echo "$FAKE_NEXT" ;;
*) echo "unexpected: $*" >&2; exit 97 ;;
esac
`
			if err := os.WriteFile(filepath.Join(dir, "nerdctl"), []byte(nerdctl), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := account.New("work", "personal").Save(); err != nil {
				t.Fatal(err)
			}
			var removed []string
			accountStateOperation = func(_ context.Context, _ string, req accountstate.Request) (accountstate.Result, error) {
				removed = append(removed, req.Action+" "+req.Account)
				return accountstate.Result{}, nil
			}
			var stderr bytes.Buffer
			defer bindCLITestLogger(t, &stderr)()
			cmd := &cobra.Command{}
			cmd.SetContext(t.Context())
			cmd.SetErr(&stderr)
			err := runAccountDestroy(cmd, "work", "personal", true, true)
			exists, existsErr := account.Exists("work", "personal")
			if existsErr != nil {
				t.Fatal(existsErr)
			}
			if tc.destroyed {
				if err != nil || exists || len(removed) == 0 {
					t.Fatalf("destroy = %v, account still there %v, state requests %q\n%s", err, exists, removed, stderr.String())
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.first) || !exists || len(removed) != 0 {
				t.Fatalf("destroy = %v, account still there %v, state requests %q\n%s", err, exists, removed, stderr.String())
			}
		})
	}
}

// nerdctl also answers for a name that another container's ID starts with.
// Box c1 without a container is gone then too: it restarts, and it does not
// keep a forced account destroy waiting. The other container is not touched.
func TestAnotherContainersIDPrefixProvesTheBoxGone(t *testing.T) {
	const child = "YOLOCTL_TEST_ID_PREFIX_NATIVE"
	if os.Getenv(child) == "" {
		runNativeChild(t, "TestAnotherContainersIDPrefixProvesTheBoxGone", child)
		return
	}
	nativeChatFenceSpace(t)
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	peer := "c10b" + strings.Repeat("0", 60)
	script := "#!/bin/sh\ntest \"$*\" = 'inspect --type container c1' || exit 97\n" +
		`echo '[{"Id":"` + peer + `","Name":"peer","State":{"Status":"running","Running":true,"Pid":7},"Config":{"Labels":{"nerdctl/name":"peer"}}}]'` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "nerdctl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	c := container.New("work")
	if retired, err := stopAgentboxRuntimeRetiring(t.Context(), c, "work", "c1", io.Discard); retired != nil || err != nil {
		t.Fatalf("the restart's stop: %v %v", retired, err)
	}
	if !consumerStopped(t.Context(), c, "c1") {
		t.Fatal("the account's box still counts as running")
	}
}
