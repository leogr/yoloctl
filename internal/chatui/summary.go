package chatui

import (
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/leogr/yoloctl/internal/markdownview"
)

// summaryResult is a message's cached one-line summary, valid while its
// text and verified outcomes are the same.
type summaryResult struct {
	text     string
	outcomes []outcomePresentation
	summary  string
}

// messageSummary is the one-line summary reply rows, the composer, Your
// call threads and reference previews show for a message: a valid
// question's prompt, else markdownview.Summary of its text, with outcome
// marks verified in the message's own channel. It is never parsed again
// from drawn text, and it expands no reference it holds.
func (m *Model) messageSummary(msg *Message) string {
	channel := m.name
	if msg.Channel != "" {
		channel, _ = canonicalChannel(msg.Channel)
	}
	v := m.views[channel]
	if v == nil {
		v = m.channelView
	}
	if c, ok := v.messageChoices(msg); ok {
		return markdownview.Summary(c.Prompt, markdownview.SummaryOptions{})
	}
	var outcomes []outcomePresentation
	if strings.Contains(msg.Text, markdownview.ChoiceOutcomePrefix) {
		outcomes = m.outcomePresentations(msg)
	}
	if msg.Artifact != nil {
		return artifactLabel(msg.Artifact)
	}
	text := msg.Text
	if len(msg.Attachments) > 0 {
		text = attachmentText(msg)
	}
	key := messageKey(*msg)
	if r, ok := v.summaries[key]; ok && r.text == text && slices.Equal(r.outcomes, outcomes) {
		return r.summary
	}
	// Project the verified file labels after Markdown parsing, so a name
	// containing markup stays a literal label.
	source, tokens, labels := chipText(msg)
	marks := markdownview.ParseChoiceOutcomes(msg.Text)
	summary := markdownview.Summary(source, markdownview.SummaryOptions{Outcome: func(n int) (string, bool) {
		i := slices.IndexFunc(marks, func(c markdownview.ChoiceOutcome) bool { return c.Occurrence == n })
		if i < 0 {
			return "", false // malformed: its body stays literal
		}
		for _, o := range outcomes {
			if o.mark.Occurrence == n && o.prompt != "" {
				if o.repeat {
					return "Question already closed", true
				}
				return m.outcomeLabel(o.mark).Text, true
			}
		}
		// Unverified: its note alone, or nothing.
		return oneLine(marks[i].Label), true
	}})
	if len(tokens) > 0 {
		var replacements []string
		for i, token := range tokens {
			replacements = append(replacements, string(token), labels[i])
		}
		summary = strings.NewReplacer(replacements...).Replace(summary)
	}
	if v.summaries == nil {
		v.summaries = map[string]summaryResult{}
	}
	v.summaries[key] = summaryResult{text, outcomes, summary}
	held := 0
	for _, list := range v.lists() {
		held += len(list)
	}
	if len(v.summaries) > held+1 {
		for k := range v.summaries {
			if k != key && !v.holdsKey(k) {
				delete(v.summaries, k)
			}
		}
	}
	return summary
}

// clipRunes cuts s to at most n runes between whole characters, marking a
// cut with an ellipsis.
func clipRunes(wm ansi.Method, s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	var b strings.Builder
	runes := 0
	for rest := s; rest != ""; {
		g, _ := ansi.FirstGraphemeCluster(rest, wm)
		if g == "" {
			break
		}
		k := len([]rune(g))
		if runes+k > n {
			break
		}
		b.WriteString(g)
		runes += k
		rest = rest[len(g):]
	}
	return b.String() + "…"
}
