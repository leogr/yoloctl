package chatui

// One View of an open Your call scans the loaded history once and shares it
// (yourCallFrame). These tests hold the rule that makes it safe: two views
// get the same random events, one drawing with the shared scan and one
// without (as before); after every event their screens and Your call state
// must be equal. The events are archyFable's from the C1 review: messages,
// questions, replies, keys, clicks, resizes, agents, screen frames, catalog
// and room changes, remembered dismissals and bursts that evict history.

import (
	"fmt"
	"math/rand"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type scanHandle struct{}

// scanPeeks records every screen a model asks for, so two views can be
// compared on the previews they start, not only on what they draw.
var scanPeeks = map[*Model][]string{}

func (scanHandle) Stop()               {}
func (scanHandle) Send(PeekInput) bool { return true }
func (scanHandle) Activate()           {}

var scanChannels = []string{"#space", "#build", "#review"}

func scanInfos() []ChannelInfo {
	var infos []ChannelInfo
	for _, n := range scanChannels {
		infos = append(infos, ChannelInfo{Name: n})
	}
	return infos
}

// scanIdentities are the room's identities in a few variants: a second
// account taking the person's nickname makes "@human" ambiguous, a rename
// moves a box's name, the person's own entry adds a second name.
func scanIdentities(v int) map[string]Identity {
	ids := map[string]Identity{
		"msol5": {Name: "sol5", Nick: "sol5", Box: true, Agent: "codex"},
		"msol7": {Name: "sol7", Nick: "sol7", Box: true, Agent: "codex"},
		"magy":  {Name: "agy", Nick: "agy", Box: true, Agent: "agy"},
		"mop":   {Name: "opus3", Nick: "opus3", Box: true, Agent: "claude"},
	}
	switch v % 4 {
	case 1:
		ids["mx"] = Identity{Name: "other", Nick: "human"}
	case 2:
		ids["magy"] = Identity{Name: "argon", Nick: "argon", Box: true, Agent: "agy"}
	case 3:
		ids["mh"] = Identity{Name: "lee", Nick: "human", Human: true}
	}
	return ids
}

func scanModel() *Model {
	m, _ := readyModel()
	m.opts.Control = func(Action) tea.Cmd { return nil }
	m.Update(CatalogMsg{Generation: 1, Default: scanChannels[0], Channels: scanInfos(), Applied: true})
	for _, n := range scanChannels {
		m.Update(MembershipMsg{Channel: n, State: "joined"})
	}
	m.opts.Account = "mh"
	m.opts.TerminalPeek = "live"
	m.opts.Peek = func(r PeekRequest) PeekHandle {
		scanPeeks[m] = append(scanPeeks[m], r.Key)
		return scanHandle{}
	}
	m.opts.Identities = scanIdentities(0)
	m.opts.YourCall = YourCallOptions{Scope: "room-a\x00mh", Room: "room-a"}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.openYourCall()
	return m
}

// scanOp is one event; apply gives it to a model.
type scanOp struct {
	name  string
	apply func(m *Model)
}

type scanGen struct {
	r     *rand.Rand
	n     int
	ids   map[string][]string // loaded message IDs per channel
	gen   uint64
	start time.Time
	now   time.Time
	room  int
}

func scanNewGen(seed int64) *scanGen {
	now := time.Now()
	return &scanGen{r: rand.New(rand.NewSource(seed)), ids: map[string][]string{}, gen: 1, start: now.Add(-3 * time.Hour), now: now}
}

func (g *scanGen) message(channel, account, nick, text, reply string) scanOp {
	g.n++
	id := fmt.Sprintf("s%d", g.n)
	g.ids[channel] = append(g.ids[channel], id)
	msg := Message{ID: id, Channel: channel, Account: account, Nick: nick, Text: text, ReplyTo: reply, Time: g.start.Add(time.Duration(g.n) * time.Second)}
	return scanOp{"message " + channel + " " + account, func(m *Model) { m.Update(IncomingMsg{Message: msg}) }}
}

func (g *scanGen) next() scanOp {
	r := g.r
	channel := scanChannels[r.Intn(len(scanChannels))]
	senders := [][2]string{{"mop", "opus3"}, {"magy", "agy"}, {"msol5", "sol5"}, {"mx", "human"}}
	s := senders[r.Intn(len(senders))]
	switch k := r.Intn(100); {
	case k < 14:
		return g.message(channel, s[0], s[1], fmt.Sprintf("progress note %d on the arm64 runner", g.n), "")
	case k < 30:
		return g.message(channel, s[0], s[1], fmt.Sprintf("@human build %d failed.\n```choices\nWhich build should I test?\n- Signed build\n- Nightly\n```", g.n), "")
	case k < 35:
		return g.message(channel, s[0], s[1], fmt.Sprintf("@sol5 step %d?\n```choices\nGo on?\n- Yes\n- No\n```", g.n), "")
	case k < 45:
		reply := ""
		if l := g.ids[channel]; len(l) > 0 {
			reply = l[r.Intn(len(l))]
		}
		return g.message(channel, "mh", "human", "Signed build", reply)
	case k < 49:
		reply := ""
		if l := g.ids[channel]; len(l) > 0 {
			reply = l[r.Intn(len(l))]
		}
		return g.message(channel, s[0], s[1], "noted", reply)
	case k < 68:
		keys := []rune{tea.KeyUp, tea.KeyDown, tea.KeyEnter, tea.KeyEscape, tea.KeyLeft, tea.KeyRight, tea.KeyTab, tea.KeyPgUp, tea.KeyPgDown}
		code := keys[r.Intn(len(keys))]
		return scanOp{fmt.Sprintf("key %d", code), func(m *Model) { press(m, code, 0) }}
	case k < 73:
		w, h := []int{60, 80, 99, 100, 120, 160}[r.Intn(6)], []int{12, 24, 30, 40}[r.Intn(4)]
		return scanOp{fmt.Sprintf("resize %dx%d", w, h), func(m *Model) { m.Update(tea.WindowSizeMsg{Width: w, Height: h}) }}
	case k < 80:
		rt := map[string]AgentRuntime{}
		if r.Intn(3) > 0 {
			rt["msol5"] = waiting(launchA, []string{StateWaitingPermission, StateWaitingInput, "working"}[r.Intn(3)], g.now.Add(-6*time.Minute))
		}
		if r.Intn(2) > 0 {
			rt["msol7"] = waiting(launchSol7, StateWaitingInput, g.now.Add(-2*time.Minute))
		}
		at := g.now
		return scanOp{fmt.Sprintf("agents %d waits", len(rt)), func(m *Model) { m.Update(AgentsMsg{Runtime: rt, At: at}) }}
	case k < 84:
		lines := []string{"• Ran git status --short", "", "Allow command?", fmt.Sprintf("  $ git tag -s v0.%d.0", r.Intn(9)), "> 1. Yes", "  2. No"}
		return scanOp{"screen frame", func(m *Model) {
			if m.peekKey != "" {
				m.Update(PeekFrameMsg{Key: m.peekKey, Lines: lines, Rows: 6, Cols: 40})
			}
		}}
	case k < 88:
		g.gen++
		gen, v := g.gen, r.Intn(4)
		return scanOp{fmt.Sprintf("catalog identities variant %d", v), func(m *Model) {
			m.Update(CatalogMsg{Generation: gen, Default: scanChannels[0], Channels: scanInfos(), Applied: true, Identities: scanIdentities(v)})
		}}
	case k < 90:
		g.room += r.Intn(2)
		room := fmt.Sprintf("room-%d", g.room)
		v := r.Intn(4)
		return scanOp{"reconnect to " + room, func(m *Model) {
			yc := YourCallOptions{Scope: room + "\x00mh", Room: room}
			m.Update(SessionMsg{Nick: "human", Account: "mh", Identities: scanIdentities(v), YourCall: &yc})
			m.Update(ConnectionMsg{Connected: true})
		}}
	case k < 93:
		// The person closes a loaded message with a status mark.
		reply := ""
		if l := g.ids[channel]; len(l) > 0 {
			reply = l[r.Intn(len(l))]
		}
		return g.message(channel, "mh", "human", doneFor(reply), reply)
	case k < 94:
		x, y := r.Intn(160), r.Intn(40)
		return scanOp{fmt.Sprintf("click %d,%d", x, y), func(m *Model) {
			m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
		}}
	case k < 96:
		// Pointer motion, alone or as a drag: the kept scan's inert path
		// (yourCallInert), each motion drawn by the caller.
		x, y, drag := r.Intn(160), r.Intn(40), r.Intn(2) == 0
		return scanOp{fmt.Sprintf("motion %d,%d drag %v", x, y, drag), func(m *Model) {
			if drag {
				m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			}
			m.Update(tea.MouseMotionMsg{X: x + 1, Y: y, Button: tea.MouseLeft})
			m.View()
			m.Update(tea.MouseMotionMsg{X: x + 2, Y: y + 1})
			if drag {
				m.Update(tea.MouseReleaseMsg{X: x + 2, Y: y + 1, Button: tea.MouseLeft})
			}
		}}
	case k < 98:
		var burst []scanOp
		for range 70 {
			burst = append(burst, g.message(channel, "mop", "opus3", fmt.Sprintf("log line %d", g.n), ""))
		}
		return scanOp{"burst of 70 messages in " + channel, func(m *Model) {
			for _, op := range burst {
				op.apply(m)
			}
		}}
	default:
		return scanOp{"open Your call", func(m *Model) {
			if m.yourCall == nil {
				m.openYourCall()
			}
		}}
	}
}

// scanClock is the only text two draws of the same state may differ in:
// an age (now, 7m, 3h, 2d) or a clock time (08:23) read between them.
var scanClock = regexp.MustCompile(`\b(now|\d+[smhd]|\d{1,2}:\d{2})\b`)

func scanDraw(a, b *Model) (string, string) {
	yourCallShareScan = true
	va := a.View().Content
	yourCallShareScan = false
	vb := b.View().Content
	yourCallShareScan = true
	return va, vb
}

func scanKeys(m *Model) []string {
	rows, gaps := m.yourCallRows()
	var out []string
	for _, r := range rows {
		out = append(out, r.key.channel+"/"+r.key.id)
	}
	return append(out, gaps...)
}

func TestYourCallSharedScanDrawsTheSame(t *testing.T) {
	seeds, steps := 24, 150
	events, frames, open, withQuestions, withBoxes, maxQuestions := 0, 0, 0, 0, 0, 0
	for seed := 1; seed <= seeds; seed++ {
		g := scanNewGen(int64(seed))
		a, b := scanModel(), scanModel()
		defer delete(scanPeeks, a)
		defer delete(scanPeeks, b)
		for step := 1; step <= steps; step++ {
			op := g.next()
			op.apply(a)
			yourCallShareScan = false // b never shares, also inside an op
			op.apply(b)
			yourCallShareScan = true
			events++
			va, vb := scanDraw(a, b)
			if va != vb && scanClock.ReplaceAllString(va, "") == scanClock.ReplaceAllString(vb, "") {
				va, vb = scanDraw(a, b) // the clock ticked between the two draws
			}
			frames++
			if a.yourCall != nil {
				open++
				rows, _ := a.yourCallRows()
				q, w := 0, 0
				for _, r := range rows {
					if r.wait == nil {
						q++
					} else {
						w++
					}
				}
				if q > 0 {
					withQuestions++
				}
				if w > 0 {
					withBoxes++
				}
				maxQuestions = max(maxQuestions, q)
			}
			if va != vb {
				la, lb := strings.Split(va, "\n"), strings.Split(vb, "\n")
				for i := range min(len(la), len(lb)) {
					if la[i] != lb[i] {
						t.Fatalf("seed %d step %d (%s): screens differ at row %d\n shared: %q\n fresh:  %q", seed, step, op.name, i+1, la[i], lb[i])
					}
				}
				t.Fatalf("seed %d step %d (%s): screens differ in length %d vs %d", seed, step, op.name, len(la), len(lb))
			}
			if !reflect.DeepEqual(a.choiceAnswers, b.choiceAnswers) || !reflect.DeepEqual(a.yourCallAnswered, b.yourCallAnswered) || !reflect.DeepEqual(a.yourCallClosed, b.yourCallClosed) ||
				!reflect.DeepEqual(scanKeys(a), scanKeys(b)) || (a.yourCall == nil) != (b.yourCall == nil) || a.yourCallFrame != nil || b.yourCallFrame != nil ||
				!reflect.DeepEqual(scanPeeks[a], scanPeeks[b]) || a.peekRow != b.peekRow || a.acting != b.acting {
				t.Fatalf("seed %d step %d (%s): Your call state differs", seed, step, op.name)
			}
		}
	}
	t.Logf("%d seeds x %d events = %d events, %d frames compared; Your call open in %d of them, with at least one question in %d (most at once: %d) and at least one waiting box in %d; 0 differences in the drawn screen or the Your call state", seeds, steps, events, frames, open, withQuestions, maxQuestions, withBoxes)
}

// The shared scan lives only inside one View: after it no request reuses
// it, so a reply between two Views moves the pending row to In resolution,
// still listed with its detail.
func TestYourCallSharedScanEndsWithItsView(t *testing.T) {
	m := scanModel()
	m.Update(IncomingMsg{Message: Message{ID: "q", Channel: "#space", Account: "magy", Nick: "agy", Text: "@human ready?\n```choices\nShip it?\n- Yes\n- No\n```", Time: time.Now()}})
	if !strings.Contains(m.View().Content, "Ship it?") || m.yourCallFrame != nil {
		t.Fatalf("the question is listed and the frame ends with the View")
	}
	m.Update(IncomingMsg{Message: Message{ID: "a", Channel: "#space", Account: "mh", Nick: "human", ReplyTo: "q", Text: "Yes", Time: time.Now()}})
	if rows, _ := m.yourCallRows(); len(rows) != 1 || rows[0].stage != stageResolving {
		t.Fatalf("outside a View the rows are read afresh: %+v", rows)
	}
	if got := m.View().Content; !strings.Contains(ansi.Strip(got), "IN RESOLUTION 1") || !strings.Contains(got, "Ship it?") {
		t.Fatalf("the answered detail should stay while the pending count updates:\n%s", got)
	}
}
