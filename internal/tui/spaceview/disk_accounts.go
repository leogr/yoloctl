package spaceview

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/agentplan"
	"github.com/leogr/yoloctl/internal/spacetelemetry"
)

// Short readings also use the stacked layout below this popup body width.
const diskPlanWideWidth = 72

type accountPlanFormat string

const (
	diskPlanFormat  accountPlanFormat = "Plan usage"
	usagePlanFormat accountPlanFormat = "Usage"
)

// diskLines is the data disk popup: live usage, what fills the disk, what it
// holds, then each account's plan usage. Plan readings never wait for or
// depend on the size report.
func (m *Model) diskLines(p *popup, report *dataStorageReport) []line {
	t := m.theme
	width := popupWidth(m.w) - 4
	out := m.usageLines(m.disks()[1].usage)
	if usage := out[0]; usage.width() > width {
		compact := appendDiskText(nil, txt("Used ", t.Label), usage[1], width)
		if len(usage) > 2 {
			compact = appendDiskText(compact, seg{}, txt(strings.TrimSpace(usage[2].text), t.Dim), width)
		}
		out = append(compact, out[1:]...)
	}
	out = append(out, nil)
	if fill := m.dataFillLines(p, report, width); len(fill) > 0 {
		out = append(append(out, fill...), nil)
	}
	for _, text := range []string{
		"Holds accounts and box settings: declarations and native account state.",
		"It is kept across VM rebuilds (space recreate); space destroy removes it.",
	} {
		out = appendDiskText(out, seg{}, txt(text, t.Dim), width)
	}
	inv := m.d.inv
	if inv == nil {
		return out
	}
	out = append(out, nil, line{txt("Accounts", t.Label).bold()})
	return append(out, m.accountPlanLines(inv, width, diskPlanFormat)...)
}

func (m *Model) accountPlanLines(inv *spacetelemetry.Inventory, width int, format accountPlanFormat) []line {
	t := m.theme
	var out []line
	unavailable := string(format) + " unavailable: "
	if inv.AccountsError != "" {
		message := inv.AccountsError
		if format == usagePlanFormat {
			message = unavailable + message
		}
		out = appendDiskText(out, seg{}, txt(message, t.Bad), width)
	}
	if inv.BoxesError != "" {
		out = appendDiskText(out, seg{}, txt(unavailable+inv.BoxesError, t.Bad), width)
	}
	inventoryFailed := inv.BoxesError != "" || (format == usagePlanFormat && inv.AccountsError != "")
	for i, a := range inv.Accounts {
		if i > 0 {
			out = append(out, nil)
		}
		out = append(out, m.accountReadingLines(a, inv.DefaultAccount, inventoryFailed, width, format)...)
	}
	return out
}

func (m *Model) accountReadingLines(a spacetelemetry.Account, defaultAccount string, inventoryFailed bool, width int, format accountPlanFormat) []line {
	t := m.theme
	out := appendDiskText(nil, seg{}, txt("@"+a.Name, t.Account).bold(), width)
	if a.Name == defaultAccount {
		marker := txt("  ★ default", t.Brand)
		headerEnd := len(out) - 1
		if out[headerEnd].width()+textWidth(marker.text) <= width {
			out[headerEnd] = append(out[headerEnd], marker)
		} else {
			out = append(out, line{marker})
		}
	}
	if a.PlansError != "" && !inventoryFailed {
		out = appendDiskText(out, txt("  ", t.Bad), txt(string(format)+" unavailable: "+a.PlansError, t.Bad), width)
	}
	unavailable := inventoryFailed || a.PlansError != ""
	if unavailable {
		a.Plans = nil
	}
	agents := agentplan.AgentLines(a.Agents, a.Plans, m.now)
	if len(agents) == 0 && (format == diskPlanFormat || !unavailable) {
		out = append(out, line{txt("  no native state", t.Dim)})
	}
	for _, entry := range agents {
		name, missing := entry[0], entry[1]
		agent := txt("  "+m.agentIcon(name)+" "+name, t.agent(name))
		if unavailable {
			out = appendDiskText(out, seg{}, agent, width)
			continue
		}
		prefix := agent
		prefix.text += "  "
		indent := txt(strings.Repeat(" ", textWidth(prefix.text)), t.Dim)
		separateAgent := textWidth(prefix.text) > width/2
		if separateAgent {
			out = appendDiskText(out, seg{}, agent, width)
			indent = txt("    ", t.Dim)
			prefix = indent
		}
		p, ok := planOf(a.Plans, name)
		if !ok {
			var eligibility string
			if format == usagePlanFormat {
				missing, eligibility = usageMissing(m.usageProfiles[name], missing)
			}
			out = appendDiskText(out, prefix, txt(missing, t.Dim), width)
			if eligibility != "" {
				out = appendDiskText(out, indent, txt(eligibility, t.Dim), width)
			}
			continue
		}
		var parts []string
		if format == usagePlanFormat {
			parts = usageParts(m.usageProfiles[name], p, m.now)
		} else {
			parts = p.Parts(m.now, true)
		}
		if combined := strings.Join(parts, " · "); width >= diskPlanWideWidth && len(parts) > 1 && textWidth(prefix.text+combined) <= width {
			parts = []string{combined}
		}
		if len(parts) == 0 && !separateAgent {
			out = appendDiskText(out, seg{}, agent, width)
		}
		for _, part := range parts {
			out = appendDiskText(out, prefix, txt(part, t.Text), width)
			prefix = indent
		}
		out = appendDiskText(out, indent, txt(p.Observed(m.now), t.Dim), width)
	}
	return out
}

// Keep paths and names distinguishable even when one token is wider than
// the popup. The prefix applies once and becomes the indent on later rows.
func appendDiskText(out []line, prefix, value seg, width int) []line {
	indent := textWidth(prefix.text)
	if indent+textWidth(value.text) <= width && !strings.Contains(value.text, "\n") {
		return append(out, line{prefix, value})
	}
	for _, text := range strings.Split(ansi.WrapWc(value.text, width-indent, ""), "\n") {
		value.text = text
		out = append(out, line{prefix, value})
		prefix.text = strings.Repeat(" ", indent)
	}
	return out
}
