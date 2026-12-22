package markdownview

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/leogr/yoloctl/internal/msgref"
)

// Shape is how an explicit Markdown link is shown.
type Shape int

const (
	// ShapeLabel shows the label alone; its action opens the destination.
	ShapeLabel Shape = iota
	// ShapeEcho shows the label, then the destination dimmed in
	// parentheses (the echo). Both carry the action.
	ShapeEcho
	// ShapeToken shows one visible token for the whole link, mapped back to
	// it as one source unit: a message link whose label is its destination.
	ShapeToken
	// ShapeTarget shows the label as inert text, then the echo, which alone
	// carries the action: a message link with a descriptive label.
	ShapeTarget
)

// LinkInfo is one explicit link as the parser read it. Label is the plain
// text of its label's children; LabelSource the label's raw bytes. Dest is
// the destination after escapes and entities are resolved; RawDest its
// bytes as written. At is the link's first source byte: it tells two
// adjacent uses of the same reference apart.
type LinkInfo struct {
	Label, LabelSource string
	Dest, RawDest      string
	At                 int
}

// linkShape decides how an explicit link is shown and what it does. It
// calls policy itself, so a destination it settles never reaches the
// view's admission: a message link gets only IntentMessage from the policy
// or nothing, and never an inert destination a view would probe as a file.
func linkShape(link LinkInfo, policy LinkPolicy) (Shape, Action) {
	if strings.ContainsFunc(link.Dest, unicode.IsControl) || strings.ContainsFunc(link.RawDest, unicode.IsControl) {
		return ShapeEcho, Action{}
	}
	if messageURI(link.Dest) || messageURI(link.RawDest) {
		return messageShape(link, policy)
	}
	act := Action{Kind: IntentURL, Value: link.Dest}
	if policy == nil {
		return ShapeEcho, act
	}
	act = policy(link.Dest)
	if act.Kind != IntentNone {
		return ShapeLabel, act
	}
	return ShapeEcho, act
}

// messageURI reports a destination in a message reference's scheme, valid
// or not: m: and msgid:.
func messageURI(dest string) bool {
	scheme, _, ok := strings.Cut(dest, ":")
	return ok && (strings.EqualFold(scheme, "m") || strings.EqualFold(scheme, "msgid"))
}

// messageShape is linkShape for a message URI. Only a canonical m: written
// exactly as decoded acts. A label that is the same reference becomes one
// token; a descriptive label stays text before the acting target. A label
// that only resembles the reference (padded, another reference, with
// controls) and every other message URI stay visible and inert.
func messageShape(link LinkInfo, policy LinkPolicy) (Shape, Action) {
	id, ok := msgref.Decode(link.Dest)
	if !ok || link.RawDest != link.Dest || tainted(link.LabelSource) || tainted(link.Label) {
		return ShapeEcho, Action{}
	}
	var act Action
	if policy != nil {
		if a := policy(link.Dest); a.Kind == IntentMessage && a.Value == id {
			// Extra marks the occurrence: adjacent uses of one reference
			// stay two targets, two previews and two copy units.
			act = a
			act.Extra = "@" + strconv.Itoa(link.At)
		}
	}
	switch {
	case link.LabelSource == link.RawDest:
		return ShapeToken, act
	case strings.TrimSpace(link.LabelSource) == link.RawDest || referenceLike(link.LabelSource) || referenceLike(link.Label):
		return ShapeEcho, Action{}
	}
	return ShapeTarget, act
}

// tainted reports controls or invisible formatting characters, which can
// make two different texts look the same.
func tainted(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

// referenceLike reports a label that names a message itself: a word in a
// message reference's scheme. Such a label never fronts another target.
func referenceLike(label string) bool {
	for _, word := range strings.FieldsFunc(label, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("()[]<>`*_~", r)
	}) {
		if messageURI(word) {
			return true
		}
	}
	return false
}

// AddressKind is the form of an address recognized in prose.
type AddressKind int

const (
	AddressURL   AddressKind = iota // an http or https URL with its scheme
	AddressWWW                      // a bare www. address
	AddressEmail                    // an email address
	AddressOther                    // another scheme, such as ftp, mailto or xmpp
)

// addressAction is what a bare address recognized in prose does. Only an
// http or https URL written with its scheme can act, and only as the view's
// policy admits it; a www, email or other-scheme address stays visible
// without an action, so no new scheme or synthesized URL reaches a browser.
// visible is the address as written; dest what the parser derived from it.
func addressAction(kind AddressKind, visible, dest string, policy LinkPolicy) Action {
	if kind != AddressURL || tainted(visible) || tainted(dest) {
		return Action{}
	}
	if policy == nil {
		return Action{Kind: IntentURL, Value: dest}
	}
	if act := policy(dest); act.Kind == IntentURL && act.Value == dest {
		return act
	}
	return Action{}
}
