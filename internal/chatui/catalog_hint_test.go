package chatui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/spacetelemetry"
)

func TestInventoryHintsOnlyNewGenerationsForTheCurrentRoom(t *testing.T) {
	m, _ := readyModel()
	var hints []CatalogHint
	m.opts.RefreshCatalogHint = func(h CatalogHint) tea.Cmd {
		return func() tea.Msg { hints = append(hints, h); return nil }
	}
	m.Update(CatalogMsg{RoomID: "room-id", Generation: 4, RuntimeUnobserved: true})
	inventory := func(rooms ...spacetelemetry.Room) {
		t.Helper()
		_, cmd := m.Update(inventoryFrame(&spacetelemetry.Inventory{Rooms: rooms}))
		runCmd(cmd)
	}
	room := spacetelemetry.Room{Managed: true, RoomID: "room-id", Generation: 5, Error: "managed presence is refreshing"}
	inventory(room) // The host hasn't identified this connection's link yet.
	m.Update(RefreshLinkMsg{Link: 7})
	inventory()
	inventory(spacetelemetry.Room{Managed: true, Generation: 5})
	inventory(spacetelemetry.Room{Managed: true, RoomID: "other-room", Generation: 5})
	inventory(spacetelemetry.Room{Managed: true, RoomID: "room-id", Generation: 4})
	inventory(spacetelemetry.Room{RoomID: "room-id", Generation: 5})
	_, cmd := m.Update(sampleFrame(nil))
	runCmd(cmd)
	if len(hints) != 0 {
		t.Fatalf("irrelevant telemetry triggered a read: %+v", hints)
	}
	inventory(room)
	if len(hints) != 1 || hints[0] != (CatalogHint{RoomID: "room-id", Link: 7, Generation: 5}) {
		t.Fatalf("the matching inventory did not hint at the new catalog: %+v", hints)
	}
	if m.catalogGeneration != 4 || !m.catalogUnobserved {
		t.Fatal("a hint changed the catalog or runtime evidence")
	}
	m.Update(ConnectionMsg{Connected: false})
	inventory(room)
	if len(hints) != 1 {
		t.Fatal("disconnected view started a read")
	}
	m.Update(RefreshLinkMsg{Link: 8})
	m.Update(ConnectionMsg{Connected: true})
	inventory(room)
	if len(hints) != 2 || hints[1].Link != 8 {
		t.Fatalf("the new link did not own its hint: %+v", hints)
	}
}
