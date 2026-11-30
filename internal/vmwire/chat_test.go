package vmwire

import (
	"strings"
	"testing"
)

func TestChatServiceBindingRequiresTheFixedRoomUnit(t *testing.T) {
	disk, room := strings.Repeat("a", 32), strings.Repeat("b", 32)
	unit, err := ChatServiceUnit(disk, room)
	if err != nil || !ChatServiceUnitName(unit.Name) {
		t.Fatalf("fixed unit: %+v %v", unit, err)
	}
	gotDisk, gotRoom, err := ChatServiceBinding(unit)
	if err != nil || gotDisk != disk || gotRoom != room {
		t.Fatalf("binding: %q %q %v", gotDisk, gotRoom, err)
	}
	for _, edit := range []struct {
		name string
		unit func(*Unit)
	}{
		{"different room", func(u *Unit) { u.Name = ChatServiceUnitPrefix + disk + ".service" }},
		{"path", func(u *Unit) { u.Args[1] = "/mnt/disk" }},
		{"command", func(u *Unit) { u.Args[0] = "/bin/sh" }},
		{"environment", func(u *Unit) { u.Env = []string{"HOME=/root"} }},
		{"restart", func(u *Unit) { u.Restart = true }},
	} {
		t.Run(edit.name, func(t *testing.T) {
			candidate, err := ChatServiceUnit(disk, room)
			if err != nil {
				t.Fatal(err)
			}
			edit.unit(&candidate)
			if _, _, err := ChatServiceBinding(candidate); err == nil {
				t.Fatalf("accepted altered start: %+v", candidate)
			}
		})
	}
}
