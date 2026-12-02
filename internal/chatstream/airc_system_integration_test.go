package chatstream

import (
	"bufio"
	"bytes"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// pairLists reports whether the fixture's client and server both list a
// feature; a test of what the server sends needs both.
func pairLists(t *testing.T, bin, feature string) bool {
	t.Helper()
	for _, name := range []string{"airc", "aircd"} {
		probe, err := exec.Command(filepath.Join(bin, name), "features").Output()
		if err != nil {
			t.Fatalf("%s features: %v", name, err)
		}
		if !strings.Contains(string(probe), `"`+feature+`"`) {
			return false
		}
	}
	return true
}

// grantSystemPublisher lets the fixture's peer account post SYSTEM records,
// through a generation-2 reload of the real server.
func grantSystemPublisher(t *testing.T, f *realChannelFixture) {
	t.Helper()
	members := []string{f.humanAccount, f.peerAccount}
	f.serverConfig(2, members, members)
	raw, err := os.ReadFile(filepath.Join(f.dir, "server.toml"))
	if err != nil {
		t.Fatal(err)
	}
	account := "name = " + strconv.Quote(f.peerAccount) + "\n"
	if bytes.Count(raw, []byte(account)) != 1 {
		t.Fatalf("the peer's account entry is not unique:\n%s", raw)
	}
	f.write("server.toml", strings.Replace(string(raw), account, account+"system_publish = [\"*\"]\n", 1))
	if _, err := f.control().Call(t.Context(), "reload"); err != nil {
		t.Fatalf("real AIRC refused the publisher grant: %v", err)
	}
}

// systemPublisher is a raw connection of the granted peer, opted in to
// post SYSTEM records; it joins no channel.
func systemPublisher(t *testing.T, f *realChannelFixture) *peer {
	t.Helper()
	conn, err := net.Dial("unix", filepath.Join(f.dir, "endpoint", "irc.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	p := &peer{conn: conn, read: bufio.NewReader(conn)}
	p.send("CAP REQ :message-tags server-time batch airc.dev/system-messages", "PASS "+f.peerAccount+":"+aircTestToken, "NICK opus", "USER opus 0 * :peer", "CAP END")
	p.until(t, " 001 ")
	return p
}

// With a pair that lists system-messages, a SYSTEM record of a granted
// account reaches a view that the production launcher opted in, live and on
// a fresh connection's first history page: a typed record with no sender.
// This header claims no system_local, so no origin is read and none is local.
func TestRealAIRCSystemRecordsLiveAndOnAColdPage(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the client launcher's inherited /proc/self/fd descriptor is Linux-only")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is unavailable")
	}
	f := newRealChannelFixture(t)
	if !pairLists(t, f.bin, SystemFeature) {
		t.Skip("this AIRC client or server has no " + SystemFeature)
	}
	grantSystemPublisher(t, f)
	human, err := headerHuman(f.header)
	if err != nil {
		t.Fatal(err)
	}
	view := func() *channelStream {
		argv := ClientArgv(python, filepath.Join(f.bin, "airc"), filepath.Join(f.dir, "human.toml"), human.Nick, false, true)
		return f.stream(f.header, exec.Command(argv[0], argv[1:]...))
	}
	system := func(e Event) bool {
		return e.Kind == "message" && e.Message.System != nil && e.Message.Text == "Build finished"
	}

	live := view()
	live.next(t, "initial #space history", func(e Event) bool { return e.Channel == "#space" && e.Kind == "history-latest" })
	p := systemPublisher(t, f)
	p.send("@+airc.dev/system-request=0123456789abcdef0123456789abcdef SYSTEM #space 1 test.status warning :Build finished")
	p.until(t, "SYSTEM ACK 1")
	m := live.next(t, "the live SYSTEM record", system).Message
	if m.Replay || m.Account != "" || m.Nick != "" || m.Channel != "#space" || m.System.Publisher != f.peerAccount ||
		m.System.Kind != "test.status" || m.System.Severity != "warning" || m.System.Origin != "" || m.ID == "" {
		t.Fatalf("live: %+v %+v", m, m.System)
	}
	live.close()

	// A fresh connection's first history page holds the same record.
	cold := view()
	old := cold.next(t, "the stored SYSTEM record", system).Message
	if !old.Replay || old.ID != m.ID || old.System.Publisher != f.peerAccount || !old.Time.Equal(m.Time) {
		t.Fatalf("history: %+v %+v", old, old.System)
	}
}

// With an AIRC pair that lists system-local, a record posted through the
// server's private control socket reaches the view with origin local and
// yoloctl's source as its publisher, and an account's record says account.
// Skipped on a pair without the feature (v0.3.0 and older).
func TestRealAIRCLocalSystemRecordsCarryTheirOrigin(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the client launcher's inherited /proc/self/fd descriptor is Linux-only")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is unavailable")
	}
	f := newRealChannelFixture(t)
	if !pairLists(t, f.bin, SystemLocalFeature) {
		t.Skip("this AIRC client or server has no " + SystemLocalFeature)
	}
	human, err := headerHuman(f.header)
	if err != nil {
		t.Fatal(err)
	}
	header := f.header
	header.SystemLocal = true
	argv := ClientArgv(python, filepath.Join(f.bin, "airc"), filepath.Join(f.dir, "human.toml"), human.Nick, false, true)
	h := f.stream(header, exec.Command(argv[0], argv[1:]...))
	h.next(t, "initial #space history", func(e Event) bool { return e.Channel == "#space" && e.Kind == "history-latest" })
	conn, err := net.Dial("unix", filepath.Join(f.dir, "control", "control.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	request := `{"op":"system_publish","version":1,"source":"` + ActivitySource + `","kind":"` + ActivityKind + `","severity":"error",` +
		`"text":"box start qa-1 failed","data":{"operation":"AAAABBBBCCCCDDDDEEEE","method":"box.start","target":"qa-1","outcome":"failed","exit":2},"to":{"all":true}}` + "\n"
	if _, err := conn.Write([]byte(request)); err != nil {
		t.Fatal(err)
	}
	reply, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.Contains(reply, `"ok":true`) {
		t.Fatalf("the local post was refused: %s %v", reply, err)
	}
	m := h.next(t, "the local record", func(e Event) bool { return e.Kind == "message" && e.Message.System != nil && e.Channel == "#space" }).Message
	s := m.System
	if s.Origin != "local" || s.Publisher != ActivitySource || s.Kind != ActivityKind || s.Severity != "error" || m.Text != "box start qa-1 failed" ||
		string(s.Data) != `{"exit":2,"method":"box.start","operation":"AAAABBBBCCCCDDDDEEEE","outcome":"failed","target":"qa-1"}` {
		t.Fatalf("%+v %+v %s", m, s, s.Data)
	}
}

// A client opted in to SYSTEM records still exchanges ordinary chat with a
// server that has none (run with an older aircd beside the client): its
// ready frame reports system_messages false and nothing else changes.
func TestRealAIRCOptedInClientKeepsOrdinaryChat(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the client launcher's inherited /proc/self/fd descriptor is Linux-only")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is unavailable")
	}
	f := newRealChannelFixture(t)
	if probe, err := exec.Command(filepath.Join(f.bin, "airc"), "features").Output(); err != nil || !strings.Contains(string(probe), `"`+SystemFeature+`"`) {
		t.Skip("this AIRC client has no " + SystemFeature)
	}
	human, err := headerHuman(f.header)
	if err != nil {
		t.Fatal(err)
	}
	argv := ClientArgv(python, filepath.Join(f.bin, "airc"), filepath.Join(f.dir, "human.toml"), human.Nick, false, true)
	h := f.stream(f.header, exec.Command(argv[0], argv[1:]...))
	h.next(t, "connection", func(e Event) bool { return e.Kind == "connection" && e.Connected })
	p := f.peer("#space")
	if e := h.deliver(t, "#space", "opted in"); e.State != "confirmed" {
		t.Fatalf("send: %+v", e)
	}
	p.until(t, "PRIVMSG #space opted in")
	p.send("PRIVMSG #space :plain reply")
	h.next(t, "the peer's message", func(e Event) bool {
		return e.Kind == "message" && e.Message.Text == "plain reply" && e.Message.System == nil
	})
}

// A stream the client did not opt in, which is what the guest runs for an
// older controller's request, never receives a SYSTEM record: neither one
// stored before it connects nor one posted live. The ordinary message after
// them reaches the reader, which ends on any SYSTEM frame before an opted-in
// ready, as an older controller's reader does.
func TestRealAIRCUnoptedStreamNeverReceivesSystemRecords(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the client launcher's inherited /proc/self/fd descriptor is Linux-only")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is unavailable")
	}
	f := newRealChannelFixture(t)
	if !pairLists(t, f.bin, SystemFeature) {
		t.Skip("this AIRC client or server has no " + SystemFeature)
	}
	grantSystemPublisher(t, f)
	p := systemPublisher(t, f)
	p.send("@+airc.dev/system-request=0123456789abcdef0123456789abcdef SYSTEM #space 1 test.status warning :Stored before")
	p.until(t, "SYSTEM ACK 1")
	human, err := headerHuman(f.header)
	if err != nil {
		t.Fatal(err)
	}
	argv := ClientArgv(python, filepath.Join(f.bin, "airc"), filepath.Join(f.dir, "human.toml"), human.Nick, false, false)
	h := f.stream(f.header, exec.Command(argv[0], argv[1:]...))
	until := func(what string, match func(Event) bool) Event {
		return h.next(t, what, func(e Event) bool {
			if e.Kind == "message" && e.Message.System != nil {
				t.Fatalf("an unopted stream received a SYSTEM record: %+v", e.Message)
			}
			return match(e)
		})
	}
	until("initial #space history", func(e Event) bool { return e.Channel == "#space" && e.Kind == "history-latest" })
	p.send("@+airc.dev/system-request=0123456789abcdef0123456789abcde0 SYSTEM #space 1 test.status info :Posted live")
	p.until(t, "SYSTEM ACK 1")
	p.send("JOIN #space")
	p.until(t, " 366 opus #space ")
	p.send("PRIVMSG #space :after the records")
	m := until("the ordinary message after the records", func(e Event) bool {
		return e.Kind == "message" && e.Message.Text == "after the records"
	}).Message
	if m.System != nil || m.Account != f.peerAccount {
		t.Fatalf("%+v", m)
	}
}
