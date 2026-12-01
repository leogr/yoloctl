package markdownview

import "strings"

// StatusInfo is the info string of a close mark's fence.
const StatusInfo = "status"

// The two outcomes a close mark can carry.
const (
	StatusDone      = "done"
	StatusDismissed = "dismissed"
)

// Status is a message's close mark: a closed top-level ```status fence that
// is the message's last block and holds exactly one nonblank line, done or
// dismissed. The Markdown stays ordinary text for any other renderer; the
// feature reading it decides what the mark closes and whether its author
// may.
type Status struct {
	Outcome string // StatusDone or StatusDismissed
	// Context is the Markdown before the mark, as Plain(text) holds it,
	// without trailing blank space: the closer's reason. It is a prefix of
	// Plain(text).
	Context string
}

// ParseStatus recognizes text's close mark with the same parser that renders
// it. Anything else is ordinary Markdown: a second status fence, one followed
// by any visible block, unclosed, quoted, inside a list item, holding another
// word or more than one line, or a message that also holds a choices fence
// (a question is never its own close).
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
		word := strings.TrimSpace(line)
		if word == "" {
			continue
		}
		if st.Outcome != "" || word != StatusDone && word != StatusDismissed {
			return Status{}, false
		}
		st.Outcome = word
	}
	if st.Outcome == "" {
		return Status{}, false
	}
	return st, true
}
