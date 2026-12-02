package markdownview

import (
	"encoding/base64"
	"strings"
)

const ChoiceOutcomePrefix = ChoicesInfo + ":"

const (
	OutcomeAck       = "ack"
	OutcomeDone      = "done"
	OutcomeDismissed = "dismissed"
	OutcomeInvalid   = "invalid"
)

type ChoiceOutcome struct {
	Kind  string
	Ref   string
	Label string
}

// IsChoiceOutcomeFence also recognizes malformed outcome fence labels, so chat
// can keep their contents as literal text without offering a code Copy action.
func IsChoiceOutcomeFence(info string) bool {
	return strings.HasPrefix(info, ChoiceOutcomePrefix)
}

// ParseChoiceOutcome recognizes one closed top-level outcome fence at the end
// of a message. The reference occupies its own line, followed by at most one
// nonblank label line. Authorization belongs to the chat view.
func ParseChoiceOutcome(text string) (ChoiceOutcome, bool) {
	if !strings.Contains(text, ChoiceOutcomePrefix) {
		return ChoiceOutcome{}, false
	}
	lines := Parse(text, ParseOptions{}).Lines
	last := len(lines) - 1
	for last >= 0 && (lines[last].Hidden || !lines[last].Decor && lines[last].Fence == FenceNone && strings.TrimSpace(lines[last].Text) == "") {
		last--
	}
	if last < 0 || lines[last].Fence != FenceClose {
		return ChoiceOutcome{}, false
	}
	opener := last - 1
	for opener >= 0 && lines[opener].Fence != FenceOpen {
		opener--
	}
	if opener < 0 || lines[opener].Nested {
		return ChoiceOutcome{}, false
	}
	kind, ok := strings.CutPrefix(lines[opener].Text, ChoiceOutcomePrefix)
	if !ok {
		return ChoiceOutcome{}, false
	}
	outcome := ChoiceOutcome{Kind: kind}
	switch outcome.Kind {
	case OutcomeAck, OutcomeDone, OutcomeDismissed, OutcomeInvalid:
	default:
		return ChoiceOutcome{}, false
	}
	for i, line := range lines {
		if i != opener && line.Fence == FenceOpen && (line.Text == ChoicesInfo || IsChoiceOutcomeFence(line.Text)) {
			return ChoiceOutcome{}, false
		}
	}
	for _, line := range strings.Split(lines[opener].Block, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if outcome.Ref == "" {
			if !shareRef(line) {
				return ChoiceOutcome{}, false
			}
			outcome.Ref = line
		} else if outcome.Label == "" {
			outcome.Label = line
		} else {
			return ChoiceOutcome{}, false
		}
	}
	return outcome, outcome.Ref != ""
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
