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
					rows := strings.Split(view(m), "\n")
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

func TestUIRulesHeaderKeepsUnreadsBeforeTopic(t *testing.T) {
	const longTopic = "Release rehearsal for frontend and API on Friday"
	for _, tc := range []struct {
		name      string
		width     int
		topic     string
		shown     string
		sameRoom  bool
		ordinary  bool
		wantTopic bool
	}{
		{name: "long topic in a narrow pane", width: 80, topic: longTopic, shown: longTopic},
		{name: "short topic with a format mark", width: 80, topic: "⟐" + wordJoiner + "Release", shown: "⟐⟐Release", wantTopic: true},
		{name: "long topic in a wide pane", width: 120, topic: longTopic, shown: longTopic, wantTopic: true},
		{name: "mention in the current room", width: 80, topic: longTopic, shown: longTopic, sameRoom: true},
		{name: "ordinary unread in another room", width: 80, topic: longTopic, shown: longTopic, ordinary: true},
		{name: "ordinary unread in the current room", width: 80, topic: longTopic, shown: longTopic, sameRoom: true, ordinary: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _, _ := channelModel(t)
			channel := "#build"
			want := "1 elsewhere"
			if tc.sameRoom {
				m = scrolledModel(t)
				m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
				m.opts.Account = "mhuman"
				channel, want = "#space", "↓ 1 new"
			}
			text := "The release build passed."
			if !tc.ordinary {
				text = "@human can you review?"
				want += " · 1 for you"
			}
			m.Update(tea.WindowSizeMsg{Width: tc.width, Height: 24})
			m.Update(TopicMsg{Channel: "#space", Text: tc.topic})
			m.Update(IncomingMsg{Message: Message{
				ID: "ping", Channel: channel, Nick: "ivy", Account: "mi", Text: text,
			}})
			header := strings.SplitN(view(m), "\n", 2)[0]
			t.Logf("header %q", header)
			if !strings.Contains(header, want) {
				t.Fatalf("the unread count disappeared from the header: %q", header)
			}
			if strings.Contains(header, tc.shown) != tc.wantTopic {
				t.Errorf("topic visibility: %q", header)
			}
			if strings.Contains(tc.topic, wordJoiner) {
				x, y := screenCell(t, m, "⟐Release")
				assertFormatHover(t, m, x, y, "U+200B")
			}
			x, y := screenCell(t, m, want)
			click(m, x, y)
			if tc.sameRoom {
				if !m.follow || m.unread != 0 {
					t.Fatal("clicking the unread count did not return to live")
				}
			} else if m.overlay == nil || m.overlay.kind != overlayChannels {
				t.Fatal("clicking the unread count did not open the channel picker")
			}
		})
	}
}

func TestUIRulesHeaderKeepsSourceModeBeforeTopic(t *testing.T) {
	const topic = "Release rehearsal for frontend and API on Friday"
	for _, width := range []int{80, 120} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m, _, _ := channelModel(t)
			m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
			m.Update(TopicMsg{Channel: "#space", Text: topic})
			paste(m, "/source")
			press(m, tea.KeyEnter, 0)
			header := strings.SplitN(view(m), "\n", 2)[0]
			t.Logf("header %q", header)
			if !m.source || !strings.Contains(header, "source view") {
				t.Fatalf("the header lost the active source mode: %q", header)
			}
			if strings.Contains(header, topic) != (width == 120) {
				t.Errorf("topic visibility: %q", header)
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
