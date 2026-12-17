package chatui

// archyAstra2's review fixtures for S5 r1 (b233f955), kept as regression
// tests: they fail on r1 and on 2b791460.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/managedchat"
)

func TestAstra2ManageCompletedAdd(t *testing.T) {
	for _, removedAgain := range []bool{false, true} {
		name := "ordinary completion"
		if removedAgain {
			name = "another operator removes the member before the read"
		}
		t.Run(name, func(t *testing.T) {
			enrolled := func(g int) *ManageSnapshot {
				s := manageFixture()
				s.Boxes[2].Member, s.Boxes[2].MemberBox = "m-pip", "d-pip"
				s.Generation, s.Applied = g, g
				return s
			}
			h := newManageHarness(t, 100)
			h.open(t, enrolled(7))
			h.row(t, "#research")
			h.button(t, "Add box…")
			h.row(t, "pip")
			h.button(t, "Add pip")
			if len(h.steps) != 1 || h.steps[0].Kind != ManageAdd {
				t.Fatalf("initial add: %+v", h.steps)
			}
			after := enrolled(8)
			if removedAgain {
				after.Generation, after.Applied = 9, 9
			} else {
				after.Channels[1].Members = append(after.Channels[1].Members, "m-pip")
			}
			h.m.Update(ManageResultMsg{Step: h.steps[0], State: ManageDone, Snapshot: after})
			if len(h.steps) != 1 {
				t.Errorf("one click submitted %d commands: %+v", len(h.steps), h.steps)
			}
		})
	}
}

func TestAstra2ManagePreviewNavigation(t *testing.T) {
	for _, leave := range []bool{false, true} {
		name := "while still on the form"
		if leave {
			name = "after Back and opening a different channel"
		}
		t.Run(name, func(t *testing.T) {
			h := newManageHarness(t, 120)
			s := manageFixture()
			s.Channels = append(s.Channels, ManagedChannel{Name: "#docs", ID: "c-docs"})
			h.open(t, s)
			h.row(t, "#research")
			h.button(t, "Create box from template…")
			h.m.Update(TemplatesMsg{Templates: []string{"user/dev"}})
			typeManage(h.m, "quinn")
			h.key(tea.KeyDown, 0)
			typeManage(h.m, "work")
			h.key(tea.KeyDown, 0)
			h.key(tea.KeyEnter, 0)
			h.button(t, "Preview…")
			if len(h.previews) != 1 {
				t.Fatal("preview request missing")
			}
			if leave {
				h.button(t, "Back")
				h.button(t, "Back")
				h.row(t, "#docs")
				if !strings.Contains(h.screen(), "#docs · Team") {
					t.Fatal("not in #docs before delivery")
				}
			}
			h.m.Update(TemplatePreviewMsg{Request: h.previews[0], Preview: &TemplatePreview{Digest: "dg"}})
			frame := h.screen()
			if leave {
				if h.m.overlay.manage.page != manageChannel || !strings.Contains(frame, "#docs · Team") {
					t.Errorf("abandoned #research preview replaced the current page; action=%q\n%s", h.m.manageButtons(), frame)
				}
			} else if h.m.overlay.manage.page != manageConfirm || !strings.Contains(frame, "#research.") {
				t.Fatal("current preview did not open its own confirmation")
			}
		})
	}
}

func TestAstra2ManageUnobservedRoster(t *testing.T) {
	for _, state := range []string{"catalog only", "joined and present", "joined and absent"} {
		t.Run(state, func(t *testing.T) {
			h := newManageHarness(t, 100)
			h.m.Update(CatalogMsg{Generation: 7, Default: "#space", Channels: []ChannelInfo{{Name: "#space"}, {Name: "#research"}}})
			s := manageFixture()
			s.Boxes[1].Account = "ivy-acct"
			s.Channels[1].Operators = nil
			if state != "catalog only" {
				h.m.Update(MembershipMsg{Channel: "#research", State: "joined"})
				roster := []Member{{Account: "human", Nick: "person"}}
				if state == "joined and present" {
					roster = append(roster, Member{Account: "ivy-acct", Nick: "ivy"})
				}
				h.m.Update(MembersMsg{Channel: "#research", Members: roster})
			}
			h.open(t, s)
			h.row(t, "#research")
			frame := h.screen()
			var row string
			for _, line := range strings.Split(frame, "\n") {
				if strings.Contains(line, "ivy") {
					row = line
					break
				}
			}
			if row == "" {
				t.Fatal("no Ivy in Team")
			}
			t.Logf("%s", strings.TrimSpace(row))
			switch state {
			case "catalog only":
				if strings.Contains(row, "not joined") || !strings.Contains(row, "not shown") {
					t.Errorf("unobserved roster reported a membership result")
				}
			case "joined and present":
				if !strings.Contains(row, "joined") || strings.Contains(row, "not joined") {
					t.Error("present member not reported")
				}
			case "joined and absent":
				if !strings.Contains(row, "not joined") {
					t.Error("observed absence not reported")
				}
			}
		})
	}
}

// Run the generations shown to Chat through a private, file-backed room.
// Applied server state is supplied by the fixture, as in the dialog's tests.
func TestAstra2ManageStoreAndReread(t *testing.T) {
	disk := t.TempDir()
	if err := os.Mkdir(filepath.Join(disk, "config"), 0700); err != nil {
		t.Fatal(err)
	}
	store := managedchat.Store{Disk: disk, DiskID: managedchat.NewID(), UID: os.Geteuid(), GID: os.Getegid()}
	bid := managedchat.NewID()
	inventory := managedchat.Inventory{Complete: true, Declarations: map[string]string{"pip": bid}, Runtime: map[string]bool{}}
	must := func(room *managedchat.Room, err error) *managedchat.Room {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return room
	}
	room := must(store.EnsureBackend("", "person", inventory, managedchat.ServerBackendVM))
	room = must(store.CreateChannel(room.ID, "#research", room.Generation, inventory))
	room = must(store.Enroll(managedchat.Box{Name: "pip", ID: bid}, room.Generation, inventory))
	member := room.Members[0]
	channel := room.Channels[1]
	read := func() *ManageSnapshot {
		r := must(store.Load())
		s := &ManageSnapshot{Room: r.ID, Generation: int(r.Generation), Applied: int(r.Generation), Boxes: []ManagedBox{{Name: "pip", ID: bid, Member: member.ID, MemberBox: member.BoxID}}}
		for _, c := range r.ChannelCatalog() {
			s.Channels = append(s.Channels, ManagedChannel{Name: c.Name, ID: c.ID, Members: c.Members})
		}
		return s
	}
	h := newManageHarness(t, 100)
	h.open(t, read())
	h.row(t, "#research")
	h.button(t, "Add box…")
	h.row(t, "pip")
	h.button(t, "Add pip")
	if len(h.steps) != 1 || h.steps[0].Kind != ManageAdd {
		t.Fatalf("initial add: %v", h.steps)
	}
	apply := func(step ManageStep) *managedchat.Room {
		return must(store.SetChannelMember(step.Room, step.ChannelID, member.ID, step.BoxID, true, uint64(step.Generation), inventory))
	}
	r := apply(h.steps[0])
	if !slices.Contains(r.Channels[1].Members, member.ID) {
		t.Fatal("first add did not persist")
	}
	r = must(store.SetChannelMember(r.ID, channel.ID, member.ID, bid, false, r.Generation, inventory))
	if slices.Contains(r.Channels[1].Members, member.ID) {
		t.Fatal("remove did not persist")
	}
	h.m.Update(ManageResultMsg{Step: h.steps[0], State: ManageDone, Snapshot: read()})
	if len(h.steps) > 1 {
		apply(h.steps[1])
	}
	final := must(store.Load())
	if slices.Contains(final.Channels[1].Members, member.ID) {
		t.Errorf("one click re-added Pip after separate removal: original generation %d, removed at %d, final %d; commands=%d", h.steps[0].Generation, r.Generation, final.Generation, len(h.steps))
	}
}

func TestAstra2ManageReaderSelection(t *testing.T) {
	for _, action := range []string{"create", "restore"} {
		for _, name := range []string{"lead", "pip"} {
			t.Run(action+"/"+name, func(t *testing.T) {
				h := newManageHarness(t, 100)
				h.open(t, manageFixture())
				if action == "create" {
					h.button(t, "+ Add channel…")
					typeManage(h.m, "docs")
				} else {
					h.row(t, "#parser")
				}
				if !slices.Contains(h.m.manageRows(), name) {
					if name == "lead" {
						t.Fatal("enrolled reader absent")
					}
					return
				}
				h.row(t, name)
				if action == "create" {
					h.button(t, "Review…")
				} else {
					h.button(t, "Restore…")
				}
				if h.m.overlay.manage.page != manageConfirm {
					if name == "lead" {
						t.Fatal("enrolled reader cannot be selected")
					}
					return
				}
				t.Logf("selected %s; confirmation: %s", name, strings.Join(h.m.overlay.manage.run.lines, " "))
				if name == "pip" && !strings.Contains(strings.ToLower(strings.Join(h.m.overlay.manage.run.lines, " ")), "enroll") {
					t.Error("promised access for unenrolled box without an enrollment step or explanation")
				}
			})
		}
	}
}
