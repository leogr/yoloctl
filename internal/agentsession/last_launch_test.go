package agentsession

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/session"
)

func TestUntrackedLastLaunchRetention(t *testing.T) {
	useConfig(t)
	cfg := &agentbox.Config{Space: "work", Name: "coder", ID: strings.Repeat("d", 32), Account: "main", Agent: "claude"}
	profile, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	lock := lockFor(t, cfg.Name)
	at := time.Now().UTC()
	token := strings.Repeat("a", 32)
	selector := observe.LaunchSelector(token)
	if err := PublishLastLaunch(lock, cfg, token, "unmanaged", 0, at, session.RunIdentity{}); err != nil {
		t.Fatal(err)
	}
	old := ReadLaunchReports
	t.Cleanup(func() { ReadLaunchReports = old })
	ReadLaunchReports = func(_ context.Context, box, got string) (observe.LaunchSnapshot, error) {
		if box != cfg.Name || got != selector {
			t.Fatalf("read unrelated leaf %s %s", box, got)
		}
		return observe.LaunchSnapshot{Selection: &observe.Observation{Event: observe.StatusLine, AgentTS: at, ReadAt: at, SelectionRead: true, Model: "opus", Effort: "high"}, State: &observe.Observation{Event: "Notification", AgentTS: at.Add(time.Second), ReadAt: at.Add(time.Second), State: observe.StateWaitingPermission}}, nil
	}
	// A managed override, even on a box saved with keep, has its own report.
	st := DescribeLaunchContext(t.Context(), cfg, profile, true, token, "unmanaged", false)
	if st.Observed == nil || st.Observed.Model == nil || st.Observed.Live != "current" || st.ID != "" {
		t.Fatalf("untracked view %+v", st)
	}
	if err := FreezeLastLaunch(t.Context(), lock, cfg, profile); err != nil {
		t.Fatal(err)
	}
	last, err := LoadLastLaunch(cfg.Space, cfg.Name)
	if err != nil || last == nil || !last.Frozen || last.Sample == nil || !last.Sample.CompleteSelection() {
		t.Fatalf("frozen sample %+v: %v", last, err)
	}
	ReadLaunchReports = func(context.Context, string, string) (observe.LaunchSnapshot, error) {
		return observe.LaunchSnapshot{}, errors.New("VM gone")
	}
	st = DescribeLaunchContext(t.Context(), cfg, profile, false, "", "", false)
	if st.LaunchPolicy != "unmanaged" || st.Observed == nil || st.Observed.Model == nil || st.Observed.Live != "" || st.Observed.State == nil {
		t.Fatalf("historical view %+v", st)
	}
	// The old leaf survives a failed replacement; only positive proof moves the slot.
	nextToken := strings.Repeat("b", 32)
	st = DescribeLaunchContext(t.Context(), cfg, profile, true, nextToken, "unmanaged", false)
	if st.Observed == nil || st.Observed.Model != nil {
		t.Fatalf("replacement borrowed old pair %+v", st)
	}
	if err := PublishLastLaunch(lock, cfg, nextToken, "unmanaged", 0, at.Add(time.Minute), session.RunIdentity{}); err != nil {
		t.Fatal(err)
	}
	last, err = LoadLastLaunch(cfg.Space, cfg.Name)
	if err != nil || last.Selector != observe.LaunchSelector(nextToken) || last.Sample != nil {
		t.Fatalf("new slot %+v: %v", last, err)
	}
	if err := Remove(cfg.Space, cfg.Name); err != nil {
		t.Fatal(err)
	}
	last, err = LoadLastLaunch(cfg.Space, cfg.Name)
	if err != nil || last != nil {
		t.Fatalf("deleted slot %+v: %v", last, err)
	}
}

func TestDamagedLastLaunchKeepsStoppedConversation(t *testing.T) {
	useConfig(t)
	cfg := &agentbox.Config{Space: "work", Name: "coder", ID: strings.Repeat("d", 32), Account: "main", Agent: "claude"}
	profile, err := agentprofile.Lookup(cfg.Agent)
	if err != nil {
		t.Fatal(err)
	}
	lock := lockFor(t, cfg.Name)
	r := NewRecord(Scope{BoxID: cfg.ID, Account: cfg.Account, Provider: cfg.Agent})
	if err := r.Allocate(KindAssign, t0); err != nil {
		t.Fatal(err)
	}
	if err := Save(lock, r); err != nil {
		t.Fatal(err)
	}
	path, err := layout.BoxObservationPath(cfg.Space, cfg.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("broken: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := DescribeLaunchContext(t.Context(), cfg, profile, false, "", "", false)
	if st.ID != r.Assigned.ID || st.Note != "yoloctl could not read the agent report for this launch." || st.Observed != nil || st.LaunchInputs != nil {
		t.Fatalf("damaged optional sample hid the conversation: %+v", st)
	}
}

func TestLastLaunchListEffortStaysFrozen(t *testing.T) {
	for _, tracked := range []bool{false, true} {
		for _, known := range []bool{false, true} {
			t.Run(fmt.Sprintf("tracked=%t/known=%t", tracked, known), func(t *testing.T) {
				useConfig(t)
				cfg := &agentbox.Config{Space: "work", Name: "coder", ID: strings.Repeat("d", 32), Account: "main", Agent: "agy"}
				profile, err := agentprofile.Lookup(cfg.Agent)
				if err != nil {
					t.Fatal(err)
				}
				lock := lockFor(t, cfg.Name)
				run := session.RunIdentity{ContainerID: strings.Repeat("a", 64), PID: 50, StartedAt: "2026-12-21T12:00:00Z"}
				at := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
				table := modelcatalog.AgyCatalog{{ID: "gemini-4-neon-xhigh", Label: "Gemini 4 Neon (XHigh)"}}.Table("1.5.25")
				if !known {
					table = nil
				}
				oldCatalog, oldReports := ReadSelectionCatalog, ReadLaunchReports
				t.Cleanup(func() { ReadSelectionCatalog, ReadLaunchReports = oldCatalog, oldReports })
				var freeze bool
				ReadSelectionCatalog = func(ctx context.Context, _ *agentbox.Config, _ *agentprofile.Profile) SelectionCatalog {
					if freeze && SelectionRun(ctx).ID != run.ContainerID {
						t.Fatal("list lookup is not scoped to the launch's installation")
					}
					return SelectionCatalog{Table: table, Saved: modelcatalog.Resolution{Source: "agy account catalog"}}
				}
				selection := observe.Observation{Event: observe.StatusLine, AgentTS: at, ReadAt: at.Add(time.Second), SelectionRead: true,
					Model: "Gemini 4 Neon (XHigh)", EffortKind: observe.EffortDefault, Version: "1.5.25"}
				freeze = true
				if tracked {
					r := NewRecord(Scope{BoxID: cfg.ID, Account: cfg.Account, Provider: cfg.Agent})
					if err := r.Allocate(KindLearn, t0); err != nil {
						t.Fatal(err)
					}
					if err := r.Dispatch(1, r.Launch.Token, "", "", t0); err != nil {
						t.Fatal(err)
					}
					r.Launch.Policy = "keep"
					if err := r.Bind(r.Launch.Token, "holder", t0); err != nil {
						t.Fatal(err)
					}
					selection.Generation, selection.Offset, selection.SessionID = 1, 1, convA
					r.Apply(result(1, observe.HealthOK, selection), FoldFor(profile))
					if err := Save(lock, r); err != nil {
						t.Fatal(err)
					}
					if err := PublishLastLaunch(lock, cfg, r.Launch.Token, "keep", 1, at, run); err != nil {
						t.Fatal(err)
					}
				} else {
					if err := PublishLastLaunch(lock, cfg, strings.Repeat("b", 32), "unmanaged", 0, at, run); err != nil {
						t.Fatal(err)
					}
					ReadLaunchReports = func(context.Context, string, string) (observe.LaunchSnapshot, error) {
						return observe.LaunchSnapshot{Selection: &selection, Version: &selection}, nil
					}
				}
				if err := FreezeLastLaunch(t.Context(), lock, cfg, profile); err != nil {
					t.Fatal(err)
				}
				freeze = false
				want, kind, version, source := "default", observe.EffortDefault, "", ""
				if known {
					want, kind, version, source = "xhigh", effortList, "1.5.25", "agy account catalog"
				}
				for _, replacement := range []*modelcatalog.Catalog{nil, modelcatalog.AgyCatalog{{ID: "gemini-4-neon-high", Label: "Gemini 4 Neon (XHigh)"}}.Table("1.5.26")} {
					table = replacement
					st := DescribeLaunchContext(t.Context(), cfg, profile, false, "", "", false)
					if st.Observed == nil || st.Observed.Effort == nil || st.Observed.Effort.Value != want || st.Observed.Effort.Kind != kind || st.Observed.Effort.ListVersion != version || st.Observed.Effort.ListSource != source || !st.Observed.Effort.At.Equal(at) || !st.Observed.Effort.ReadAt.Equal(selection.ReadAt) {
						t.Fatalf("historical effort changed: %+v", st.Observed)
					}
				}
			})
		}
	}
}
