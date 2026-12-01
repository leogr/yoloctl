package chatui

// archyAstra's review fixtures for S5 r2 (f9551871), kept as regression
// tests: they fail on r2.

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestAstraR2ReviewPickerAfterCancel(t *testing.T) {
	for _, cancelFirst := range []bool{false, true} {
		t.Run(fmt.Sprint(cancelFirst), func(t *testing.T) {
			h := newManageHarness(t, 100)
			s := manageFixture()
			s.Boxes = append(s.Boxes, ManagedBox{Name: "quinn", ID: "d-quinn"})
			h.open(t, s)
			h.row(t, "#research")
			h.button(t, "Add box…")
			if cancelFirst {
				h.key(tea.KeyEnter, 0)
				h.key(tea.KeyEnter, 0)
			}
			h.key(tea.KeyDown, 0)
			if !strings.Contains(h.screen(), "› quinn") {
				t.Fatal("picker did not move to quinn")
			}
			h.key(tea.KeyTab, 0)
			h.key(tea.KeyTab, 0)
			h.key(tea.KeyEnter, 0)
			if got := h.m.overlay.manage.run.title; !strings.Contains(got, "quinn") {
				t.Fatalf("picker highlighted quinn, Review showed %q", got)
			}
		})
	}
}

func TestAstraR2ReviewReachableButtons(t *testing.T) {
	for _, width := range []int{60, 80, 120} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			h := newManageHarness(t, width)
			s := manageFixture()
			b := s.box("ivy")
			b.Running = false
			b.RecreatePending = true
			h.open(t, s)
			h.row(t, "#research")
			h.row(t, "ivy")
			labels := h.m.manageButtons()
			for range labels {
				h.key(tea.KeyTab, 0)
				_ = h.screen()
				i := h.m.overlay.manage.focus
				found := false
				for _, hit := range h.m.hits {
					if hit.area == hitOverlayButton && hit.item == i {
						found = true
					}
				}
				if !found {
					t.Errorf("focused action %q is invisible and has no click target at %d columns", labels[i], width)
				}
			}
		})
	}
}

func TestAstraR2ReviewLargeListKeyboard(t *testing.T) {
	h := newManageHarness(t, 80)
	h.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	s := manageFixture()
	for i := 1; i <= 38; i++ {
		name := fmt.Sprintf("#team-%02d", i)
		s.Channels = append(s.Channels, ManagedChannel{ID: fmt.Sprint(i), Name: name})
	}
	h.open(t, s)
	for i := 0; i < 32; i++ {
		h.key(tea.KeyDown, 0)
		_ = h.screen()
	}
	selected := h.m.manageRows()[h.m.overlay.index]
	if frame := h.screen(); !strings.Contains(frame, selected) {
		h.key(tea.KeyEnter, 0)
		t.Fatalf("selected %s outside the frame; Enter opened %s", selected, h.m.overlay.manage.channel)
	}
}

func TestAstraR2ReviewPresenceAfterLeaving(t *testing.T) {
	for _, state := range []string{"joined", "left", "kicked"} {
		t.Run(state, func(t *testing.T) {
			h := newManageHarness(t, 100)
			h.m.Update(CatalogMsg{Generation: 7, Default: "#space", Channels: []ChannelInfo{{Name: "#space"}, {Name: "#research"}}})
			s := manageFixture()
			s.Boxes[1].Account = "ivy-acct"
			s.Channels[1].Operators = nil
			h.m.Update(MembershipMsg{Channel: "#research", State: "joined"})
			h.m.Update(MembersMsg{Channel: "#research", Members: []Member{{Nick: "ivy", Account: "ivy-acct"}}})
			if state != "joined" {
				h.m.Update(MembershipMsg{Channel: "#research", State: state})
			}
			h.open(t, s)
			h.row(t, "#research")
			var line string
			for _, r := range strings.Split(h.screen(), "\n") {
				if strings.Contains(r, "ivy") {
					line = r
					break
				}
			}
			if line == "" {
				t.Fatal("missing row")
			}
			if state == "joined" && !strings.Contains(line, "joined") {
				t.Fatal(line)
			}
			if state != "joined" && strings.Contains(line, "joined") {
				t.Fatalf("after %s, stale presence presented as current: %s", state, strings.TrimSpace(line))
			}
		})
	}
}
