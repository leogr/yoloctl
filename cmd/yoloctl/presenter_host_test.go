package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/spacelock"
)

// space stop names its space as an argument: a card pins the pane's space
// there, so a trial Follow in a dev window shows and runs "space stop trial".
func TestSpaceStopPinsThePanesSpace(t *testing.T) {
	root := newClientRootCmd()
	for _, tc := range []struct{ in, want string }{
		{"space stop", "space stop trial"},
		{"space stop prod", "space stop prod"},
		{"space list", "space list"}, // its argument means one space, not this one
	} {
		got, ok := pinCommand(root, strings.Fields(tc.in), "trial")
		if !ok || strings.Join(got, " ") != tc.want {
			t.Errorf("%q: %q", tc.in, got)
		}
	}
}

// The host lines ask first, with the words their flags give, and only those.
func TestHostLines(t *testing.T) {
	root := newClientRootCmd()
	for _, tc := range []struct {
		line, source string
		want         []string
		ok           bool
	}{
		{"space list", "dev", []string{warnHostWideRead}, true},
		{"space list --json", "dev", []string{warnHostWideRead}, true},
		{"box list --all-spaces", "dev", []string{warnHostWideRead}, true},
		{"box list --all-spaces --running", "dev", []string{warnHostWideRead}, true},
		{"box list --space dev", "dev", nil, true},
		{"space stop dev", "dev", []string{warnSpaceStop}, true},
		{"space stop prod", "dev", []string{warnSpaceStop, warnOtherSpace}, true}, // another space
		{"space list trial", "dev", nil, false},
	} {
		p, err := presentArgv(root, strings.Fields(tc.line), tc.source)
		if (err == nil) != tc.ok {
			t.Errorf("%q: %v", tc.line, err)
			continue
		}
		if !tc.ok {
			continue
		}
		got := lineWarning(p, runTarget{})
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q: %v, want %v", tc.line, got, tc.want)
		}
		class := controller.PresentRun
		if len(got) > 0 {
			class = controller.PresentConfirm
		}
		if !lineClassFits(p, class, got) {
			t.Errorf("%q: its own class does not fit", tc.line)
		}
		// A forged one click, or a Confirm naming other words, never fits.
		if len(got) > 0 && lineClassFits(p, controller.PresentRun, nil) {
			t.Errorf("%q fits a one-click class", tc.line)
		}
		if len(got) > 0 && lineClassFits(p, controller.PresentConfirm, []string{warnContainer}) {
			t.Errorf("%q fits other words", tc.line)
		}
	}
}

// The cards: a host-wide read names every space, space stop the pane's.
func TestHostChips(t *testing.T) {
	reply := runTargetReply{DiskID: testDisk, Boxes: []runTarget{}}
	for line, label := range map[string]string{
		"space list":            "⚠ Confirm · every space on this host",
		"box list --all-spaces": "⚠ Confirm · every space on this host",
		"space stop":            "⚠ Confirm · dev",
	} {
		if card := runCard(t, answeredRun(reply, nil), line, testDisk); card.Label != label {
			t.Errorf("%s: %+v", line, card)
		}
	}
}

// The card and window keep their disk identities while the real host
// handler acquires the lock and reads the current target bootstrap.
func TestPresentedSpaceStopChecksTheDisk(t *testing.T) {
	const replacementDisk = "11111111111111111111111111111111"
	for _, tc := range []struct {
		name, line, target string
		replaceDisk        bool
		refuse             bool
	}{
		{"own space replaced", "space stop", "dev", true, true},
		{"explicit own space", "space stop dev", "dev", true, true},
		{"other target replaced", "space stop prod", "prod", true, true},
		{"other target matches", "space stop prod", "prod", false, false},
		{"same disk new generation", "space stop", "dev", false, false},
		{"ordinary stop", "", "dev", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := presented
			t.Cleanup(func() { presented = previous })
			presented = nil
			t.Setenv("YOLOCTL_HOME", t.TempDir())
			bin := t.TempDir()
			t.Setenv("PATH", bin)
			calls := filepath.Join(bin, "calls")
			t.Setenv("YOLO_TEST_VM_CALLS", calls)
			t.Setenv("YOLO_TEST_VM_NAME", "yolo-"+tc.target)
			const script = `#!/bin/sh
printf '%s\n' "$*" >> "$YOLO_TEST_VM_CALLS"
[ "$*" = "list --format json" ] || exit 97
printf '{"name":"%s","status":"Stopped"}\n' "$YOLO_TEST_VM_NAME"
`
			if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}

			boot := saveSpaceLookupFixture(t, tc.target)
			boot.DiskID = testDisk
			if tc.target != "dev" {
				source := saveSpaceLookupFixture(t, "dev")
				source.DiskID = testDisk
				if err := source.Save(); err != nil {
					t.Fatal(err)
				}
				boot.DiskID = prodDisk
			}
			boot.VM.LimaHome = t.TempDir()
			if err := os.Mkdir(filepath.Join(boot.VM.LimaHome, "yolo-"+tc.target), 0700); err != nil {
				t.Fatal(err)
			}
			if err := boot.Save(); err != nil {
				t.Fatal(err)
			}

			root := newClientRootCmd()
			args := []string{"space", "stop", tc.target}
			if tc.line != "" {
				reply := runTargetReply{DiskID: boot.DiskID, Boxes: []runTarget{}}
				r := answeredRun(reply, nil)
				if tc.target != "dev" {
					r = withOther(t, reply, false, false)
				}
				card := runCard(t, r, tc.line, testDisk)
				target, disk, box := markdownview.RunTarget(card.Chip.Extra)
				warning, confirm := markdownview.RunConfirm(card.Chip.Extra)
				if !confirm || target != tc.target || disk != boot.DiskID || card.Chip.Value != strings.Join(args, " ") {
					t.Fatalf("unexpected stop card: %+v", card)
				}
				decision, err := presentRunForTUI(card.Chip.Value, r.windowSpace, disk, box, controller.PresentConfirm, strings.Split(warning, ","))
				if err != nil {
					t.Fatal(err)
				}
				t.Setenv(presentEnv, strings.TrimPrefix(decision.Env, presentEnv+"="))
				if err := claimPresent(); err != nil {
					t.Fatal(err)
				}
				args = decision.Argv
				if err := checkPresentedCommand(root, args); err != nil {
					t.Fatal(err)
				}
			}

			replacement := *boot
			replacement.Generation = "replacement-generation"
			if tc.replaceDisk {
				replacement.DiskID = replacementDisk
			}
			var events []spacelock.Event
			ctx := spacelock.WithObserver(t.Context(), func(_ context.Context, event spacelock.Event) {
				events = append(events, event)
				if len(events) == 1 && event.Space == tc.target && event.Exclusive && event.Held {
					if err := replacement.Save(); err != nil {
						t.Error(err)
					}
				}
			})
			var output bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &output))
			root.SetOut(&output)
			root.SetErr(&output)
			root.SetArgs(args)
			err := root.ExecuteContext(ctx)
			if len(events) != 2 || !events[0].Held || events[1].Held || !events[0].Exclusive ||
				events[0].Space != tc.target || events[0].Token != events[1].Token {
				t.Fatalf("expected one exclusive lifecycle lock and release for %s, got %+v", tc.target, events)
			}
			log, logErr := os.ReadFile(calls)
			if tc.refuse {
				want := fmt.Sprintf("Space %[1]s is now on a different disk. Nothing was stopped. If you want to stop the space now named %[1]s, run yoloctl space stop %[1]s on the host.", tc.target)
				if !errors.Is(logErr, os.ErrNotExist) {
					t.Errorf("expected zero VM calls, got %q (%v)", log, logErr)
				}
				if err == nil || err.Error() != want || classifyError(err) != exitUser {
					t.Errorf("stop error = %v, want user error %q", err, want)
				}
				if strings.Contains(output.String(), "Stopped space "+tc.target) {
					t.Errorf("refused stop reported success: %q", &output)
				}
				return
			}
			if err != nil || logErr != nil || string(log) != "list --format json\n" {
				t.Fatalf("expected a successful stop after inventory, got %v, VM calls %q (%v)", err, log, logErr)
			}
		})
	}
}

// A host command's chip attaches nothing to any controller request.
func TestHostClaimsBindNoController(t *testing.T) {
	previous := presented
	t.Cleanup(func() { presented = previous })
	for _, w := range []string{warnHostWideRead, warnSpaceStop} {
		presented = &presentClaim{Class: controller.PresentConfirm, Space: "dev", DiskID: testDisk, Warning: []string{w}}
		req := controller.Request{Method: "box.list", Space: "prod"}
		if err := presentRequest(&req, controllerTarget{Space: "prod", DiskID: "22222222222222222222222222222222"}); err != nil || req.Present != nil {
			t.Errorf("%s: %v %+v", w, err, req.Present)
		}
	}
}
