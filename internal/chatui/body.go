package chatui

import (
	"strings"

	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/msgref"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// decorateTokens marks bare http(s) URLs in source mode and, in prose,
// @mentions and message references. In prose the parser already classifies
// every address, table cells included, so only source text is scanned for
// URLs. An @ followed only by digits is neither: it stays plain text. Text
// the parser classified as not plain prose (code, links and their targets,
// addresses, captions, escapes) is never decorated.
func decorateTokens(text string, pieces []piece, theme spaceview.Theme, me string, prose bool) []piece {
	for i := 0; i < len(text); {
		switch {
		case !prose && (strings.HasPrefix(text[i:], "https://") || strings.HasPrefix(text[i:], "http://")):
			end, link, _ := markdownview.URLAt(text, i)
			if opaque(pieces, i, i+len(link)) {
				i = end
				continue
			}
			pieces = overlay(pieces, i, i+len(link), func(p piece) piece {
				if p.Act.Kind == markdownview.IntentLocalFile || p.Act.Kind == markdownview.IntentNone && p.Act.Value != "" {
					return p
				}
				p.Style.FG, p.Style.Underline = theme.Label, true
				p.Act = action{Kind: actLink, Value: link}
				return p
			})
			i = end
			continue
		case prose && strings.HasPrefix(text[i:], refPrefix) && (i == 0 || !nickByte(text[i-1])):
			// base64url's alphabet is the nickname bytes: a longer run, or
			// padding after it, is not a reference with a valid prefix.
			end := i + refLen
			if end <= len(text) && (end == len(text) || !nickByte(text[end]) && text[end] != '=') && !linked(pieces, i, end) && !opaque(pieces, i, end) {
				if id, ok := refID(text[i:end]); ok {
					pieces = overlay(pieces, i, end, func(p piece) piece {
						p.Style.FG, p.Style.Underline = theme.Label, true
						p.Act = action{Kind: actRef, Value: id}
						return p
					})
					i = end
					continue
				}
			}
		case prose && strings.HasPrefix(text[i:], msgidPrefix) && (i == 0 || !nickByte(text[i-1])):
			end := i + len(msgidPrefix) + len("00000000-0000-0000-0000-000000000000")
			if end <= len(text) && messageID(text[i+len(msgidPrefix):end]) && (end == len(text) || !nickByte(text[end])) && !linked(pieces, i, end) && !opaque(pieces, i, end) {
				id := text[i+len(msgidPrefix) : end]
				pieces = overlay(pieces, i, end, func(p piece) piece {
					p.Style.FG, p.Style.Underline = theme.Label, true
					p.Act = action{Kind: actRef, Value: id}
					return p
				})
				i = end
				continue
			}
		case prose && text[i] == '@' && (i == 0 || !nickByte(text[i-1])):
			end := i + 1
			for end < len(text) && nickByte(text[end]) {
				end++
			}
			switch {
			case end == i+1:
			case strings.Trim(text[i+1:end], "0123456789") == "":
				// A nickname starts with a letter or _; nothing resolves a
				// number such as @289 written in older messages.
			case opaque(pieces, i, end):
			default:
				nick := text[i+1 : end]
				self := selfMention(me, nick)
				pieces = overlay(pieces, i, end, func(p piece) piece {
					p.Style.Bold = true
					p.Style.FG = theme.Label
					if self {
						p.Style.FG, p.Style.BG = mentionColors(theme)
					}
					p.Act = action{Kind: actMention, Value: nick}
					return p
				})
			}
			i = end
			continue
		}
		i++
	}
	return pieces
}

// opaque reports text the renderer has already classified as non-prose.
func opaque(pieces []piece, start, end int) bool {
	for _, p := range pieces {
		if (p.Opaque || p.Code || p.Auto) && p.Start < end && p.End > start {
			return true
		}
	}
	return false
}

// refPrefix and refLen describe the shared message reference spelling.
const refPrefix = msgref.Prefix
const refLen = msgref.Len
const msgidPrefix = "msgid:"

func compactRef(id string) (string, bool) { return msgref.Encode(id) }
func refID(ref string) (string, bool)     { return msgref.Decode(ref) }
func messageID(id string) bool            { return msgref.MessageID(id) }

func nickByte(c byte) bool {
	return c == '_' || c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// eachMention calls f with the token of each explicit @mention in text, in
// order, until f returns false: an @ that does not follow a nickname byte,
// then the nickname bytes after it.
func eachMention(text string, f func(token string) bool) {
	for i := strings.IndexByte(text, '@'); i >= 0; {
		end := i + 1
		for end < len(text) && nickByte(text[end]) {
			end++
		}
		if (i == 0 || !nickByte(text[i-1])) && end > i+1 && !f(text[i+1:end]) {
			return
		}
		next := strings.IndexByte(text[end:], '@')
		if next < 0 {
			return
		}
		i = end + next
	}
}

// mentions reports whether text addresses one of me (see selfMention) with an
// explicit @mention.
func mentions(text, me string) bool {
	found := false
	eachMention(text, func(token string) bool {
		found = selfMention(me, token)
		return !found
	})
	return found
}

// selfMention reports whether token is one of me: the local user's mention
// tokens, NUL-separated (see selfNames); a plain nick is a list of one.
func selfMention(me, token string) bool {
	for name := range strings.SplitSeq(me, "\x00") {
		if name != "" && strings.EqualFold(name, token) {
			return true
		}
	}
	return false
}

// mentionColors highlight a mention of the local user like a marker pen,
// distinct from error colors in both themes.
func mentionColors(t spaceview.Theme) (fg, bg spaceview.Color) {
	if t.Dark {
		return spaceview.PaletteColor(230), spaceview.PaletteColor(94)
	}
	return spaceview.PaletteColor(94), spaceview.PaletteColor(229)
}
