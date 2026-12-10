package chatui

import (
	"slices"
	"strconv"

	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// channelStrip reserves one row for navigation, regardless of channel count.
// A sliding window preserves channel order; overflow opens the picker.
func (m *Model) channelStrip(width, y int) string {
	order := m.offeredChannels()
	current := max(slices.Index(order, m.name), 0)
	var totalUnread, totalMentions int
	for _, name := range order {
		totalUnread += m.views[name].unread
		totalMentions += m.views[name].unreadMentions
	}
	overflow := func(hidden, unread, mentions int) string {
		label := appendChannelCount("", "+", hidden)
		if mentions > 0 {
			label = appendChannelCount(label, " @", mentions)
		}
		if unread > 0 {
			label = appendChannelCount(label, " ", unread)
		}
		return label
	}
	// Short channel sets need no overflow budget or abbreviation.
	var full []run
	var fullTargets []hit
	fullWidth := 0
	for i, name := range order {
		v := m.views[name]
		label := name
		if v.unreadMentions > 0 {
			label = appendChannelCount(label, " @", v.unreadMentions)
		}
		if v.unread > 0 {
			label = appendChannelCount(label, " ", v.unread)
		}
		if i < len(order)-1 {
			label += "  "
		}
		style := m.channelNameStyle(v)
		if v == m.cur {
			style.BG, style.Bold = m.theme.Raised, true
		}
		full = append(full, m.hoverRun(deco(label, style), m.hovered(hitChannel, i, name)))
		next := fullWidth + m.widthMethod.StringWidth(label)
		fullTargets = append(fullTargets, hit{x0: fullWidth, x1: next, y: y, area: hitChannel, item: i, id: name})
		fullWidth = next
	}
	if fullWidth <= width {
		m.hits = append(m.hits, fullTargets...)
		return paint(m.widthMethod, full, width, 0, nil, spaceview.Style{})
	}
	// Reserve enough room for the overflow count and all unread indicators.
	reserve := min(m.widthMethod.StringWidth(overflow(len(order), totalUnread, totalMentions))+2, width/2)
	var runs []run
	var targets []hit
	x, shown := 0, 0
	unread, mentions := totalUnread, totalMentions
	for start := 0; start <= current; start++ {
		runs, targets = nil, nil
		x, shown = 0, 0
		unread, mentions = totalUnread, totalMentions
		for i := start; i < len(order); i++ {
			name := order[i]
			v := m.views[name]
			badge := ""
			if v.unreadMentions > 0 {
				badge = appendChannelCount(badge, " @", v.unreadMentions)
			}
			if v.unread > 0 {
				badge = appendChannelCount(badge, " ", v.unread)
			}
			nameMin := min(m.widthMethod.StringWidth(name), 4)
			budget := min(max(width/3, 9, m.widthMethod.StringWidth(badge)+nameMin+2), 24, width-reserve-x)
			if shown > 0 && budget-m.widthMethod.StringWidth(badge)-2 < nameMin {
				break // fold an unreadable stub into the overflow picker
			}
			if budget < m.widthMethod.StringWidth(badge)+3 {
				if shown > 0 || budget < 3 {
					break
				}
				badge = truncate(m.widthMethod, badge, budget-3, "…")
			}
			label := truncate(m.widthMethod, name, budget-m.widthMethod.StringWidth(badge)-2, "…") + badge + "  "
			style := m.channelNameStyle(v)
			if v == m.cur {
				style.BG, style.Bold = m.theme.Raised, true
			}
			runs = append(runs, m.hoverRun(deco(label, style), m.hovered(hitChannel, i, name)))
			next := x + m.widthMethod.StringWidth(label)
			targets = append(targets, hit{x0: x, x1: next, y: y, area: hitChannel, item: i, id: name})
			x = next
			shown++
			unread -= v.unread
			mentions -= v.unreadMentions
		}
		if current < start+shown {
			break
		}
	}
	m.hits = append(m.hits, targets...)
	if shown < len(order) {
		label := truncate(m.widthMethod, overflow(len(order)-shown, unread, mentions), max(width-x, 0), "…")
		runs = append(runs, m.hoverRun(deco(label, spaceview.Style{FG: m.theme.Brand, Bold: true}), m.hovered(hitTop, 0, "channels")))
		m.hits = append(m.hits, hit{x0: x, x1: x + m.widthMethod.StringWidth(label), y: y, area: hitTop, id: "channels"})
	}
	return paint(m.widthMethod, runs, width, 0, nil, spaceview.Style{})
}

func appendChannelCount(label, prefix string, count int) string {
	var digits [20]byte // signed 64-bit decimal fits in 20 bytes
	return label + prefix + string(strconv.AppendInt(digits[:0], int64(count), 10))
}

// Keep the current channel's background and navigation affordances, with
// a quieter foreground for channels whose membership is not joined.
func (m *Model) channelNameStyle(v *channelView) spaceview.Style {
	return spaceview.Style{FG: m.channelNameColor(v, m.theme), Bold: v.unread > 0}
}

func (m *Model) channelNameColor(v *channelView, theme spaceview.Theme) spaceview.Color {
	if v.deleted || v.membership != "joined" {
		return theme.Dim
	}
	return theme.Room
}
