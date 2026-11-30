package spaceview

import (
	"fmt"
	"time"

	"github.com/leogr/yoloctl/internal/agentplan"
	"github.com/leogr/yoloctl/internal/agentprofile"
)

func (m *Model) openUsage() {
	if m.opts.UsageProfiles != nil {
		m.usageProfiles = m.opts.UsageProfiles()
	}
	m.show(&popup{
		icon:      "▤",
		iconFG:    m.theme.Label,
		title:     "Usage",
		titleFG:   m.theme.Label,
		kind:      m.opts.Space,
		local:     (*Model).accountUsageLines,
		fitHeader: true,
	})
}

func (m *Model) accountUsageLines() []line {
	width := popupWidth(m.w) - 4
	if !m.inventoryCurrent {
		reason := m.conn.err
		if reason == "" {
			reason = "waiting for account inventory"
		}
		return appendDiskText(nil, seg{}, txt("Usage unavailable: "+reason, m.theme.Bad), width)
	}
	lines := m.accountPlanLines(m.d.inv, width, usagePlanFormat)
	if len(lines) == 0 {
		return []line{{txt("No accounts", m.theme.Dim)}}
	}
	return lines
}

// The inventory carries no authentication method. A profile can explain
// eligibility without assigning an account type to a missing observation.
func usageMissing(p *agentprofile.UsagePresentation, fallback string) (status, eligibility string) {
	if p == nil {
		return fallback, ""
	}
	if p.MissingStatus != "" {
		fallback = p.MissingStatus
	}
	return fallback, p.Eligibility
}

func usageParts(style *agentprofile.UsagePresentation, p agentplan.Shared, now time.Time) []string {
	if style == nil {
		return p.Parts(now, true)
	}
	var parts []string
	if style.Heading != "" {
		parts = append(parts, style.Heading)
	}
	if p.Name != "" {
		parts = append(parts, style.PlanPrefix+p.Name)
	}
	if len(p.Windows) == 0 && style.EmptyWindows != "" {
		parts = append(parts, style.EmptyWindows)
	}
	for i, window := range p.Windows {
		label := style.WindowLabels[window.Name]
		var usage string
		if label != "" || style.WindowSuffix != "" || style.Remaining || style.PercentLabel != "" {
			if label == "" {
				label = window.Name + style.WindowSuffix
			}
			percent := window.Used
			if style.Remaining {
				percent = max(0, 100-window.Used)
			}
			usage = fmt.Sprintf("%s: %d%%", label, percent)
			if style.PercentLabel != "" {
				usage += " " + style.PercentLabel
			}
		} else {
			usage = window.UsageText()
		}
		if style.Reset == nil {
			parts = append(parts, usage+window.ResetNote(now, i == 0))
			continue
		}
		reset := usageReset(style.Reset, window, now)
		if reset != "" && style.Reset.Inline {
			parts = append(parts, usage+" ("+reset+")")
		} else {
			parts = append(parts, usage)
			if reset != "" {
				parts = append(parts, reset)
			}
		}
	}
	if credits := p.Credits.UsageText(style.CreditsLabel); credits != "" {
		parts = append(parts, credits)
	}
	return parts
}

func usageReset(style *agentprofile.UsageReset, window agentplan.Window, now time.Time) string {
	if window.ResetsAt.IsZero() {
		return ""
	}
	reset := window.ResetsAt.In(now.Location())
	passed := !reset.After(now)
	if style.Countdown != "" && !passed {
		minutes := max(1, int(reset.Sub(now)/time.Minute))
		if minutes >= 60 {
			return fmt.Sprintf("%s %dh %dm", style.Countdown, minutes/60, minutes%60)
		}
		return fmt.Sprintf("%s %dm", style.Countdown, minutes)
	}
	layout := style.Clock
	if layout == "" {
		layout = "15:04"
	}
	if style.Dated != "" && (window.Name == "week" || reset.Year() != now.Year() || reset.YearDay() != now.YearDay()) {
		layout = style.Dated
	}
	stamp := reset.Format(layout)
	prefix := style.Upcoming
	if passed {
		prefix = style.Passed
		stamp += " passed"
	}
	if prefix != "" {
		stamp = prefix + " " + stamp
	}
	return stamp
}
