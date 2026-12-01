package chatui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

func TestUIRulesConnectionAndKeyboardDestination(t *testing.T) {
	for _, width := range []int{40, 80, 120} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/dark=%t", width, dark), func(t *testing.T) {
				m, log := livePeekModelAt(t, width, 30)
				m.theme = spaceview.NewTheme(dark, nil, m.opts.Icons)
				if width == 40 {
					identity := m.opts.Identities["msol5"]
					identity.Nick = "箱sol5"
					m.opts.Identities["msol5"] = identity
				}
				frame := view(m)
				header := strings.SplitN(frame, "\n", 2)[0]
				t.Logf("header %q", header)
				if !strings.HasSuffix(header, "◉ LIVE ") || strings.Contains(frame, "Preview · ") ||
					strings.Contains(frame, "╭─ LIVE") || !strings.Contains(frame, "╭─") {
					t.Errorf("connection or read-only screen:\n%s", frame)
				}
				m.yourCall.action = 0
				press(m, tea.KeyEnter, 0)
				if frame = view(m); !strings.Contains(frame, "╭─ LIVE") || strings.Contains(frame, "Keys →") {
					t.Errorf("the live frame should show LIVE:\n%s", frame)
				}
				m.Update(PeekFrameMsg{Key: m.peekKey})
				if frame = view(m); !strings.Contains(frame, "LIVE · empty") {
					t.Errorf("empty screen lost its LIVE label:\n%s", frame)
				}
				press(m, 'x', 0)
				if len(log.inputs) != 1 || log.inputs[0].Key.Code != 'x' {
					t.Fatalf("box input: %+v", log.inputs)
				}
				press(m, ']', tea.ModCtrl)
				frame = view(m)
				if m.acting || len(log.inputs) != 1 || strings.Contains(frame, "LIVE · empty") || !strings.Contains(frame, "Empty screen") {
					t.Fatalf("return to chat left a live label or lost the empty screen:\n%s", frame)
				}
			})
		}
	}
}

func TestUIRulesAwayAndFailureAreVisibleWithoutColour(t *testing.T) {
	for _, reason := range []string{"", "lunch"} {
		for _, failed := range []bool{false, true} {
			t.Run(fmt.Sprintf("reason=%q/failed=%t", reason, failed), func(t *testing.T) {
				m := presenceModel(t)
				m.Update(MembersMsg{Channel: "#space", Members: []Member{{Nick: "opus", Account: "mopus", Away: true, AwayReason: reason}}})
				if failed {
					now := time.Now()
					m.Update(AgentsMsg{At: now, Runtime: map[string]AgentRuntime{"mopus": {
						State: RuntimeState{Kind: StateFailed, At: now, Source: SourceHook, Category: "rate_limit"},
					}}})
				}
				for _, width := range []int{40, 80, 120} {
					m.Update(tea.WindowSizeMsg{Width: width, Height: 25})
					m.rosterOpen, m.rosterOverlay = true, true
					rows := strings.Split(panelOf(view(m)), "\n") // not the room's away line
					var name, detail string
					for i, row := range rows[:len(rows)-1] {
						if strings.Contains(row, "opus") {
							name, detail = row, rows[i+1]
							break
						}
					}
					t.Logf("%d columns: %q / %q", width, name, detail)
					if name == "" {
						t.Fatalf("%d columns: missing participant", width)
					}
					if failed {
						if !strings.Contains(name, "away") || !strings.Contains(detail, "rate limit") {
							t.Errorf("%d columns: wanted away and rate limit, got %q / %q", width, name, detail)
						}
					} else {
						want := reason
						if want == "" {
							want = "away"
						}
						if !strings.Contains(detail, want) {
							t.Errorf("%d columns: missing %q in %q", width, want, detail)
						}
					}
				}
			})
		}
	}
}

func TestUIRulesTranscriptShowsFocusedAnswerWithoutColour(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Proceed?"), t0)
	focusTranscriptChoice(t, m, "No")
	if frame := view(m); !strings.Contains(frame, "▸No") || strings.Contains(frame, "▸Yes") {
		t.Fatalf("focused choice missing from painted frame:\n%s", frame)
	}
}

// Restyle part 2: the top bar says where you are and whether you are
// connected. Unread and for-you counts are in the panel (another room) or
// in the composer's jump (this room); the topic takes the bar's room.
func TestUIRulesHeaderCarriesNoCounts(t *testing.T) {
	const longTopic = "Release rehearsal for frontend and API on Friday, then the gate and the merge"
	for _, tc := range []struct {
		name     string
		width    int
		sameRoom bool
		ordinary bool
	}{
		{name: "mention in another room", width: 80},
		{name: "ordinary unread in another room", width: 80, ordinary: true},
		{name: "mention in the current room", width: 80, sameRoom: true},
		{name: "ordinary unread in the current room", width: 120, sameRoom: true, ordinary: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _, _ := channelModel(t)
			channel := "#build"
			if tc.sameRoom {
				m = scrolledModel(t)
				m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
				m.opts.Account = "mhuman"
				channel = "#space"
			}
			text := "The release build passed."
			if !tc.ordinary {
				text = "@human can you review?"
			}
			m.Update(tea.WindowSizeMsg{Width: tc.width, Height: 24})
			m.Update(TopicMsg{Channel: "#space", Text: longTopic})
			m.Update(IncomingMsg{Message: Message{
				ID: "ping", Channel: channel, Nick: "ivy", Account: "mi", Text: text,
			}})
			frame := view(m)
			header := strings.SplitN(frame, "\n", 2)[0]
			for _, gone := range []string{"elsewhere", "for you", "new", "online", "away", "▾"} {
				if strings.Contains(header, gone) {
					t.Fatalf("the header still says %q: %q", gone, header)
				}
			}
			if !strings.Contains(header, "#space · Release rehearsal") || strings.Contains(header, "…") != (tc.width == 80) {
				t.Fatalf("the topic does not follow the channel, cut to the room: %q", header)
			}
			if tc.sameRoom {
				if !strings.Contains(frame, "↓ 1 new") {
					t.Fatalf("the jump lost this room's new count:\n%s", frame)
				}
				return
			}
			_, row := lineWith(t, m, "#build")
			want := " @1 "
			if tc.ordinary {
				want = " 1 "
			}
			if side, _, _ := strings.Cut(row, "│"); !strings.Contains(side, want) {
				t.Fatalf("the panel's #build row lost its count %q: %q", want, row)
			}
		})
	}
}

// The source view label is beside the filter chips, above the composer,
// not in the top bar.
func TestUIRulesSourceModeLabelIsAboveTheComposer(t *testing.T) {
	const topic = "Release rehearsal for frontend and API on Friday"
	for _, width := range []int{80, 120} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m, _, _ := channelModel(t)
			m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
			m.Update(TopicMsg{Channel: "#space", Text: topic})
			paste(m, "/source")
			press(m, tea.KeyEnter, 0)
			lines := strings.Split(view(m), "\n")
			if !m.source || strings.Contains(lines[0], "source view") {
				t.Fatalf("source mode in the header: %q", lines[0])
			}
			y, _ := lineWith(t, m, "source view")
			if y != m.layout.inputTop-2 && y != m.layout.inputTop-1 {
				t.Fatalf("the label is on row %d, not the divider above the composer (%d):\n%s", y, m.layout.inputTop, view(m))
			}
			if !strings.Contains(lines[0], "#space · Release") {
				t.Errorf("topic missing: %q", lines[0])
			}
		})
	}
}

func TestChatHeaderGoesOfflineWhenRoomDisconnects(t *testing.T) {
	m, _ := readyModel()
	for _, width := range []int{40, 80, 120} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
			header := func() string { return strings.SplitN(view(m), "\n", 2)[0] }
			m.Update(ConnectionMsg{Connected: false})
			if line := header(); !strings.HasSuffix(line, " OFFLINE ") || strings.Contains(line, "◉ LIVE") {
				t.Fatalf("disconnected header: %q", line)
			}
			m.Update(ConnectionMsg{Connected: true})
			if line := header(); !strings.HasSuffix(line, "◉ LIVE ") {
				t.Fatalf("reconnected header: %q", line)
			}
		})
	}
}
