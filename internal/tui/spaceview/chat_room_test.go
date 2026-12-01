package spaceview

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/spacetelemetry"
)

func TestManagedChatRoomPopupShowsBackendAndConnections(t *testing.T) {
	for _, tc := range []struct {
		name       string
		service    bool
		wantServer string
	}{
		{name: "VM service", service: true, wantServer: "VM service"},
		{name: "server box", wantServer: "room"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, width := range []int{80, 132} {
				inv := fixtureInventory()
				room := &inv.Rooms[0]
				room.VMService = tc.service
				room.Members = []string{"api-refactor"}
				room.Local, room.External = 2, 1
				if tc.service {
					inv.Boxes = slices.DeleteFunc(inv.Boxes, func(box spacetelemetry.Box) bool {
						return box.Name == room.Server
					})
				}
				m := fixtureModelOf(t, width, 40, inv, fixtureSample)
				m.View()
				x, y := findTarget(t, m, target{tRoom, room.Server})
				click(m, x, y, tea.MouseLeft)
				if m.popup == nil || m.popup.kind != "chat room" {
					t.Fatalf("%d columns: room click opened %+v", width, m.popup)
				}
				screen := m.last.c.plain()
				serverShown, memberShown := false, false
				for _, row := range strings.Split(screen, "\n") {
					if strings.Contains(row, "Server") && strings.Contains(row, tc.wantServer) {
						serverShown = true
					}
					if strings.Contains(row, "Connected") && strings.Contains(row, "api-refactor") {
						memberShown = true
					}
				}
				if !serverShown {
					t.Errorf("%d columns: missing server %q in room popup", width, tc.wantServer)
				}
				if !memberShown {
					t.Errorf("%d columns: missing the connected box in room popup", width)
				}
				text := strings.Join(strings.Fields(screen), " ")
				for _, want := range []string{"Listening Unix sockets", "Human 2 connections", "Other clients 1 connection", "verified per-account status"} {
					if !strings.Contains(text, want) {
						t.Errorf("%d columns: missing %q in room popup", width, want)
					}
				}
				for _, wrong := range []string{"not reachable from other boxes", "inside the server box", "established TCP connections"} {
					if strings.Contains(text, wrong) {
						t.Errorf("%d columns: unexpected %q in room popup", width, wrong)
					}
				}
			}
		})
	}
}
