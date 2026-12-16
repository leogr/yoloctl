package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/trigger"
)

func TestBoxReplacementPublishesOnlyTheObservedReplacementInOrder(t *testing.T) {
	cfg := &agentbox.Config{ID: agentbox.NewIdentity(), Space: "dev", Name: "writer",
		Triggers: trigger.List{
			{Name: "first-start", On: trigger.BoxStarted},
			{Name: "first-recreate", On: trigger.BoxRecreated},
			{Name: "second-recreate", On: trigger.BoxRecreated},
		}}
	saveSpaceForTest(t, cfg.Space, t.TempDir())
	stubReplacementStart(t, cfg.Name)
	c := container.New(cfg.Space)
	box := func(id, start string, running bool) *container.Details {
		d := &container.Details{ID: id, Name: cfg.Name, Running: running, StartedAt: start,
			Labels: map[string]string{agentbox.LabelAgentbox: cfg.Name, agentbox.LabelSpace: cfg.Space}}
		if running {
			d.Status, d.PID = "running", 42
		} else {
			d.Status, d.InactiveTaskFieldsObserved = "exited", true
		}
		return d
	}
	before, live, stopped := box(besideT, "old-run", false), box(besideC, "new-run", true), box(besideC, "new-run", false)
	for _, tc := range []struct {
		name  string
		after *container.Details
		fail  bool
		want  []trigger.Event
	}{
		{"existing replacement", live, false, []trigger.Event{trigger.BoxRecreated, trigger.BoxStarted}},
		{"replacement observed stopped", stopped, false, []trigger.Event{trigger.BoxRecreated}},
		{"rollback to old container", before, false, nil},
		{"unrelated replacement", box(besideC, "other-run", true), false, nil},
		{"missing replacement", nil, false, nil},
		{"failed replacement", live, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var facts []controller.LifecycleFact
			ctx := container.WithExpectedRuns(captureLifecycleForTest(t, &facts))
			reads := 0
			failed := errors.New("replacement failed")
			a := managedApplier{
				inner: &qualifiedRecreateInner{
					preflight: func(context.Context, *agentbox.Config, []byte) error { return nil },
					recreate: func(ctx context.Context, _ *agentbox.Config, _ []byte) error {
						if err := c.Start(ctx, besideC); err != nil {
							return err
						}
						if tc.fail {
							return failed
						}
						return nil
					},
				},
				inspect: func(context.Context, string) (*container.Details, error) {
					reads++
					if reads == 1 {
						return before, nil
					}
					return tc.after, nil
				},
				cleanup: func(context.Context, *agentbox.Config) (bool, error) { return true, nil },
			}
			err := a.Recreate(ctx, cfg, nil)
			if tc.fail && !errors.Is(err, failed) || !tc.fail && err != nil {
				t.Fatalf("recreate result = %v", err)
			}
			var events []trigger.Event
			for _, fact := range facts {
				events = append(events, fact.Event)
				if fact.Event == trigger.BoxRecreated {
					wantState := "stopped"
					if tc.after.Running {
						wantState = "running"
					}
					if fact.PreviousRun.ID != before.ID || fact.Run != container.RunOf(tc.after) || fact.State != wantState ||
						len(fact.Entries) != 2 || fact.Entries[0].Name != "first-recreate" || fact.Entries[1].Name != "second-recreate" {
						t.Fatalf("wrong replacement evidence: %+v", fact)
					}
				} else if len(fact.Entries) != 1 || fact.Entries[0].Name != "first-start" {
					t.Fatalf("wrong start entries: %+v", fact)
				}
			}
			if !slices.Equal(events, tc.want) {
				t.Fatalf("events = %v, want %v", events, tc.want)
			}
			if tc.fail && reads != 1 || !tc.fail && reads != 2 {
				t.Fatalf("unexpected reads after replacement: %d", reads)
			}
		})
	}
}

func stubReplacementStart(t *testing.T, box string) {
	t.Helper()
	bin := t.TempDir()
	t.Setenv("LIMA_HOME", t.TempDir())
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := fmt.Sprintf(`#!/bin/sh
case "$*" in
  *'nerdctl inspect'*)
    printf '%%s\n' '[{"Id":"%s","Name":"%s","State":{"Status":"running","Running":true,"Pid":42,"StartedAt":"new-run"}}]' ;;
  *'nerdctl start'*) printf '%%s\n' '%s' ;;
  *) exit 42 ;;
esac
`, besideC, box, besideC)
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
}

type chatMemberEventApplier struct {
	fakeManagedInner
	start func(context.Context) error
}

func (a *chatMemberEventApplier) Create(ctx context.Context, _ *agentbox.Config, _ []byte) error {
	return a.start(ctx)
}

func (a *chatMemberEventApplier) Recreate(ctx context.Context, _ *agentbox.Config, _ []byte) error {
	return a.start(ctx)
}

func TestReconcilePublishesReplacementOrInitialStart(t *testing.T) {
	for _, tc := range []struct {
		name   string
		exists bool
		want   []trigger.Event
	}{
		{"existing member", true, []trigger.Event{trigger.BoxRecreated, trigger.BoxStarted}},
		{"absent member", false, []trigger.Event{trigger.BoxStarted}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReplacementFixture(t)
			cfg := f.cfg
			for i, event := range []trigger.Event{trigger.BoxRecreated, trigger.BoxStarted} {
				cfg.Triggers = append(cfg.Triggers, trigger.Entry{
					Name: fmt.Sprintf("event-%d", i), On: event,
					Run: trigger.Action{Command: []string{"box", "show", cfg.Name}},
				})
			}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			f.actual.Exists = tc.exists
			stubReplacementStart(t, cfg.Name)
			memberCreated := false
			managedReconcileRuntime = func(c *container.Client, _ io.Writer) (agentbox.StateInspector, agentbox.Applier) {
				return fixedInspector{state: &f.actual}, managedApplier{
					inner: &chatMemberEventApplier{start: func(ctx context.Context) error {
						if err := c.Start(ctx, besideC); err != nil {
							return err
						}
						memberCreated = true
						return nil
					}},
					inspect: func(context.Context, string) (*container.Details, error) {
						d := &container.Details{ID: besideT, Name: cfg.Name, StartedAt: "old-run", Status: "exited",
							InactiveTaskFieldsObserved: true,
							Labels:                     map[string]string{agentbox.LabelAgentbox: cfg.Name, agentbox.LabelSpace: cfg.Space}}
						if memberCreated {
							d.ID, d.StartedAt, d.PID = besideC, "new-run", 42
							d.Status, d.Running, d.InactiveTaskFieldsObserved = "running", true, false
						}
						return d, nil
					},
					cleanup: func(context.Context, *agentbox.Config) (bool, error) { return true, nil },
				}
			}
			var events []controller.LifecycleFact
			ctx := captureLifecycleForTest(t, &events)
			lock, err := lockSessionBoxFn(cfg.Space, cfg.Name)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Release()
			if _, err := reconcileManaged(agentbox.WithChatRecreate(container.WithExpectedRuns(ctx)),
				lock, container.New(cfg.Space), cfg, io.Discard); err != nil {
				t.Fatal(err)
			}
			var got []trigger.Event
			for _, event := range events {
				got = append(got, event.Event)
				if event.Run.ID != besideC || event.Run.StartedAt != "new-run" || event.DeclarationID != cfg.ID ||
					event.Event == trigger.BoxRecreated && event.PreviousRun.ID != besideT {
					t.Fatalf("wrong chat member lifecycle fact: %+v", event)
				}
			}
			if !memberCreated || !slices.Equal(got, tc.want) {
				t.Fatalf("chat member events %v, want %v", got, tc.want)
			}
		})
	}
}
