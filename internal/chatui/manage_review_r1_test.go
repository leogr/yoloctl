package chatui

// archyAstra's review fixtures for S5 r1 (b233f955), kept as regression
// tests: they fail on r1.

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestReviewManageAddAfterEnroll(t *testing.T) {
	for _, changed := range []string{"generation", "channel", "box", "room"} {
		t.Run(changed, func(t *testing.T) {
			h := newManageHarness(t, 100)
			h.open(t, manageFixture())
			h.row(t, "#research")
			h.button(t, "Add box…")
			h.row(t, "pip")
			h.button(t, "Add pip")
			if len(h.steps) != 1 || h.steps[0].Kind != ManageEnroll {
				t.Fatalf("expected one enroll, got %v", h.steps)
			}
			after := manageFixture()
			after.Generation, after.Applied = 9, 9
			b := &after.Boxes[2]
			b.Member = "m-pip"
			switch changed {
			case "channel":
				after.Channels[1].ID = "c-new-research"
			case "box":
				b.ID, b.Member = "d-new-pip", "m-new-pip"
			case "room":
				after.Room, after.Channels[1].ID = "room-2", "c-room2-research"
			}
			b.MemberBox = b.ID
			h.m.Update(ManageResultMsg{Step: h.steps[0], State: ManageDone, Snapshot: after})
			if changed == "generation" {
				if len(h.steps) != 2 || h.steps[1].Kind != ManageAdd || h.steps[1].Generation != 9 {
					t.Fatalf("original identities failed to progress at the fresh generation: %v", h.steps)
				}
			} else if len(h.steps) != 1 {
				t.Fatalf("a new %s got a follow-up command from the old confirmation: %+v", changed, h.steps[1])
			}
		})
	}
}

func TestReviewManageAfterRemoval(t *testing.T) {
	for _, act := range []string{"purge", "destroy"} {
		t.Run(act, func(t *testing.T) {
			h := newManageHarness(t, 120)
			s := manageFixture()
			h.open(t, s)
			after := manageFixture()
			var action string
			switch act {
			case "purge":
				h.row(t, "#parser")
				h.button(t, "Purge history…")
				h.button(t, "Purge #parser")
				after.Channels = after.Channels[:2]
				action = "Restore…"
			case "destroy":
				h.row(t, "#research")
				h.row(t, "ivy")
				h.button(t, "Destroy box…")
				h.button(t, "Destroy ivy")
				after.Boxes = slices.Delete(after.Boxes, 1, 2)
				for i := range after.Channels {
					after.Channels[i].Members = slices.DeleteFunc(after.Channels[i].Members, func(s string) bool { return s == "m-ivy" })
					after.Channels[i].Operators = slices.DeleteFunc(after.Channels[i].Operators, func(s string) bool { return s == "m-ivy" })
				}
				action = "Remove from #research…"
			}
			after.Generation, after.Applied = 8, 8
			h.m.Update(ManageResultMsg{Step: h.steps[0], State: ManageDone, Snapshot: after})
			h.button(t, "Close")
			if h.m.overlay == nil || !slices.Contains(h.m.manageButtons(), action) {
				return
			}
			frame := h.screen()
			defer func() {
				if p := recover(); p != nil {
					t.Fatalf("selecting %q after successful %s panicked (%v); last page:\n%s", action, act, p, frame)
				}
			}()
			h.button(t, action)
			t.Errorf("a removed target still offered %q", action)
		})
	}
}

func TestReviewManageRestoreReadersByEitherRoute(t *testing.T) {
	for _, route := range []string{"Archived", "Add"} {
		t.Run(route, func(t *testing.T) {
			h := newManageHarness(t, 100)
			h.open(t, manageFixture())
			if route == "Add" {
				h.button(t, "+ Add channel…")
				typeManage(h.m, "parser")
				h.button(t, "Review…")
			} else {
				h.row(t, "#parser")
			}
			h.button(t, "Restore…")
			frame := h.screen()
			h.button(t, "Restore #parser")
			if len(h.steps) != 1 || !slices.Equal(h.steps[0].Members, []string{"ivy"}) {
				t.Fatalf("expected Ivy preselected on %s route; proposed roster %v, screen:\n%s", route, h.steps, frame)
			}
		})
	}
}

func TestReviewManageDestroyCoordinators(t *testing.T) {
	for _, two := range []bool{false, true} {
		t.Run(fmt.Sprint(two), func(t *testing.T) {
			h := newManageHarness(t, 120)
			s := manageFixture()
			s.Boxes[1].SpaceOperator = two // ivy is a channel operator in #research, not in #space
			h.open(t, s)
			h.row(t, "#research")
			h.row(t, "lead")
			h.button(t, "Destroy box…")
			frame := h.screen()
			for _, line := range strings.Split(frame, "\n") {
				if strings.Contains(line, "#research") && strings.Contains(line, "will have no coordinator") && two {
					t.Fatalf("Ivy remains coordinator of #research: %s", strings.TrimSpace(line))
				}
			}
			if !strings.Contains(frame, "#space") || !strings.Contains(frame, "no coordinator") {
				t.Fatal("vacancy in #space disappeared")
			}
		})
	}
}

func TestReviewManageKeyboardPreview(t *testing.T) {
	h := newManageHarness(t, 80)
	h.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	h.open(t, manageFixture())
	h.row(t, "#research")
	h.button(t, "Create box from template…")
	h.m.Update(TemplatesMsg{Templates: []string{"builtin/project-dev"}})
	typeManage(h.m, "quinn")
	h.key(tea.KeyDown, 0)
	typeManage(h.m, "mop")
	h.key(tea.KeyDown, 0)
	h.key(tea.KeyEnter, 0)
	h.button(t, "Preview…")
	p := TemplatePreview{Digest: "digest"}
	for i := 0; i < 20; i++ {
		p.Lines = append(p.Lines, PreviewLine{Label: "Capabilities", Value: fmt.Sprintf("cap-%d", i), Origin: "template"})
	}
	p.Lines = append(p.Lines, PreviewLine{Label: "Space operator", Value: "yes", Origin: "template"})
	h.m.Update(TemplatePreviewMsg{Request: h.previews[0], Preview: &p})
	seen := false
	for _, code := range []rune{tea.KeyPgDown, tea.KeyDown, tea.KeyEnd} {
		for range 24 {
			h.key(code, 0)
			seen = seen || strings.Contains(h.screen(), "Space operator: yes")
		}
	}
	tall := new(strings.Builder)
	h.m.Update(tea.WindowSizeMsg{Width: 120, Height: 60})
	tall.WriteString(h.screen())
	if !strings.Contains(tall.String(), "Space operator: yes") {
		t.Fatal("fixture control: full-height preview lacks operator grant")
	}
	if !seen {
		t.Fatal("at 80x24 none of PgDn, Down, or End reveals the operator grant; increasing the height shows it")
	}
}

func TestReviewManageLateResultAfterClose(t *testing.T) {
	h := newManageHarness(t, 100)
	s := manageFixture()
	h.open(t, s)
	h.row(t, "#research")
	h.button(t, "Archive #research…")
	h.button(t, "Archive #research")
	if len(h.steps) != 1 || h.steps[0].Kind != ManageArchive {
		t.Fatal(h.steps)
	}
	_ = h.screen()
	for _, hit := range h.m.hits {
		if hit.area == hitOverlayClose {
			clickAt(h.m, hit.x0, hit.y)
			break
		}
	}
	// A dialog that keeps the pending action open cannot confuse the two results.
	if h.m.overlay != nil {
		return
	}
	h.m.openManage()
	h.m.Update(ManageSnapshotMsg{Snapshot: s})
	h.row(t, "#research")
	h.button(t, "Add box…")
	h.row(t, "pip")
	h.button(t, "Add pip")
	if len(h.steps) != 2 || h.steps[1].Kind != ManageEnroll {
		t.Fatal(h.steps)
	}
	after := manageFixture()
	after.Channels[1].Archived = true
	after.Generation, after.Applied = 8, 8
	h.m.Update(ManageResultMsg{Step: h.steps[0], State: ManageDone, Snapshot: after})
	frame := h.screen()
	if !h.m.overlay.manage.run.busy || strings.Contains(frame, "Archive #research: done") || len(h.steps) != 2 {
		t.Fatalf("the archive's late receipt finished Pip's still-pending enrollment: busy=%v steps=%v\n%s", h.m.overlay.manage.run.busy, h.steps, frame)
	}
}
