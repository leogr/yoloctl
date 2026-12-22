package chatui

import (
	"strings"

	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// outcomePresentation is comparable so the cached body redraws when a
// question loads or the room confirms who closed it.
type outcomePresentation struct {
	mark   markdownview.ChoiceOutcome
	prompt string
	target string
	repeat bool
}

func (m *Model) outcomePresentations(msg *Message) []outcomePresentation {
	channel := m.name
	if msg.Channel != "" {
		channel, _ = canonicalChannel(msg.Channel)
	}
	v := m.views[channel]
	if v == nil || !m.inQuestionChannel(v, channel, *msg) {
		return nil
	}
	marks := v.messageOutcomes(msg)
	if len(marks) == 0 {
		return nil
	}
	// History can already hold the authenticated copy of our receipt.
	if msg.Account == "" && msg.ID != "" && confirmedMessage(*msg) {
		for _, rows := range v.lists() {
			for i := range rows {
				other := &rows[i]
				if other.ID == msg.ID && other.Account != "" && other.Text == msg.Text {
					msg = other
					break
				}
			}
			if msg.Account != "" {
				break
			}
		}
	}
	var shown []outcomePresentation
	for _, mark := range marks {
		q, loaded := v.namedMessage(mark.Ref)
		if !loaded {
			target, _ := refID(mark.Ref)
			shown = append(shown, outcomePresentation{target: target, mark: mark})
			continue
		}
		if !m.canCloseQuestion(v, channel, q, msg, msg.Account) {
			continue
		}
		choices, _ := m.messageChoicesFor(v, &q)
		winner := m.questionClose(v, channel, q)
		if winner.id == "" {
			continue
		}
		shown = append(shown, outcomePresentation{
			mark: mark, target: q.ID, prompt: oneLine(choices.Prompt),
			repeat: winner.id != msg.ID || winner.mark.Occurrence != mark.Occurrence,
		})
	}
	return shown
}

func (m *Model) outcomeLabel(mark markdownview.ChoiceOutcome) run {
	symbol, label, color := "✓ ", "Ack", m.theme.OK
	switch mark.Kind {
	case markdownview.OutcomeRecorded:
		label = "Recorded"
	case markdownview.OutcomeDone:
		label = "Done"
	case markdownview.OutcomeDismissed:
		symbol, label, color = "— ", "Dismissed", m.theme.Dim
	case markdownview.OutcomeInvalid:
		symbol, label, color = "✗ ", "Invalid", m.theme.Bad
	}
	if mark.Label != "" {
		label = oneLine(mark.Label)
	}
	return deco(symbol+label, spaceview.Style{FG: color, Bold: true})
}

func (m *Model) outcomeRuns(outcome outcomePresentation, width int) []run {
	label := m.outcomeLabel(outcome.mark)
	if outcome.repeat {
		label = deco("Question already closed", spaceview.Style{FG: m.theme.Dim})
	}
	badge := m.markedRuns(label, true)
	const sep = " · "
	minPreview := m.widthMethod.StringWidth("…")
	separator := m.widthMethod.StringWidth(sep)
	if width <= separator+minPreview {
		return m.clipMarked(badge, width)
	}
	badge = m.clipMarked(badge, width-separator-minPreview)
	limit := width - separator - runsWidth(m.widthMethod, badge)
	link := action{Kind: actReply, Value: outcome.target} // exact jump, no preview fetch
	prompt := run{Text: outcome.prompt, Act: link, Style: spaceview.Style{FG: m.theme.Dim}}
	preview := m.clipMarked(m.markedRuns(prompt, true), limit)
	if len(preview) > 0 && preview[len(preview)-1].Text == "…" {
		preview[len(preview)-1].Act = link
	}
	return append(append(badge, deco(sep, prompt.Style)), preview...)
}

// outcomeLines keeps the parser's line numbers for selection and Quote. A
// verified mark becomes one decoration. Other outcome fences keep their body
// as visible plain text, with an explicit reference jump for an unloaded target.
func (m *Model) outcomeLines(lines []displayLine, outcomes []outcomePresentation, width int) {
	occurrence := -1
	for n := 0; n < len(lines); n++ {
		if lines[n].Fence != fenceOpen || !markdownview.IsChoiceOutcomeFence(lines[n].Text) {
			continue
		}
		occurrence++
		if lines[n].Quote {
			continue
		}
		var outcome outcomePresentation
		if len(outcomes) > 0 && outcomes[0].mark.Occurrence == occurrence {
			outcome = outcomes[0]
			outcomes = outcomes[1:]
		}
		end := n + 1
		for end < len(lines) && lines[end].Fence == markdownview.FenceNone {
			end++
		}
		lines[n] = displayLine{Hidden: true}
		if outcome.prompt != "" {
			row := displayLine{Decor: true}
			for _, r := range m.outcomeRuns(outcome, width) {
				at := len(row.Text)
				row.Text += r.Text
				row.Pieces = append(row.Pieces, piece{Start: at, End: len(row.Text), Style: r.Style, Act: r.Act})
			}
			lines[n] = row
			for i := n + 1; i < end; i++ {
				lines[i] = displayLine{Hidden: true}
			}
		} else {
			for i := n + 1; i < end; i++ {
				line := &lines[i]
				line.Code = false
				for j := range line.Pieces {
					p := &line.Pieces[j]
					if p.Act.Kind != markdownview.IntentFormatMark {
						p.Style = spaceview.Style{FG: m.theme.Text}
					}
					p.Code = false
					if outcome.target != "" && strings.TrimSpace(line.Text) == outcome.mark.Ref {
						p.Act = action{Kind: actReply, Value: outcome.target}
						p.Style.FG = m.theme.Label
					}
				}
			}
		}
		if end < len(lines) && lines[end].Fence == markdownview.FenceClose {
			lines[end] = displayLine{Hidden: true}
		}
		n = end - 1
	}
}
