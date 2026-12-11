package markdownview

import (
	"encoding/base64"
	"strings"
)

const ChoiceOutcomePrefix = ChoicesInfo + ":"

const (
	OutcomeAck       = "ack"
	OutcomeRecorded  = "recorded"
	OutcomeDone      = "done"
	OutcomeDismissed = "dismissed"
	OutcomeInvalid   = "invalid"
)

type ChoiceOutcome struct {
	Kind  string
	Ref   string
	Label string
	// Occurrence is the zero-based index among all choices: fence openers.
	Occurrence int
}

// IsChoiceOutcomeFence also recognizes malformed outcome fence labels, so chat
// can keep their contents as literal text without offering a code Copy action.
func IsChoiceOutcomeFence(info string) bool {
	return strings.HasPrefix(info, ChoiceOutcomePrefix)
}

// ParseChoiceOutcomes recognizes closed top-level outcome fences in source
// order. Each names its own reference and optional label. Invalid and nested
// openers still occupy a position so rendering can match the valid fences.
func ParseChoiceOutcomes(text string) []ChoiceOutcome {
	if !strings.Contains(text, ChoiceOutcomePrefix) {
		return nil
	}
	lines := Parse(text, ParseOptions{}).Lines
	var outcomes []ChoiceOutcome
	opener, occurrence := -1, -1
	for i, line := range lines {
		switch line.Fence {
		case FenceOpen:
			opener = -1
			if IsChoiceOutcomeFence(line.Text) {
				occurrence++
				if !line.Nested {
					opener = i
				}
			}
		case FenceClose:
			if opener >= 0 {
				fence := lines[opener]
				if outcome, ok := choiceOutcome(strings.TrimPrefix(fence.Text, ChoiceOutcomePrefix), fence.Block); ok {
					outcome.Occurrence = occurrence
					outcomes = append(outcomes, outcome)
				}
			}
			opener = -1
		}
	}
	return outcomes
}

func choiceOutcome(kind, block string) (ChoiceOutcome, bool) {
	outcome := ChoiceOutcome{Kind: kind}
	switch outcome.Kind {
	case OutcomeAck, OutcomeRecorded, OutcomeDone, OutcomeDismissed, OutcomeInvalid:
	default:
		return ChoiceOutcome{}, false
	}
	for _, line := range strings.Split(block, "\n") {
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
