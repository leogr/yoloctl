package session

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/terminal"
)

// A view that expects a holder is admitted only by that holder.
func TestHolderAdmitsOnlyTheExpectedHolder(t *testing.T) {
	h, ln := fanoutHolder(t)
	id := "4242@2026-11-28T10:00:00.123456789Z"
	h.identity.Store(&id)
	bundle, err := controller.ExecutableIdentity()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		expect string
		admit  bool
	}{{"", true}, {id, true}, {"4242@2026-11-28T10:00:00Z", false}, {"9@2026-11-28T10:00:00.123456789Z", false}} {
		c, _ := pipeAttach(t, ln)
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		if f, err := readFrame(c); err != nil || f.Type != frameHello {
			t.Fatalf("hello: %v %v", f, err)
		}
		p, _ := json.Marshal(subscription{Passthrough: true, Bundle: bundle, Core: terminal.CoreIdentity(), Expect: tc.expect})
		if err := writeFrame(c, frameSubscribe, p); err != nil {
			t.Fatal(err)
		}
		f, err := readFrame(c)
		if err != nil {
			t.Fatal(err)
		}
		if tc.admit && f.Type != frameState || !tc.admit && (f.Type != frameError || string(f.Payload) != SessionChangedReason) {
			t.Fatalf("expect %q: frame %q %q", tc.expect, f.Type, f.Payload)
		}
	}
	// A holder whose marker is not written yet admits no expecting view.
	h.identity.Store(nil)
	c, _ := pipeAttach(t, ln)
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	_, _ = readFrame(c)
	p, _ := json.Marshal(subscription{Passthrough: true, Bundle: bundle, Core: terminal.CoreIdentity(), Expect: id})
	_ = writeFrame(c, frameSubscribe, p)
	if f, err := readFrame(c); err != nil || f.Type != frameError {
		t.Fatalf("no identity yet: %q %v", f.Type, err)
	}
}

// RelayExpect adds the expected holder to the frontend's first subscription
// and forwards every other frame byte for byte, in both directions.
func TestRelayExpectChangesOnlyTheSubscription(t *testing.T) {
	server, remote := net.Pipe()
	private, frontend := net.Pipe()
	defer func() { _ = server.Close(); _ = frontend.Close() }()
	_ = server.SetDeadline(time.Now().Add(3 * time.Second))
	_ = frontend.SetDeadline(time.Now().Add(3 * time.Second))
	const expect = "7@2026-11-28T10:00:00Z"
	done := make(chan error, 1)
	go func() { done <- RelayExpect(context.Background(), remote, private, nil, expect) }()

	sub := []byte(`{"passthrough":false,"bundle":"b","core":"c","browser":true}`)
	toHolder := []frame{{frameSubscribe, sub}, {frameData, []byte("typed\x00\r")}, {frameResize, []byte{0, 24, 0, 80}}, {frameSubscribe, []byte(`{"second":true}`)}}
	go func() {
		for _, f := range toHolder {
			_ = writeFrame(frontend, f.Type, f.Payload)
		}
	}()
	f, err := readFrame(server)
	if err != nil || f.Type != frameSubscribe {
		t.Fatalf("first frame: %v %v", f, err)
	}
	var got map[string]any
	if err := json.Unmarshal(f.Payload, &got); err != nil || got["expect"] != expect || got["bundle"] != "b" || got["core"] != "c" || got["browser"] != true || got["passthrough"] != false || len(got) != 5 {
		t.Fatalf("subscription: %s %v", f.Payload, err)
	}
	for _, want := range toHolder[1:] {
		f, err := readFrame(server)
		if err != nil || f.Type != want.Type || !bytes.Equal(f.Payload, want.Payload) {
			t.Fatalf("frame changed: got %q %q, want %q %q (%v)", f.Type, f.Payload, want.Type, want.Payload, err)
		}
	}
	// Holder to frontend is untouched too.
	for _, want := range []frame{{frameHello, []byte{protocolVersion}}, {frameData, []byte("screen")}} {
		go func() { _ = writeFrame(server, want.Type, want.Payload) }()
		f, err := readFrame(frontend)
		if err != nil || f.Type != want.Type || !bytes.Equal(f.Payload, want.Payload) {
			t.Fatalf("holder frame changed: %q %q %v", f.Type, f.Payload, err)
		}
	}
	_ = server.Close()
	<-done
}

// A frontend that already expects another holder is refused: nothing is
// forwarded after it.
func TestRelayExpectRefusesAnotherExpectedHolder(t *testing.T) {
	if _, err := expectSubscription([]byte(`{"expect":"1@x"}`), "2@y"); err == nil || err.Error() != SessionChangedReason {
		t.Fatalf("conflicting expect: %v", err)
	}
	if p, err := expectSubscription([]byte(`{"expect":"2@y","bundle":"b"}`), "2@y"); err != nil || !bytes.Contains(p, []byte(`"expect":"2@y"`)) {
		t.Fatalf("same expect: %s %v", p, err)
	}
	if _, err := expectSubscription([]byte(`not json`), "2@y"); err == nil {
		t.Fatal("a malformed subscription is not forwarded")
	}
}

// The holder's identity is the one its marker names when read back.
func TestHolderIdentityMatchesItsWrittenMarker(t *testing.T) {
	path := t.TempDir() + "/marker"
	m := Marker{StartedAt: time.Now(), HolderPID: 4242}
	if err := WriteMarker(path, m); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var read Marker // as ProbeVMMarker decodes it
	if err := yaml.Unmarshal(body, &read); err != nil {
		t.Fatal(err)
	}
	if read.Identity() != m.Identity() || m.Identity() == "" {
		t.Fatalf("identity %q, read back %q", m.Identity(), read.Identity())
	}
}
