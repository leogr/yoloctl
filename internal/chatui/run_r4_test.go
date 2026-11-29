package chatui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestChatResizeBeforeChipNotice(t *testing.T) {
	m, _ := readyModel()
	ready := false
	const line = "box list --space trial"
	calls := 0
	m.opts.Commands = func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
		c := markdownview.CommandCard{Line: line, Watch: "box:", Note: "checking"}
		if ready {
			c.Label = "▶ Run · trial"
			c.Chip = markdownview.Action{Kind: markdownview.IntentRun, Value: line, Extra: markdownview.RunExtra("trial", "d1", "")}
		}
		return c, true
	}
	m.opts.Run = func(a markdownview.Action) tea.Cmd { calls++; return nil }
	msg := Message{ID: "a", Nick: "Alice", Text: "[Image #1]\n\n```yoloctl\nbox list\n```", Attachments: []AttachmentRef{{At: 0, ArtifactRef: ArtifactRef{ID: stagedA, Name: "review-session-layout-before-approval.pdf", Bytes: 2000}}}}
	m.Update(IncomingMsg{Message: msg})
	m.View()
	m.pick(messageKey(m.messages[0]))
	actions := m.messageActions()
	for i := 0; i < len(actions) && m.actionID != "artifact"; i++ {
		press(m, tea.KeyTab, 0)
	}
	if m.actionID != "artifact" {
		t.Fatalf("fixture failed to select Copy file id: %+v", actions)
	}
	m.View()
	ready = true // the read has returned; its notification is still queued
	m.Update(tea.WindowSizeMsg{Width: 36, Height: 24})
	m.View()
	chosen := m.messageActions()[m.actionIndex]
	drain(m, press(m, tea.KeyEnter, 0))
	if calls != 0 || chosen.id != "artifact" {
		t.Fatalf("after resize, selected Copy file id, displayed %q; Enter requested %d Run", chosen.label, calls)
	}
}

func TestChatBrowserPromptCoversCards(t *testing.T) {
	target := "trial/review · painted"
	m, _, _ := runChatModel(t, &target)
	m.opts.ConfirmLinks = true
	m.opts.OpenLink = func(string) tea.Cmd { return nil }
	m.Update(IncomingMsg{Message: Message{ID: "url", Text: "https://example.org/steps"}})
	m.shownCards = nil
	var sets [][]string
	m.opts.CommandsShown = func(keys []string) { sets = append(sets, slices.Clone(keys)) }
	frame := ansi.Strip(m.View().Content)
	if !strings.Contains(frame, "git status") || !slices.Equal(sets[len(sets)-1], []string{"box:review"}) {
		t.Fatal("fixture did not first show and observe the card")
	}
	press(m, 'o', tea.ModCtrl)
	frame = ansi.Strip(m.View().Content)
	if !strings.Contains(frame, "Open host browser?") || strings.Contains(frame, "git status") {
		t.Fatalf("fixture did not cover card: %s", frame)
	}
	if keys := sets[len(sets)-1]; len(keys) > 0 {
		t.Errorf("complete browser prompt, last reported targets %q", keys)
	}
	press(m, tea.KeyEscape, 0)
	m.View()
	if len(sets) != 3 || !slices.Equal(sets[2], []string{"box:review"}) {
		t.Errorf("visible → prompt → visible reports: %q", sets)
	}
}

func TestChatResizeWithSelectedRun(t *testing.T) {
	for _, replace := range []bool{false, true} {
		label := "unchanged"
		if replace {
			label = "different declaration"
		}
		t.Run(label, func(t *testing.T) {
			m, _ := readyModel()
			id := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
			const line = "box exec review --space trial -- pwd"
			m.opts.Commands = func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
				title := "trial/review · " + id[:8]
				return markdownview.CommandCard{Line: line, Label: "▶ Run · " + title, Watch: "box:review", Chip: markdownview.Action{Kind: markdownview.IntentRun, Value: line, Extra: markdownview.RunExtra(title, "d1", id)}}, true
			}
			var asked []markdownview.Action
			m.opts.Run = func(a markdownview.Action) tea.Cmd { asked = append(asked, a); return nil }
			m.Update(IncomingMsg{Message: Message{ID: "a", Nick: "Alice", Text: "[Image #1]\n\n```yoloctl\nbox exec review -- pwd\n```", Attachments: []AttachmentRef{{At: 0, ArtifactRef: ArtifactRef{ID: stagedA, Name: "review-session-layout-before-approval.pdf", Bytes: 2000}}}}})
			m.View()
			m.pick(messageKey(m.messages[0]))
			actions := m.messageActions()
			for i := 0; i < len(actions) && !strings.HasPrefix(m.actionID, "run:"); i++ {
				press(m, tea.KeyTab, 0)
			}
			if !strings.Contains(m.actionID, id) {
				t.Fatalf("fixture did not select the first box: %q", m.actionID)
			}
			m.View()
			if replace {
				id = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
			}
			m.Update(tea.WindowSizeMsg{Width: 36, Height: 24})
			m.View()
			drain(m, press(m, tea.KeyEnter, 0))
			if replace && len(asked) != 0 {
				t.Fatalf("Tab selected original box; after resize, Enter requested %v", asked)
			}
			if !replace && (len(asked) != 1 || !strings.Contains(asked[0].Extra, id)) {
				t.Fatalf("unchanged box should get one request, got %v", asked)
			}
		})
	}
}
