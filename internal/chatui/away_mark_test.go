package chatui

// Your own away mark is on the composer's top line, beside For me (leogr,
// 12-02), no longer in the top bar: wide and narrow, scrolled back, under
// a filter, beside the source view label and while the command is pending.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// awayModel is a connected human view of w columns whose own state is away.
func awayModel(t *testing.T, w int) (*Model, *[]Action) {
	t.Helper()
	m, _, actions := channelModel(t)
	m.opts.Account = "mh"
	m.Update(MembersMsg{Channel: "#space", Members: []Member{{Nick: "human", Account: "mh"}, {Nick: "opus", Account: "mo"}}})
	m.Update(tea.WindowSizeMsg{Width: w, Height: 24})
	m.Update(AvailabilityMsg{State: "away", Reason: "lunch"})
	return m, actions
}

// composerTopLine is the composer's top line as drawn: the last line above
// the draft that starts with the frame and the channel.
func composerTopLine(t *testing.T, m *Model) string {
	t.Helper()
	lines := frameLines(t, m)
	for i := min(m.layout.inputTop, len(lines)) - 1; i >= 0; i-- {
		if strings.HasPrefix(lines[i], "─ #") {
			return lines[i]
		}
	}
	t.Fatalf("no composer line:\n%s", strings.Join(lines, "\n"))
	return ""
}

func TestTheAwayMarkSitsBesideForMe(t *testing.T) {
	for _, w := range []int{120, 80, 60, 40, 30} {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			m, _ := awayModel(t, w)
			for _, open := range []bool{true, false} {
				m.rosterOpen = open
				line := composerTopLine(t, m)
				if !strings.HasPrefix(line, "─ #space  For me  you: away ─") {
					t.Fatalf("panel %v: composer line %q", open, line)
				}
				if top := strings.Split(view(m), "\n")[0]; strings.Contains(top, "you:") {
					t.Fatalf("panel %v: the top bar still has the mark: %q", open, top)
				}
				if _, ok := hitWith(m, hitFilter, "toggle"); !ok {
					t.Fatalf("panel %v: For me is no target", open)
				}
			}
			// Back again: no mark.
			m.Update(AvailabilityMsg{State: "back"})
			if line := composerTopLine(t, m); strings.Contains(line, "you:") || !strings.HasPrefix(line, "─ #space  For me ──") {
				t.Fatalf("back: %q", line)
			}
		})
	}
	// Narrower than the chip and the mark together: the mark gives way
	// whole, never cut, and the line still fits.
	m, _ := awayModel(t, 28)
	if line := composerTopLine(t, m); strings.Contains(line, "you") || !strings.HasPrefix(line, "─ #space  For me ─") {
		t.Fatalf("28: %q", line)
	}
}

// The mark is part of what the jump leaves to the chips: drawn while it
// fits, given way whole before the jump, the count and For me. With new
// messages the jump's longer label leaves it no room at 80 columns.
func TestTheAwayMarkGivesWayToTheJump(t *testing.T) {
	for _, c := range []struct {
		w, arrivals int
		mark, forMe bool
	}{{120, 0, true, true}, {80, 0, true, true}, {60, 0, false, true}, {40, 0, false, false},
		{120, 1, true, true}, {80, 1, false, true}} {
		t.Run(fmt.Sprint(c.w, "-", c.arrivals), func(t *testing.T) {
			m, _ := awayModel(t, c.w)
			m.rosterOpen = false
			for i := range 60 {
				arriveIn(m, "#space", fmt.Sprintf("m%02d", i), "mo", "opus", "line", time.Unix(1000, 0))
			}
			m.View()
			press(m, tea.KeyPgUp, 0)
			for i := range c.arrivals {
				arriveIn(m, "#space", fmt.Sprintf("n%02d", i), "mo", "opus", "new", time.Unix(2000, 0))
			}
			line := composerTopLine(t, m)
			if !strings.Contains(line, "↓ ") || strings.Contains(line, " new ") != (c.arrivals > 0) {
				t.Fatalf("no jump or wrong label: %q", line)
			}
			if _, chip := hitWith(m, hitFilter, "toggle"); chip != c.forMe {
				t.Fatalf("For me drawn %v, want %v: %q", chip, c.forMe, line)
			}
			if got := strings.Contains(line, "you: away"); got != c.mark || !c.mark && strings.Contains(line, "you") {
				t.Fatalf("mark drawn %v, want %v: %q", got, c.mark, line)
			}
			if c.mark && !strings.HasPrefix(line, "─ #space  For me  you: away ─") {
				t.Fatalf("not beside For me: %q", line)
			}
		})
	}
}

func TestTheAwayMarkFollowsTheFilterAndPrecedesTheSourceLabel(t *testing.T) {
	m, _ := awayModel(t, 120)
	press(m, 'm', tea.ModAlt)
	if !m.selfOnly() {
		t.Fatal("Alt+M did not filter For me")
	}
	if line := composerTopLine(t, m); !strings.HasPrefix(line, "─ #space  For me ✕  you: away ─") {
		t.Fatalf("filtered: %q", line)
	}
	press(m, 'm', tea.ModAlt)
	m.source = true
	if line := composerTopLine(t, m); !strings.HasPrefix(line, "─ #space  For me  you: away  source view ─") {
		t.Fatalf("source view: %q", line)
	}
}

func TestPendingAwayAndBackShowOnTheComposerLine(t *testing.T) {
	m, actions := awayModel(t, 80)
	paste(m, "/back")
	press(m, tea.KeyEnter, 0)
	if len(*actions) != 1 || (*actions)[0].Kind != "back" {
		t.Fatalf("/back sent %+v", *actions)
	}
	if line := composerTopLine(t, m); !strings.HasPrefix(line, "─ #space  For me  you: pending ─") {
		t.Fatalf("pending: %q", line)
	}
	m.Update(ConnectionMsg{})
	if line := composerTopLine(t, m); strings.Contains(line, "you:") {
		t.Fatalf("offline: %q", line)
	}
}

// Your call has no composer line, so the mark is not drawn while it is
// open; it is back on the line when Your call closes.
func TestYourCallHidesTheAwayMarkUntilItCloses(t *testing.T) {
	m, _ := awayModel(t, 120)
	paste(m, yourCallCommand)
	press(m, tea.KeyEnter, 0)
	if m.yourCall == nil {
		t.Fatal("/waiting did not open Your call")
	}
	if out := strings.Join(frameLines(t, m), "\n"); strings.Contains(out, "you: away") {
		t.Fatalf("mark under Your call:\n%s", out)
	}
	press(m, tea.KeyEscape, 0)
	if m.yourCall != nil {
		t.Fatal("Esc did not close Your call")
	}
	if line := composerTopLine(t, m); !strings.HasPrefix(line, "─ #space  For me  you: away ─") {
		t.Fatalf("after Your call: %q", line)
	}
}
