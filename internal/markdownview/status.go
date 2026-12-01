package markdownview

import (
	"encoding/base64"
	"strings"
)

// StatusInfo is the info string of a close mark's fence.
const StatusInfo = "status"

// The two outcomes a close mark can carry.
const (
	StatusDone      = "done"
	StatusDismissed = "dismissed"
)

// Status is a message's close mark: a closed top-level ```status fence that
// is the message's last block and holds exactly one nonblank line, done or
// dismissed, then the m: reference of the question it closes (leogr: the
// reference is required, so a mark names exactly one question wherever it
// is posted). The Markdown stays ordinary text for any other renderer; the
// feature reading it decides whether its author may close that question.
type Status struct {
	Outcome string // StatusDone or StatusDismissed
	// Ref is the closed question's shared reference: m: and the unpadded
	// base64url encoding of its 16-byte server ID.
	Ref string
	// Context is the Markdown before the mark, as Plain(text) holds it,
	// without trailing blank space: the closer's reason. It is a prefix of
	// Plain(text).
	Context string
}

// ParseStatus recognizes text's close mark with the same parser that renders
// it. Anything else is ordinary Markdown: a second status fence, one followed
// by any visible block, unclosed, quoted, inside a list item, holding another
// word, no reference or more than one line, or a message that also holds a
// choices fence (a question is never its own close).
func ParseStatus(text string) (Status, bool) {
	if !strings.Contains(text, StatusInfo) {
		return Status{}, false
	}
	plain := Plain(text)
	doc := Parse(text, ParseOptions{MapSource: true})
	lines := doc.Lines
	if len(doc.Sources) != len(lines) {
		return Status{}, false
	}
	last := len(lines) - 1
	for last >= 0 && (lines[last].Hidden || !lines[last].Decor && lines[last].Fence == FenceNone && strings.TrimSpace(lines[last].Text) == "") {
		last--
	}
	if last < 0 || lines[last].Fence != FenceClose {
		return Status{}, false
	}
	opener := -1
	for i := last - 1; i >= 0; i-- {
		if lines[i].Fence == FenceOpen {
			opener = i
			break
		}
	}
	if opener < 0 || lines[opener].Text != StatusInfo || lines[opener].Nested {
		return Status{}, false
	}
	for i := range lines {
		if lines[i].Fence != FenceOpen {
			continue
		}
		if i != opener && lines[i].Text == StatusInfo || lines[i].Text == ChoicesInfo {
			return Status{}, false
		}
	}
	start := doc.Sources[opener].Start
	if start < 0 || start > len(plain) {
		return Status{}, false
	}
	st := Status{Context: strings.TrimRight(plain[:start], " \t\n")}
	for _, line := range strings.Split(lines[opener].Block, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if st.Outcome != "" || len(fields) != 2 || fields[0] != StatusDone && fields[0] != StatusDismissed || !shareRef(fields[1]) {
			return Status{}, false
		}
		st.Outcome, st.Ref = fields[0], fields[1]
	}
	if st.Outcome == "" {
		return Status{}, false
	}
	return st, true
}

// shareRef reports a shared message reference: m: and exactly 22 base64url
// characters that decode to 16 bytes and re-encode to the same text.
func shareRef(s string) bool {
	encoded, ok := strings.CutPrefix(s, "m:")
	if !ok || len(encoded) != 22 {
		return false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	return err == nil && len(raw) == 16 && base64.RawURLEncoding.EncodeToString(raw) == encoded
}
