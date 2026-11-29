package chatui

// A transcript build reuses each message's assembled body rows when what
// they were assembled from is unchanged (assembledRows). Two views get the
// same random events, one reusing rows and one assembling every row afresh
// as before; after every event their screens and their transcript rows must
// be equal.

import (
	"fmt"
	"math/rand"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
)

func rowCacheModel(t *testing.T) *Model {
	m, _, _ := imageModel(t)
	m.opts.PreviewImage = func(PreviewRequest) tea.Cmd { return nil }
	m.opts.ReleasePreview = func(string) tea.Cmd { return nil }
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.Update(tea.ColorProfileMsg{Profile: colorprofile.TrueColor})
	return m
}

func rowCacheOp(r *rand.Rand, n *int) (string, func(m *Model)) {
	*n++
	id := fmt.Sprintf("r%d", *n)
	at := time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC).Add(time.Duration(*n) * 37 * time.Minute)
	nicks := []string{"sol5", "agy", "human", "opus3"}
	nick := nicks[r.Intn(len(nicks))]
	texts := []string{
		"plain words about the build",
		"see `follow docs/a.md` and https://example.com/x for **more**",
		"@human please check\n\n```yoloctl\nbox list --json\n```",
		"| a | b |\n|---|---|\n| 1 | a long cell that wraps at narrow widths |",
		"- one\n- two\n  - nested @sol5\n\n> quoted",
		"```go\nfunc f() {}\n```",
	}
	switch k := r.Intn(100); {
	case k < 30:
		text := texts[r.Intn(len(texts))]
		reply := ""
		if r.Intn(4) == 0 && *n > 2 {
			reply = fmt.Sprintf("r%d", r.Intn(*n-1)+1)
		}
		return "message", func(m *Model) {
			m.Update(IncomingMsg{Message: Message{ID: id, Account: "m" + nick, Nick: nick, Channel: "#space", Text: text, ReplyTo: reply, Time: at}})
		}
	case k < 36:
		return "artifact", func(m *Model) {
			msg := announcement("mother", "#space", fmt.Sprintf("shot%d.png", *n), "PNGDATA")
			msg.ID, msg.Time = id, at
			m.Update(IncomingMsg{Message: msg})
		}
	case k < 60:
		keys := []tea.Key{{Code: tea.KeyUp}, {Code: tea.KeyDown}, {Code: tea.KeyTab}, {Code: tea.KeyTab, Mod: tea.ModShift},
			{Code: tea.KeyEscape}, {Code: tea.KeyPgUp}, {Code: tea.KeyPgDown}, {Code: 's', Mod: tea.ModCtrl}, {Code: tea.KeyEnter}}
		key := keys[r.Intn(len(keys))]
		return "key " + key.String(), func(m *Model) { m.Update(tea.KeyPressMsg(key)) }
	case k < 70:
		x, y := r.Intn(100), r.Intn(30)
		return fmt.Sprintf("click %d,%d", x, y), func(m *Model) {
			m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
		}
	case k < 76:
		btn := []tea.MouseButton{tea.MouseWheelUp, tea.MouseWheelDown}[r.Intn(2)]
		return "wheel", func(m *Model) { m.Update(tea.MouseWheelMsg{X: 10, Y: 10, Button: btn}) }
	case k < 82:
		w, h := []int{20, 24, 40, 80, 100, 160}[r.Intn(6)], []int{12, 24, 30}[r.Intn(3)]
		return fmt.Sprintf("resize %dx%d", w, h), func(m *Model) { m.Update(tea.WindowSizeMsg{Width: w, Height: h}) }
	case k < 88:
		supported := r.Intn(2) == 0
		return fmt.Sprintf("previews %v", supported), func(m *Model) {
			m.Update(PreviewCapabilityMsg{Supported: supported, Generation: uint64(*n), MaxCols: 60, MaxRows: 12})
		}
	case k < 92:
		x, y := r.Intn(100), r.Intn(30)
		return "motion", func(m *Model) { m.Update(tea.MouseMotionMsg{X: x, Y: y}) }
	case k < 96:
		return "catalog", func(m *Model) { m.Update(AgentsMsg{At: at}) }
	default:
		var burst []Message
		for j := range 60 {
			burst = append(burst, Message{ID: fmt.Sprintf("%s-%d", id, j), Account: "mop", Nick: "opus3", Channel: "#space", Text: "log line", Time: at})
		}
		return "burst", func(m *Model) {
			for _, msg := range burst {
				m.Update(IncomingMsg{Message: msg})
			}
		}
	}
}

// clientID is the random local ID a sent message gets: each view draws
// its own, so rows are compared with them numbered in order of appearance.
var clientID = regexp.MustCompile(`client:[A-Z0-9]+`)

func rowCacheText(rows []transcriptRow) []string {
	seen := map[string]string{}
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = clientID.ReplaceAllStringFunc(fmt.Sprintf("%+v", row), func(id string) string {
			if _, ok := seen[id]; !ok {
				seen[id] = fmt.Sprintf("client:%d", len(seen))
			}
			return seen[id]
		})
	}
	return out
}

func TestReusedRowsDrawTheSame(t *testing.T) {
	defer func() { assembleRowCache = true }()
	events, reused := 0, 0
	for seed := int64(1); seed <= 10; seed++ {
		r := rand.New(rand.NewSource(seed))
		a, b := rowCacheModel(t), rowCacheModel(t)
		n := 0
		for step := 1; step <= 150; step++ {
			name, op := rowCacheOp(r, &n)
			assembleRowCache = true
			op(a)
			va := a.View().Content
			assembleRowCache = false
			op(b)
			vb := b.View().Content
			assembleRowCache = true
			events++
			reused += len(a.rowCache)
			if va != vb {
				la, lb := strings.Split(va, "\n"), strings.Split(vb, "\n")
				for i := range min(len(la), len(lb)) {
					if la[i] != lb[i] {
						t.Fatalf("seed %d step %d (%s): row %d differs\n reused: %q\n fresh:  %q", seed, step, name, i+1, la[i], lb[i])
					}
				}
				t.Fatalf("seed %d step %d (%s): screens differ in length", seed, step, name)
			}
			if ra, rb := rowCacheText(a.lastTranscript), rowCacheText(b.lastTranscript); !reflect.DeepEqual(ra, rb) {
				for i := range min(len(ra), len(rb)) {
					if ra[i] != rb[i] {
						t.Logf("row %d\n reused: %s\n fresh:  %s", i, ra[i], rb[i])
						break
					}
				}
				t.Fatalf("seed %d step %d (%s): transcript rows differ (%d vs %d)", seed, step, name, len(ra), len(rb))
			}
		}
	}
	t.Logf("%d events compared, %d message row blocks kept across them", events, reused)
}

// BenchmarkTranscriptSelectionMove moves the selection between the two
// latest of 256 mixed messages and draws: each step rebuilds the transcript,
// and only the two messages whose mark changed are assembled again.
func BenchmarkTranscriptSelectionMove(b *testing.B) {
	m, _ := readyModel()
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	at := time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)
	bodies := []string{
		"Plain message with some **bold** and `code` and a link https://example.com/x",
		"Check:\n\n```yoloctl\nbox list --json\n```\n\nand also\n\n```go\nfunc f() {\n\treturn\n}\n```",
		"| a | b |\n|---|---|\n| 1 | x |\n| y | z |",
		"- item\n- item two\n  - nested @human\n\n> quoted text here",
	}
	for i := range 256 {
		m.Update(IncomingMsg{Message: Message{ID: fmt.Sprintf("m%03d", i), Nick: []string{"alice", "bob", "carol"}[i%3], Text: bodies[i%4], Time: at.Add(time.Duration(i) * time.Second)}})
	}
	m.View()
	keys := []string{messageKey(m.messages[len(m.messages)-1]), messageKey(m.messages[len(m.messages)-2])}
	b.ResetTimer()
	for i := range b.N {
		m.pick(keys[i%2])
		m.View()
	}
}
