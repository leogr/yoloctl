package chatui

// archyAstra2's review fixtures for S5 r2 (f9551871), kept as regression
// tests: they fail on r2.

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestAstra2ManageSameInputsInNewForm(t *testing.T) {
	for _, oldFirst := range []bool{false, true} {
		label := "current reply arrives first"
		if oldFirst {
			label = "abandoned reply arrives first"
		}
		t.Run(label, func(t *testing.T) {
			h := newManageHarness(t, 120)
			s := manageFixture()
			s.Channels = append(s.Channels, ManagedChannel{Name: "#docs", ID: "c-docs"})
			h.open(t, s)
			ask := func(ch string) {
				h.row(t, ch)
				h.button(t, "Create box from template…")
				h.m.Update(TemplatesMsg{Templates: []string{"user/dev"}})
				typeManage(h.m, "quinn")
				h.key(tea.KeyDown, 0)
				typeManage(h.m, "work")
				h.key(tea.KeyDown, 0)
				h.key(tea.KeyEnter, 0)
				h.button(t, "Preview…")
			}
			ask("#research")
			h.button(t, "Back")
			h.button(t, "Back")
			ask("#docs")
			if len(h.previews) != 2 {
				t.Fatalf("requests=%+v", h.previews)
			}
			give := func(i int, value string) {
				h.m.Update(TemplatePreviewMsg{Request: h.previews[i], Preview: &TemplatePreview{Digest: value, Lines: []PreviewLine{{Label: "Grant", Value: value}}}})
			}
			if oldFirst {
				give(0, "old-configuration")
				give(1, "current-configuration")
			} else {
				give(1, "current-configuration")
				give(0, "old-configuration")
			}
			frame := h.screen()
			if !strings.Contains(frame, "#docs.") {
				t.Fatal(frame)
			}
			displayed := "current"
			if strings.Contains(frame, "old-configuration") {
				displayed = "abandoned"
			}
			h.button(t, "Create quinn")
			if len(h.steps) != 1 || h.steps[0].Kind != ManageCreateBox {
				t.Fatal(h.steps)
			}
			t.Logf("grant shown in #docs=%s; digest submitted on explicit Create=%s", displayed, h.steps[0].Preview)
			if displayed != "current" || h.steps[0].Preview != "current-configuration" {
				t.Error("the abandoned preview displaced the current reply")
			}
		})
	}
}
