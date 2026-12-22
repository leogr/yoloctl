package chatui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/net/html"

	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// TestChatConformance runs every numbered CommonMark 0.31.2 and GFM
// 0.29-gfm example through chat's message body and through the shared
// renderer as markdownview's TestConformance runs it, and compares the
// painted rows run by run: text, style, copy bytes and action.
// TestConformance holds the shared renderer to the published HTML; this
// test holds chat to the shared renderer, so chat is measured over the same
// corpus.
//
// Both sides admit every destination as an address and every picture, as
// TestConformance does, so what chat recognizes is measured apart from what
// its link policy lets a person open (linkview's tests). Chat adds its own
// layer: its decorator (mentions, message references, channel links),
// visible format marks, and its message-link wrapper. Every example where
// chat paints something else is in testdata/conformance-chat.json with both
// rows and a reason. The test fails on a difference that is not recorded, a
// recorded one whose rows changed, an entry for an example that now agrees,
// and an entry without a known reason.
//
// After a deliberate change, rewrite the rows with
// YOLOCTL_CONFORMANCE_UPDATE=1 and review the diff: an entry keeps its
// reason, and a new one has none, which fails until it gets one.
func TestChatConformance(t *testing.T) {
	examples, err := chatConformanceExamples()
	if err != nil {
		t.Fatal(err)
	}
	theme := spaceview.NewTheme(true, nil, nil)
	var got []chatVariance
	for _, ex := range examples {
		shared, chat := chatConformanceRows(ex.markdown, theme)
		if !slices.Equal(shared, chat) {
			got = append(got, chatVariance{ID: ex.id, Shared: shared, Chat: chat})
		}
	}
	t.Logf("%d examples, chat paints %d differently from the shared renderer", len(examples), len(got))

	rec, err := readChatConformance()
	if os.Getenv("YOLOCTL_CONFORMANCE_UPDATE") != "" {
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		reasons := map[string]string{}
		for _, v := range rec.Variances {
			reasons[v.ID] = v.Reason
		}
		for i := range got {
			got[i].Reason = reasons[got[i].ID]
		}
		rec.Variances = got
		if err := rec.write(); err != nil {
			t.Fatal(err)
		}
		t.Logf("rewrote %s", chatConformanceFile)
	} else if err != nil {
		t.Fatal(err)
	}
	if problems := rec.check(got); len(problems) > 0 {
		t.Errorf("%d problems with %s:\n%s", len(problems), chatConformanceFile, strings.Join(problems, "\n"))
	}
}

// TestChatConformanceModel exercises the full message and reply-summary path
// without the optional Quote source map for every published input.
func TestChatConformanceModel(t *testing.T) {
	examples, err := chatConformanceExamples()
	if err != nil {
		t.Fatal(err)
	}
	for _, ex := range examples {
		t.Run(ex.id, func(t *testing.T) {
			m, _ := copyingModel(80, 20)
			t.Cleanup(m.CloseLinks)
			m.opts.LinkActions = true
			m.Update(IncomingMsg{Message: Message{ID: "corpus", Nick: "writer", Text: ex.markdown}})
			view(m)
			i := m.indexOf("server:corpus")
			if i < 0 {
				t.Fatal("missing corpus message")
			}
			m.messageSummary(&m.messages[i])
		})
	}
}

// chatConformanceRows paints markdown at the shared runner's width, once as
// the shared renderer and once as chat's body.
func chatConformanceRows(markdown string, theme spaceview.Theme) (shared, chat []string) {
	const width = 160 // markdownview's conformanceWidth
	wm := ansi.GraphemeWidth
	links := func(dest string) markdownview.Action {
		return markdownview.Action{Kind: markdownview.IntentURL, Value: dest}
	}
	images := func(p markdownview.Picture) (markdownview.Action, bool) {
		return markdownview.Action{Kind: markdownview.IntentImage, Value: p.Destination}, true
	}
	doc := markdownview.Parse(markdown, markdownview.ParseOptions{Method: wm, Theme: theme, Links: links, Images: images})
	shared = chatConformanceSerialize(markdownview.Layout(doc, width, markdownview.LayoutOptions{Method: wm, Theme: theme, UnlimitedRows: true}).Rows)
	lines := displayLinesWith(wm, markdown, false, theme, chatDecorator("me", nil), nil, nil, nil, markdown, nil, images, nil, messageLinks(links), messageLinks(links))
	chat = chatConformanceSerialize(markdownview.Layout(markdownview.Document{Lines: lines}, width, markdownview.LayoutOptions{Method: wm, Theme: theme, UnlimitedRows: true}).Rows)
	return shared, chat
}

// chatConformanceSerialize writes each row as its runs: the text quoted,
// then each attribute that is set.
func chatConformanceSerialize(rows []markdownview.BodyRow) []string {
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		var b strings.Builder
		for i, run := range row.Runs {
			if i > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(strconv.Quote(run.Text))
			var attrs []string
			st := run.Style
			if st.FG != 0 {
				attrs = append(attrs, fmt.Sprintf("fg=%d", st.FG))
			}
			if st.BG != 0 {
				attrs = append(attrs, fmt.Sprintf("bg=%d", st.BG))
			}
			for _, f := range []struct {
				on   bool
				name string
			}{{st.Bold, "b"}, {st.Italic, "i"}, {st.Underline, "u"}, {run.Strike, "s"}} {
				if f.on {
					attrs = append(attrs, f.name)
				}
			}
			if run.Copy {
				attrs = append(attrs, fmt.Sprintf("copy@%d", run.Start))
			}
			if run.Tail != 0 {
				attrs = append(attrs, fmt.Sprintf("tail=%d", run.Tail))
			}
			if a := run.Act; a != (markdownview.Action{}) {
				attrs = append(attrs, fmt.Sprintf("act=%d:%q", a.Kind, a.Value))
				if a.Extra != "" {
					attrs = append(attrs, fmt.Sprintf("extra=%q", a.Extra))
				}
			}
			if len(attrs) > 0 {
				b.WriteString("{" + strings.Join(attrs, ",") + "}")
			}
		}
		out = append(out, b.String())
	}
	return out
}

const (
	chatConformanceFile = "testdata/conformance-chat.json"
	chatCorpusDir       = "../markdownview/testdata/conformance"
)

// chatConformanceReasons are the reasons an example may paint differently
// in chat. Each is chat's own behaviour on top of the shared renderer.
var chatConformanceReasons = map[string]string{
	// decorateTokens: an @ that does not follow a nickname byte starts a
	// mention, so in <foo+@bar.example.com> the run @bar is a mention of
	// bar (bold, the label colour, a mention action).
	"chat-mention": "chat marks an @mention inside prose",
}

type chatVariance struct {
	ID     string   `json:"id"`
	Reason string   `json:"reason"`
	Shared []string `json:"shared"`
	Chat   []string `json:"chat"`
}

type chatConformanceRecord struct {
	Comment   string         `json:"comment"`
	Variances []chatVariance `json:"variances"`
}

func readChatConformance() (chatConformanceRecord, error) {
	var rec chatConformanceRecord
	data, err := os.ReadFile(chatConformanceFile)
	if err != nil {
		return rec, err
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rec); err != nil {
		return rec, fmt.Errorf("%s: %w", chatConformanceFile, err)
	}
	return rec, nil
}

func (rec chatConformanceRecord) write() error {
	rec.Comment = "Examples chat paints differently from the shared renderer; see TestChatConformance."
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(chatConformanceFile, append(data, '\n'), 0o644)
}

// check compares the record with the measured differences, in corpus order.
func (rec chatConformanceRecord) check(got []chatVariance) []string {
	var problems []string
	held := map[string]chatVariance{}
	for _, v := range rec.Variances {
		if _, dup := held[v.ID]; dup {
			problems = append(problems, v.ID+": recorded twice")
		}
		held[v.ID] = v
		if _, ok := chatConformanceReasons[v.Reason]; !ok {
			problems = append(problems, fmt.Sprintf("%s: unknown reason %q", v.ID, v.Reason))
		}
	}
	seen := map[string]bool{}
	for _, v := range got {
		seen[v.ID] = true
		h, ok := held[v.ID]
		switch {
		case !ok:
			problems = append(problems, fmt.Sprintf("%s: chat differs and is not recorded:\n  shared %q\n  chat   %q", v.ID, v.Shared, v.Chat))
		case !slices.Equal(h.Shared, v.Shared) || !slices.Equal(h.Chat, v.Chat):
			problems = append(problems, fmt.Sprintf("%s: rows changed:\n  shared %q\n  chat   %q", v.ID, v.Shared, v.Chat))
		}
	}
	for _, v := range rec.Variances {
		if !seen[v.ID] {
			problems = append(problems, v.ID+": recorded, but chat now paints it as the shared renderer does")
		}
	}
	return problems
}

type chatExample struct{ id, markdown string }

// chatConformanceExamples reads the two published inputs beside
// markdownview's runner, after their SHA-256 matches (its README gives
// their provenance), with every number from 1 to the published count once.
func chatConformanceExamples() ([]chatExample, error) {
	read := func(name, hash string) ([]byte, error) {
		data, err := os.ReadFile(filepath.Join(chatCorpusDir, name))
		if err != nil {
			return nil, err
		}
		if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != hash {
			return nil, fmt.Errorf("%s: unexpected SHA-256", name)
		}
		return data, nil
	}
	data, err := read("commonmark-0.31.2-spec.json", "d431b29d97b6f73e69d547109cf5081578fac931e72afe95639ebe766c1b2a20")
	if err != nil {
		return nil, err
	}
	var cm []struct {
		Markdown string
		Example  int
	}
	if err := json.Unmarshal(data, &cm); err != nil {
		return nil, err
	}
	var out []chatExample
	for i, e := range cm {
		if e.Example != i+1 {
			return nil, fmt.Errorf("CommonMark entry %d is example %d", i+1, e.Example)
		}
		out = append(out, chatExample{"CM " + strconv.Itoa(e.Example), e.Markdown})
	}
	if len(out) != 652 {
		return nil, fmt.Errorf("CommonMark has %d examples, expected 652", len(out))
	}
	data, err = read("gfm-0.29.html", "b153d814fdfc8624bb6da7449162c1cd707a637f7d1c1b636eb44b9cf63fa220")
	if err != nil {
		return nil, err
	}
	root, err := html.Parse(strings.NewReader(string(data)))
	if err != nil {
		return nil, err
	}
	gfm := 0
	var walk func(*html.Node) error
	walk = func(n *html.Node) error {
		if n.Type == html.ElementNode && chatHTMLAttr(n, "class") == "example" {
			number, err := strconv.Atoi(strings.TrimPrefix(chatHTMLAttr(n, "id"), "example-"))
			if err != nil || number != gfm+1 {
				return fmt.Errorf("GFM example %q follows example %d", chatHTMLAttr(n, "id"), gfm)
			}
			var markdown []string
			var code func(*html.Node)
			code = func(c *html.Node) {
				if c.Type == html.ElementNode && c.Data == "code" && chatHTMLAttr(c, "class") == "language-markdown" {
					markdown = append(markdown, strings.ReplaceAll(chatHTMLText(c), "→", "\t"))
					return
				}
				for k := c.FirstChild; k != nil; k = k.NextSibling {
					code(k)
				}
			}
			code(n)
			if len(markdown) != 1 {
				return fmt.Errorf("GFM example %d has %d Markdown columns", number, len(markdown))
			}
			gfm = number
			out = append(out, chatExample{"GFM " + strconv.Itoa(number), markdown[0]})
			return nil
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if err := walk(c); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root); err != nil {
		return nil, err
	}
	if gfm != 677 {
		return nil, fmt.Errorf("GFM has %d examples, expected 677", gfm)
	}
	return out, nil
}

func chatHTMLAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func chatHTMLText(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(chatHTMLText(c))
	}
	return b.String()
}
