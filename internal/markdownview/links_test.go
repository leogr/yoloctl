package markdownview

import (
	"strings"
	"testing"
	"unicode"
)

const (
	testRef   = "m:DzwqTpsdTI6n9hI0VniQqw"
	testRefID = "0f3c2a4e-9b1d-4c8e-a7f6-1234567890ab"
	otherRef  = "m:fR6fIDxLSl2Ob6vN7wEjRQ"
)

// chatLike gives a canonical reference the message action, as chat does.
func chatLike(dest string) Action {
	if dest == testRef {
		return Action{Kind: IntentMessage, Value: testRefID}
	}
	if strings.HasPrefix(dest, "https://") {
		return Action{Kind: IntentURL, Value: dest}
	}
	return Action{Value: dest}
}

// fileOnly is a view without messages: it would probe anything inert.
func fileOnly(dest string) Action { return Action{Value: dest} }

func TestMessageLinkShapes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		link   LinkInfo
		policy LinkPolicy
		shape  Shape
		acts   bool
	}{
		{"same label", LinkInfo{Label: testRef, LabelSource: testRef, Dest: testRef, RawDest: testRef}, chatLike, ShapeToken, true},
		{"same label, no messages", LinkInfo{Label: testRef, LabelSource: testRef, Dest: testRef, RawDest: testRef}, fileOnly, ShapeToken, false},
		{"same label, no policy", LinkInfo{Label: testRef, LabelSource: testRef, Dest: testRef, RawDest: testRef}, nil, ShapeToken, false},
		{"descriptive", LinkInfo{Label: "the plan", LabelSource: "the plan", Dest: testRef, RawDest: testRef}, chatLike, ShapeTarget, true},
		{"descriptive, styled", LinkInfo{Label: "the plan", LabelSource: "**the plan**", Dest: testRef, RawDest: testRef}, chatLike, ShapeTarget, true},
		{"aliased", LinkInfo{Label: otherRef, LabelSource: otherRef, Dest: testRef, RawDest: testRef}, chatLike, ShapeEcho, false},
		{"aliased in words", LinkInfo{Label: "see " + otherRef, LabelSource: "see " + otherRef, Dest: testRef, RawDest: testRef}, chatLike, ShapeEcho, false},
		{"padded", LinkInfo{Label: testRef, LabelSource: " " + testRef + " ", Dest: testRef, RawDest: testRef}, chatLike, ShapeEcho, false},
		{"control in label", LinkInfo{Label: "plan", LabelSource: "pl\u202ean", Dest: testRef, RawDest: testRef}, chatLike, ShapeEcho, false},
		{"escaped destination", LinkInfo{Label: "x", LabelSource: "x", Dest: testRef, RawDest: `m\:DzwqTpsdTI6n9hI0VniQqw`}, chatLike, ShapeEcho, false},
		{"invalid", LinkInfo{Label: "m:nope", LabelSource: "m:nope", Dest: "m:nope", RawDest: "m:nope"}, chatLike, ShapeEcho, false},
		{"msgid", LinkInfo{Label: "x", LabelSource: "x", Dest: "msgid:" + testRefID, RawDest: "msgid:" + testRefID}, chatLike, ShapeEcho, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shape, act := linkShape(tc.link, tc.policy)
			if shape != tc.shape {
				t.Errorf("shape %v, want %v", shape, tc.shape)
			}
			if tc.acts != (act.Kind == IntentMessage && act.Value == testRefID) {
				t.Errorf("action %+v, acts want %v", act, tc.acts)
			}
			if !tc.acts && (act.Kind != IntentNone || act.Value != "") {
				t.Errorf("an inert message link carries %+v: a view would probe it", act)
			}
		})
	}
}

// Two adjacent uses of one reference are two targets.
func TestMessageLinkOccurrences(t *testing.T) {
	link := LinkInfo{Label: testRef, LabelSource: testRef, Dest: testRef, RawDest: testRef}
	_, a := linkShape(link, chatLike)
	link.At = 27
	_, b := linkShape(link, chatLike)
	if a == b || a.Value != b.Value {
		t.Fatalf("adjacent uses %+v and %+v", a, b)
	}
}

func TestOtherLinksKeepTheirShape(t *testing.T) {
	web := LinkInfo{Label: "site", LabelSource: "site", Dest: "https://example.org/a_(b)", RawDest: "https://example.org/a_(b)"}
	if shape, act := linkShape(web, chatLike); shape != ShapeLabel || act.Kind != IntentURL {
		t.Fatalf("admitted link: %v %+v", shape, act)
	}
	if shape, act := linkShape(web, fileOnly); shape != ShapeEcho || act.Value != web.Dest {
		t.Fatalf("inert link: %v %+v", shape, act)
	}
	if shape, act := linkShape(web, nil); shape != ShapeEcho || act.Kind != IntentURL {
		t.Fatalf("no policy: %v %+v", shape, act)
	}
}

func TestAddressActions(t *testing.T) {
	for _, tc := range []struct {
		kind          AddressKind
		visible, dest string
		policy        LinkPolicy
		want          Action
	}{
		{AddressURL, "https://example.com", "https://example.com", chatLike, Action{Kind: IntentURL, Value: "https://example.com"}},
		{AddressURL, "https://example.com", "https://example.com", nil, Action{Kind: IntentURL, Value: "https://example.com"}},
		{AddressURL, "https://example.com", "https://example.com", fileOnly, Action{}},
		{AddressURL, "https://exa\u200bmple.com", "https://exa\u200bmple.com", chatLike, Action{}},
		{AddressWWW, "www.commonmark.org", "http://www.commonmark.org", chatLike, Action{}},
		{AddressEmail, "foo@bar.baz", "mailto:foo@bar.baz", chatLike, Action{}},
		{AddressOther, "xmpp:foo@bar.baz/txt@bin", "xmpp:foo@bar.baz/txt@bin", chatLike, Action{}},
		{AddressOther, "ftp://foo.bar/baz", "ftp://foo.bar/baz", chatLike, Action{}},
	} {
		if got := addressAction(tc.kind, tc.visible, tc.dest, tc.policy); got != tc.want {
			t.Errorf("addressAction(%v, %q) = %+v, want %+v", tc.kind, tc.visible, got, tc.want)
		}
	}
}

// Through today's parser: one token in a view with messages, one inert
// literal without, and a descriptive label whose target alone acts.
func TestMessageLinksRendered(t *testing.T) {
	parse := func(text string, policy LinkPolicy) DisplayLine {
		return Parse(text, ParseOptions{Links: policy}).Lines[0]
	}
	acting := func(dl DisplayLine) (out []string) {
		for _, p := range dl.Pieces {
			if p.Act.Kind != IntentNone || p.Act.Value != "" {
				out = append(out, dl.Text[p.Start:p.End])
			}
		}
		return out
	}
	dl := parse("see (["+testRef+"]("+testRef+")) now", chatLike)
	if dl.Text != "see ("+testRef+") now" || strings.Join(acting(dl), "|") != testRef {
		t.Fatalf("chat token: %q acting %q", dl.Text, acting(dl))
	}
	dl = parse("see (["+testRef+"]("+testRef+")) now", fileOnly)
	if dl.Text != "see ("+testRef+") now" || len(acting(dl)) != 0 {
		t.Fatalf("follow token: %q acting %q", dl.Text, acting(dl))
	}
	dl = parse("read [the plan]("+testRef+")", chatLike)
	if dl.Text != "read the plan ("+testRef+")" || strings.Join(acting(dl), "|") != testRef {
		t.Fatalf("descriptive: %q acting %q", dl.Text, acting(dl))
	}
	dl = parse("read ["+otherRef+"]("+testRef+")", chatLike)
	if dl.Text != "read "+otherRef+" ("+testRef+")" || len(acting(dl)) != 0 {
		t.Fatalf("aliased: %q acting %q", dl.Text, acting(dl))
	}
	dl = parse("["+testRef+"]("+testRef+")["+testRef+"]("+testRef+")", chatLike)
	var acts []Action
	for _, p := range dl.Pieces {
		if p.Act.Kind == IntentMessage {
			acts = append(acts, p.Act)
		}
	}
	if len(acts) != 2 || acts[0] == acts[1] {
		t.Fatalf("adjacent uses: %+v", acts)
	}
}

func TestMessageLinkLabelAutolinkStaysInert(t *testing.T) {
	raw := "**[<https://example.org/label>](" + testRef + ")**"
	doc := Parse(raw, ParseOptions{Links: chatLike})
	if got := RenderText(doc); got != "https://example.org/label ("+testRef+")" {
		t.Fatalf("rendered %q", got)
	}
	for _, p := range doc.Lines[0].Pieces {
		switch p.Act.Kind {
		case IntentMessage:
			if p.Act.Value != testRefID || !p.Style.Bold || !p.Style.Underline || doc.Lines[0].Text[p.Start:p.End] != testRef {
				t.Errorf("unexpected message target %+v", p)
			}
		case IntentNone:
			if p.Act.Value != "" || !p.Style.Bold || p.Style.Underline {
				t.Errorf("unexpected action or style in message label or echo %+v", p)
			}
		default:
			t.Errorf("message link label acquired an unrelated action %+v", p)
		}
	}
}

func TestDecodedLinkAndPictureControls(t *testing.T) {
	for _, raw := range []string{
		"[file](bad&#x1b;.md)", "[file](bad&#9;.md)", "[](bad&#x1b;.md)",
		"![a&#x1b;b](pic.png)", "![a&#9;b](pic.png)",
		"![pic](bad&#x1b;.png)",
	} {
		t.Run(raw, func(t *testing.T) {
			doc := Parse(raw, ParseOptions{
				Links: func(dest string) Action {
					if strings.ContainsFunc(dest, unicode.IsControl) {
						t.Errorf("decoded control reached link policy: %q", dest)
					}
					return Action{Value: dest}
				},
				Images: func(p Picture) (Action, bool) {
					if strings.ContainsFunc(p.Destination, unicode.IsControl) {
						t.Errorf("decoded control reached picture policy: %q", p.Destination)
					}
					return Action{}, true
				},
			})
			for _, line := range doc.Lines {
				if strings.ContainsFunc(line.Text, unicode.IsControl) {
					t.Errorf("decoded control reached rendered line: %q", line.Text)
				}
			}
		})
	}
}

func TestTableReferencesUseDocumentDefinitions(t *testing.T) {
	raw := "| report |\n|---|\n| [read][target] |\n\n[target]: docs/report.md"
	doc := Parse(raw, ParseOptions{Links: func(dest string) Action {
		if dest != "docs/report.md" {
			t.Errorf("unexpected destination %q", dest)
		}
		return Action{Kind: IntentLocalFile, Value: dest}
	}})
	for _, line := range doc.Lines {
		for _, piece := range line.Pieces {
			if piece.Act == (Action{Kind: IntentLocalFile, Value: "docs/report.md"}) && line.Text[piece.Start:piece.End] == "read" {
				return
			}
		}
	}
	t.Fatalf("reference did not resolve: %q", RenderText(doc))
}

func TestTableReferenceRawDestinationDenial(t *testing.T) {
	raw := "| report |\n|---|\n| [read][target] |\n\n[target]: bad\x1b.md"
	if !UnsafeDestinations(raw)["bad.md"] {
		t.Fatal("raw control in referenced destination was lost")
	}
}
