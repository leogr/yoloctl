package chatui

// archyAstra's review fixtures for S5 r3 (e885d9af), kept as regression
// tests: they fail on r3. Role replies now carry the request they answer.

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestReviewManageWheelReachesChannel(t *testing.T) {
	h := newManageHarness(t, 80)
	h.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	s := manageFixture()
	for i := 1; i <= 38; i++ {
		name := fmt.Sprintf("#team-%02d", i)
		s.Channels = append(s.Channels, ManagedChannel{ID: fmt.Sprint(i), Name: name})
	}
	h.open(t, s)
	frame := h.screen()
	x, y := screenCell(t, h.m, "#space")
	for i := 0; i < 32 && !strings.Contains(frame, "#team-25"); i++ {
		h.m.Update(tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
		frame = h.screen()
	}
	if !strings.Contains(frame, "#team-25") {
		t.Fatalf("mouse wheel never brought #team-25 into view; first row after 32 events %d\n%s", h.m.overlay.scroll, frame)
	}
	x, y = screenCell(t, h.m, "#team-25")
	runCmd(click(h.m, x+1, y))
	if h.m.overlay == nil || h.m.overlay.manage.channel != "#team-25" {
		t.Fatal("click did not open visible #team-25")
	}
}

func TestReviewManageRolesAfterReenteringTeam(t *testing.T) {
	for _, oldLast := range []bool{false, true} {
		t.Run(fmt.Sprint("oldLast=", oldLast), func(t *testing.T) {
			h := newManageHarness(t, 120)
			s := manageFixture()
			s.channel("#research").Operators = nil
			tags := []string{"user/dev", "user/qa"}
			var replies []tea.Cmd
			h.m.opts.Manage.Roles = func(req RolesRequest) tea.Cmd {
				role := tags[len(replies)]
				cmd := func() tea.Msg { return RolesMsg{Request: req, Roles: map[string]string{"ivy": "role " + role}} }
				replies = append(replies, cmd)
				return cmd
			}
			h.open(t, s)
			h.row(t, "#research")
			h.button(t, "Back")
			h.row(t, "#research")
			if len(replies) != 2 {
				t.Fatalf("wanted two reads, got %d", len(replies))
			}
			if oldLast {
				h.m.Update(replies[1]())
				h.m.Update(replies[0]())
			} else {
				h.m.Update(replies[0]())
				h.m.Update(replies[1]())
			}
			frame := h.screen()
			if !strings.Contains(frame, "role user/qa") || strings.Contains(frame, "role user/dev") {
				t.Fatalf("latest Team view lost Ivy's reassignment to user/qa\n%s", frame)
			}
		})
	}
}

func TestReviewManageRoleCanBeRead(t *testing.T) {
	for _, width := range []int{60, 80, 120} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			h := newManageHarness(t, width)
			s := manageFixture()
			h.open(t, s)
			h.row(t, "#research")
			h.m.Update(RolesMsg{Request: RolesRequest{Channel: "#research", Visit: h.m.overlay.manage.rolesVisit}, Roles: map[string]string{"ivy": "role user/reviewer (box default)"}})
			team := h.screen()
			h.row(t, "ivy")
			details := h.screen()
			if !strings.Contains(team, "user/reviewer (box default)") && !strings.Contains(details, "user/reviewer (box default)") {
				t.Fatalf("Ivy's default role unavailable in Team and Box details\n%s\n%s", team, details)
			}
		})
	}
}

func TestReviewManageOrdinaryCoordinatorRoleVisible(t *testing.T) {
	h := newManageHarness(t, 120)
	s := manageFixture()
	s.Boxes[0].Account = "acct-lead"
	h.open(t, s)
	h.row(t, "#research")
	h.m.Update(RolesMsg{Request: RolesRequest{Channel: "#research", Visit: h.m.overlay.manage.rolesVisit}, Roles: map[string]string{"lead": "role builtin/chat-reviewer (box default)"}})
	frame := h.screen()
	h.row(t, "lead")
	if !strings.Contains(frame, "builtin/chat-reviewer (box default)") && !strings.Contains(h.screen(), "builtin/chat-reviewer (box default)") {
		t.Fatalf("coordinator's default unreadable: %s", frame)
	}
}
