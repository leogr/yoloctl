package chatui

import (
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// actChannel is a #channel written in prose (value: the canonical name,
// extra: the room and the immutable channel ID it was drawn for). A click
// selects that channel as a channel row does, if it is still the same one.
const actChannel actionKind = 21

// channelLinks is the set of channels a #name in prose can select now: the
// canonical name, mapped to its action. It is replaced, never changed, so
// a parse may keep reading the one it was given.
type channelLinks map[string]action

// channelLinkSet reads which channels a #name can select: an active catalog
// entry with an offered view of the same identity, whose membership is not
// unknown, archived or deleted. It reads view state only: it allocates no
// view and emits no notice.
func (m *Model) channelLinkSet() channelLinks {
	links := channelLinks{}
	for name, info := range m.catalogInfo {
		v := m.views[name]
		if v == nil || v.deleted || !m.offersChannel(name) {
			continue
		}
		switch v.membership {
		case "unknown", "archived", "deleted":
			continue
		}
		if id := m.choiceChannelID(v); id != info.ID {
			continue
		}
		links[name] = action{Kind: actChannel, Value: name, Extra: m.opts.RoomID + "/" + info.ID}
	}
	return links
}

// syncChannelLinks refreshes the set after any update. Only a real change
// of a selectable channel or its identity redraws bodies that name one:
// their cache key carries channelLinksGen.
func (m *Model) syncChannelLinks() {
	links := m.channelLinkSet()
	if maps.Equal(links, m.channelLinks) {
		return
	}
	m.channelLinks = links
	m.channelLinksGen++
	m.eachView(m.touch)
}

// activateChannel selects the channel a clicked #name was drawn for, read
// again now: a channel that went away, changed identity or stopped being
// selectable does nothing.
func (m *Model) activateChannel(act action) tea.Cmd {
	if now, ok := m.channelLinkSet()[act.Value]; !ok || now != act {
		return nil
	}
	m.closeNarrowPanel()
	return m.chooseChannel(act.Value)
}

// decorateChannels marks each whole #name in prose that names a selectable
// channel. The name is matched whole, ASCII case folded, and keeps its
// spelling; it follows the start, a space or opening punctuation and is
// followed by the end, a space or closing punctuation. Text the parser
// classified (code, links, addresses, escapes) and earlier decorations
// are left alone.
func decorateChannels(text string, pieces []piece, theme spaceview.Theme, links channelLinks) []piece {
	if len(links) == 0 {
		return pieces
	}
	for i := strings.IndexByte(text, '#'); i >= 0; {
		end := i + 1
		for end < len(text) && channelByte(text[end]) {
			end++
		}
		if end > i+1 && channelBefore(text, i) && channelAfter(text, end) && !opaque(pieces, i, end) && !acting(pieces, i, end) {
			if key, ok := canonicalChannel(text[i:end]); ok {
				if act, ok := links[key]; ok {
					pieces = overlay(pieces, i, end, func(p piece) piece {
						p.Style.FG, p.Style.Underline = theme.Label, true
						p.Act = act
						return p
					})
				}
			}
		}
		next := strings.IndexByte(text[end:], '#')
		if next < 0 {
			break
		}
		i = end + next
	}
	return pieces
}

// channelByte is a byte of a channel name, either case.
func channelByte(c byte) bool {
	return c == '_' || c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// channelBefore: a #name starts the text or follows a space or an opening
// punctuation mark.
func channelBefore(text string, i int) bool {
	if i == 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(text[:i])
	return unicode.IsSpace(r) || unicode.In(r, unicode.Ps, unicode.Pi) || r == '"' || r == '\''
}

// channelAfter: a #name ends the text or is followed by a space, or by
// closing punctuation that itself ends the text or a space follows.
func channelAfter(text string, end int) bool {
	for end < len(text) {
		r, size := utf8.DecodeRuneInString(text[end:])
		switch {
		case unicode.IsSpace(r):
			return true
		case strings.ContainsRune(".,;:!?)]}\"'", r) || r >= utf8.RuneSelf && unicode.In(r, unicode.Pe, unicode.Pf, unicode.Po):
			end += size
		default:
			return false
		}
	}
	return true
}

// acting reports text in [start, end) that already has an action.
func acting(pieces []piece, start, end int) bool {
	return slices.ContainsFunc(pieces, func(p piece) bool {
		return p.Act.Kind != actNone && p.Start < end && p.End > start
	})
}
