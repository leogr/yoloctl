package managedchat

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
)

func TestEndpointReservationPrecedesRoom(t *testing.T) {
	s, inventory := fixture(t)
	if id, err := s.EndpointRoom(false); id != "" || err != nil {
		t.Fatal(id, err)
	}
	reservation := filepath.Join(s.Disk, layout.ChatEndpointReservation)
	if _, err := os.Lstat(reservation); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read prepared storage: %v", err)
	}
	reserved, err := s.EndpointRoom(true)
	if err != nil || layout.ValidateIdentity(reserved) != nil {
		t.Fatal(reserved, err)
	}
	if _, err := s.Load(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reservation created a room: %v", err)
	}
	if id, err := s.EndpointRoom(true); id != reserved || err != nil {
		t.Fatal(id, err)
	}
	if room := ensure(t, s, inventory); room.ID != reserved {
		t.Fatal("room does not serve the previously selected endpoint", room.ID)
	}
	if err := os.WriteFile(reservation, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if id, err := s.EndpointRoom(false); id != reserved || err != nil {
		t.Fatal("saved room lost authority", id, err)
	}
}

func TestEndpointReservationRefusesForeignDisk(t *testing.T) {
	s, inventory := fixture(t)
	raw := []byte(NewID() + "\n" + NewID() + "\n")
	if err := s.put(layout.ChatEndpointReservation, raw, os.Geteuid(), os.Getegid()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EndpointRoom(true); err == nil {
		t.Fatal("allocation replaced a foreign reservation")
	}
	if _, err := s.Ensure("", "person", inventory); err == nil {
		t.Fatal("room adopted a foreign reservation")
	}
}

func TestParticipantCreatesOnlyPublicEndpoint(t *testing.T) {
	root, room := t.TempDir(), NewID()
	if err := PreparePublicEndpoint(root, room, os.Geteuid(), os.Getegid()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "chat", room)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "chat-control")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("participant prepared control endpoint: %v", err)
	}
}
