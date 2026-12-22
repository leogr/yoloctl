package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/session"
)

func TestSavedConversationIndependentOfLastHolder(t *testing.T) {
	for _, state := range []string{"running unmanaged", "stopped unmanaged", "newer reservation"} {
		t.Run(state, func(t *testing.T) {
			f := newIdentityFixture(t)
			cfg := claudeBox()
			cfg.ID = agentbox.NewIdentity()
			cfg.AgentSession = &agentbox.AgentSession{Default: "keep"}
			previous, err := f.launchOnce(cfg, sessionStartOptions{})
			if err != nil {
				t.Fatal(err)
			}
			f.exit(cfg.Name, 0)
			f.noteExit(cfg)
			l := f.begin(cfg)
			defer l.Release()
			token, policy := strings.Repeat("a", 32), "unmanaged"
			var generation uint64
			if state == "newer reservation" {
				token, generation, policy = previous.Launch.Token, previous.Launch.Generation, "keep"
				if err := l.rec.Allocate(agentsession.KindResume, sessionNow()); err != nil {
					t.Fatal(err)
				}
				if err := l.save(); err != nil {
					t.Fatal(err)
				}
			}
			if err := agentsession.PublishLastLaunch(l.lock, cfg, token, policy, generation, sessionNow(), session.RunIdentity{}); err != nil {
				t.Fatal(err)
			}
			live := state == "running unmanaged"
			view := &boxSessionView{Space: cfg.Space, Box: cfg.Name}
			if live {
				view.Session = boxSessionState{State: boxSessionRunning, LaunchPolicy: policy}
			} else {
				view.Session.State = boxSessionNotRunning
				token, policy = "", ""
			}
			view.Conversation = agentsession.DescribeLaunchContext(t.Context(), cfg, l.profile, live, token, policy, false)
			view.Session.Tracked = view.Conversation.LiveLaunch()
			view.Session.LaunchPolicy = view.Conversation.LaunchPolicy
			// The host sees the public record, without private launch evidence.
			raw, err := json.Marshal(view)
			if err != nil {
				t.Fatal(err)
			}
			var got boxSessionView
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			id := previous.Assigned.ID
			var out strings.Builder
			writeBoxSession(&out, &got)
			c := got.Conversation
			if c.ID != id || c.AssignedAt == nil || !c.AssignedAt.Equal(previous.Assigned.At) ||
				c.AssignedSource != previous.Assigned.Source || !strings.Contains(out.String(), "Conversation: "+id+"  assigned") {
				t.Errorf("missing saved identity %s in %s", id, out.String())
			}
			if state != "newer reservation" && (c.Launch != nil || c.Resume != nil || c.Observed == nil || c.Observed.Generation != 0) {
				t.Errorf("unmanaged report mixed with earlier generation: %+v", c)
			}
			if live {
				if !strings.Contains(out.String(), "running (untracked)") {
					t.Errorf("lost actual launch mode: %s", out.String())
				}
				want := "the box requests conversation " + id + " again (agent session default: keep)"
				if note := restartConversationNote(c); note != want {
					t.Errorf("restart notice %q, want %q", note, want)
				}
			}
			kind, err := l.plan(sessionStartOptions{}, &f.notices)
			if err != nil || kind != agentsession.KindResume || l.rec.Target() != id {
				t.Errorf("next launch %q, target %q, error %v", kind, l.rec.Target(), err)
			}
		})
	}
}

func TestRestartNoteForImplicitKeep(t *testing.T) {
	c := &agentsession.Status{Tracked: true, Policy: "keep (not set)", ID: "assigned", Current: &agentsession.CurrentView{ID: "switched"}}
	want := "the box requests conversation switched, the one the agent last reported (agent session default: keep, the default)"
	if note := restartConversationNote(c); note != want {
		t.Errorf("restart notice %q, want %q", note, want)
	}
}
