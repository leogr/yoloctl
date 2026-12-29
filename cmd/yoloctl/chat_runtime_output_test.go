package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/resources"
)

// Exercise the lifecycle paths used by chat.ensure and ordinary replacement.
// Only the VM subprocess is substituted. Like a controller worker, stdout is
// the structured response, while nerdctl emits IDs/names and build progress.
func TestChatRuntimeLifecycleKeepsStructuredOutput(t *testing.T) {
	for _, action := range []string{"create", "start-legacy", "recreate-member", "storage-cleanup"} {
		t.Run(action, func(t *testing.T) {
			cfg, callsPath := chatOutputFixture(t, action)
			response, err := os.CreateTemp(t.TempDir(), "response")
			if err != nil {
				t.Fatal(err)
			}
			oldOut := os.Stdout
			os.Stdout = response
			t.Cleanup(func() { os.Stdout = oldOut; _ = response.Close() })
			notice, err := os.CreateTemp(t.TempDir(), "notice")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = notice.Close() })
			c := newChatRuntimeClient(cfg.Space, notice)
			ctx := agentboximage.WithPreparedImage(t.Context(), func(context.Context, agentboximage.PreparedContext) (agentboximage.RuntimeImage, bool, error) {
				return agentboximage.RuntimeImage{Reference: "sha256:" + strings.Repeat("a", 64)}, true, nil
			})
			switch action {
			case "create":
				var policy []byte
				policy, err = agentbox.ComposePolicy(cfg)
				if err == nil {
					err = newManagedLiveApplier(c, notice).Create(ctx, cfg, policy)
				}
			case "start-legacy":
				// A stopped pre-native box is never started: the real native
				// preparation refuses it before effects.
				prepareNativeExistingStart = actualPrepareNativeExistingStart
				err = startExistingAgentboxContainer(t.Context(), c, cfg)
			case "recreate-member":
				var policy []byte
				policy, err = agentbox.ComposePolicy(cfg)
				if err == nil {
					err = newManagedLiveApplier(c, notice).Recreate(ctx, cfg, policy)
				}
			case "storage-cleanup":
				var removed int
				removed, err = nativeStorageCollector(cfg.Space, notice).images(t.Context(), nil)
				if err == nil && removed != 1 {
					t.Fatalf("expected one obsolete image removal, got %d", removed)
				}
			}
			var legacy *agentbox.LegacyRuntimeError
			if (err != nil) != (action == "start-legacy") || action == "start-legacy" && !errors.As(err, &legacy) {
				t.Fatalf("unexpected lifecycle result: %v", err)
			}
			if err == nil {
				// This is the same one-value response written after runtime work.
				if err := json.NewEncoder(response).Encode(managedchat.Status{}); err != nil {
					t.Fatal(err)
				}
			}
			raw, err := os.ReadFile(response.Name())
			if err != nil {
				t.Fatal(err)
			}
			if action == "start-legacy" {
				if len(raw) != 0 {
					t.Fatalf("failed mutation emitted a response: %q", raw)
				}
			} else if err := json.Unmarshal(raw, new(managedchat.Status)); err != nil {
				t.Errorf("lifecycle output corrupted controller Status: %v; raw=%q", err, raw)
			}
			diagnostics, err := os.ReadFile(notice.Name())
			if err != nil {
				t.Fatal(err)
			}
			// stderr diagnostics stay; nerdctl's stdout ID/name echo is not
			// shown.
			// A refused legacy start runs no engine command and emits nothing.
			if (action != "start-legacy") != strings.Contains(string(diagnostics), "fixture stderr") || strings.Contains(string(diagnostics), "fixture stdout") {
				t.Errorf("lifecycle diagnostics changed: %q", diagnostics)
			}
			calls, err := os.ReadFile(callsPath)
			if err != nil {
				t.Fatal(err)
			}
			if action == "start-legacy" && (strings.Contains(string(calls), "nerdctl start") || strings.Contains(string(calls), "binary=/opt/openshell/bin/openshell-sandbox")) {
				t.Fatalf("the refused legacy start ran an effect or read the retired binary: %s", calls)
			}
			want := map[string][]string{
				"create":          {"nerdctl --cgroup-manager systemd run"},
				"recreate-member": {"nerdctl stop --time 30 ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff", "nerdctl rm ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff", "nerdctl --cgroup-manager systemd run"},
				"storage-cleanup": {"nerdctl rmi yoloctl/agentbox-composed:obsolete"},
			}[action]
			for _, command := range want {
				if strings.Count(string(calls), command) != 1 {
					t.Errorf("expected exactly one %q (no replay); calls=%s", command, calls)
				}
			}
		})
	}
}

// actualPrepareNativeExistingStart is the production preparation, kept before
// fixtures substitute it.
var actualPrepareNativeExistingStart = prepareNativeExistingStart

func chatOutputFixture(t *testing.T, action string) (*agentbox.Config, string) {
	t.Helper()
	mountPlaces, clearPlaces := container.MountPlacesFn, container.ClearPlacesFn
	t.Cleanup(func() { container.MountPlacesFn, container.ClearPlacesFn = mountPlaces, clearPlaces })
	container.MountPlacesFn = func(context.Context, string, []container.Place, func(container.Place) bool) error { return nil }
	container.ClearPlacesFn = func(string) error { return nil }
	calls := setupExistingStartFixture(t, "before start")
	cfg, err := agentbox.Load("default", "coder")
	if err != nil {
		t.Fatal(err)
	}
	budget, _ := resources.Workloads(4 * resources.GiB)
	t.Setenv("CHAT_TEST_ACTION", action)
	script := fmt.Sprintf(`#!/bin/sh
set -eu
printf '%%s\n' "$*" >> "$START_TEST_FIXTURE/calls"
case "$*" in *'nerdctl start '*|*' run '*) touch "$START_TEST_FIXTURE/started" ;; esac
case "$*" in
  *'nerdctl ps'*) if [ "$CHAT_TEST_ACTION" = storage-cleanup ] || [ "$CHAT_TEST_ACTION" = ensure-absent ]; then exit 0; fi; printf '{"Names":"coder","Status":"Exited (0)"}\n' ;;
  *'nerdctl images'*) printf '{"Repository":"yoloctl/agentbox-composed","Tag":"obsolete","ID":"sha256:%s"}\n' ;;
  *'nerdctl image inspect'*) printf '[{"Id":"sha256:%s","RepoTags":["yoloctl/agentbox-composed:obsolete"],"Config":{"Labels":{"yoloctl.kind":"composed"}}}]\n' ;;
  *'nerdctl inspect'*) if [ -f "$START_TEST_FIXTURE/started" ] && [ -f "$START_TEST_FIXTURE/running.json" ]; then cat "$START_TEST_FIXTURE/running.json"; else cat "$START_TEST_FIXTURE/drift.json"; fi ;;
  *'cat /sys/fs/cgroup/'*) printf '%d\nmax\n0\nMemTotal: 4194304 kB\nMemAvailable: 100 kB\n' ;;
  *'sudo cat'*) cat "$START_TEST_FIXTURE/policy.yaml" ;;
  *'binary=/opt/openshell/bin/openshell-sandbox'*'sha256sum --check --status'*) exit 0 ;;
  *'nerdctl --cgroup-manager systemd run'*|*'nerdctl start ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff'*|*'nerdctl stop --time 30 ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff'*|*'nerdctl rm ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff'*|*'nerdctl rmi yoloctl/agentbox-composed:obsolete'*)
    printf 'fixture stdout: container ID/name\n'
    printf 'fixture stderr: progress\n' >&2
    test "$CHAT_TEST_ACTION" != start-failure ;;
  *'sudo tee '*) cat >/dev/null ;;
  *'tar -xf -'*) cat >/dev/null ;;
  *'sudo socat '*) exit 1 ;;
  *' test -w '*|*'sudo mkdir -p '*|*' mkdir -p '*|*'sudo chmod '*|*'sudo chown '*|*'sudo rm -rf '*|*' rm -rf '*|*'systemctl '*|*'buildctl debug workers'*) exit 0 ;;
  *) printf 'unexpected fixture command: %%s\n' "$*" >&2; exit 42 ;;
esac
`, strings.Repeat("a", 64), strings.Repeat("a", 64), budget.Max)
	if err := os.WriteFile(filepath.Join(filepath.Dir(calls), "limactl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return cfg, calls
}
