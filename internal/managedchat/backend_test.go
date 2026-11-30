package managedchat

import (
	"bytes"
	"strings"
	"testing"
)

func TestRoomServiceBackendKeepsLegacyEncodingAndRefusesImport(t *testing.T) {
	s, i := fixture(t)
	room := ensure(t, s, i)
	old, err := room.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(old, []byte("backend")) {
		t.Fatalf("legacy room gained a backend: %s", old)
	}
	if _, err := Parse(append([]byte(`{"backend":"firecracker-service",`), old[1:]...)); err == nil {
		t.Fatal("accepted a backend on schema 1")
	}
	room.Channels = room.ChannelCatalog()
	room.Schema = 2
	room.Backend = ServerBackendFirecracker
	data, err := room.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(data)
	if err != nil || got.Backend != ServerBackendFirecracker {
		t.Fatalf("service round trip: %+v %v", got, err)
	}
	for _, value := range []string{`"box"`, `""`, `null`} {
		invalid := bytes.Replace(data, []byte(`"firecracker-service"`), []byte(value), 1)
		if _, err := Parse(invalid); err == nil {
			t.Fatalf("accepted explicit unknown backend %s", value)
		}
	}
	if _, err := got.Reidentify(NewID()); err == nil || !strings.Contains(err.Error(), "VM service-backed") {
		t.Fatalf("service room import: %v", err)
	}
}
