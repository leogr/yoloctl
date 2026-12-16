package chatstream

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/chatpublish"
)

func aircLists(t *testing.T, program, feature string) bool {
	t.Helper()
	probe, err := exec.Command(program, "features").Output()
	if err != nil {
		t.Fatalf("%s features: %v", program, err)
	}
	return strings.Contains(string(probe), `"`+feature+`"`)
}

// pairLists reports whether the fixture's client and server both list a
// feature; a test of what the server sends needs both.
func pairLists(t *testing.T, bin, feature string) bool {
	t.Helper()
	for _, name := range []string{"airc", "aircd"} {
		if !aircLists(t, filepath.Join(bin, name), feature) {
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
	launcher := clientLauncher(t)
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
		argv := ClientArgv(launcher, filepath.Join(f.bin, "airc"), filepath.Join(f.dir, "human.toml"), human.Nick, false, true)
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

// The private control socket posts to all active channels or to the channels
// of an offline account. The same records reach the live view and cold history.
// Skipped on a pair without the feature (v0.3.0 and older).
func TestRealAIRCLocalSystemRecordsCarryTheirOrigin(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the client launcher's inherited /proc/self/fd descriptor is Linux-only")
	}
	launcher := clientLauncher(t)
	f := newRealChannelFixture(t)
	if !pairLists(t, f.bin, SystemLocalFeature) {
		t.Skip("this AIRC client or server has no " + SystemLocalFeature)
	}
	// The offline peer belongs to #space only. #build stays active for the
	// human, so the two target forms must acknowledge different channels.
	f.serverConfig(2, []string{f.humanAccount}, nil)
	control := f.control()
	if _, err := control.Call(t.Context(), "reload"); err != nil {
		t.Fatal(err)
	}
	human, err := headerHuman(f.header)
	if err != nil {
		t.Fatal(err)
	}
	header := f.header
	header.SystemLocal = true
	argv := ClientArgv(launcher, filepath.Join(f.bin, "airc"), filepath.Join(f.dir, "human.toml"), human.Nick, false, true)
	clientRouted := aircLists(t, filepath.Join(f.bin, "airc"), systemSingleDeliveryFeature)
	serverRouted := aircLists(t, filepath.Join(f.bin, "aircd"), systemSingleDeliveryFeature)
	routed := clientRouted && serverRouted
	view := func(output *bytes.Buffer, collect func(Event)) *channelStream {
		h := f.streamWithOutput(header, exec.Command(argv[0], argv[1:]...), nil, output)
		waitHistory := func(channel string) {
			h.next(t, "initial history in "+channel, func(e Event) bool {
				if collect != nil {
					collect(e)
				}
				return e.Channel == channel && e.Kind == "history-latest" && e.Err == nil
			})
		}
		waitHistory("#space")
		if e := h.act(t, "join", "#build", nil); e.State != "confirmed" {
			t.Fatalf("join: %+v", e)
		}
		waitHistory("#build")
		return h
	}
	raw, err := os.ReadFile("testdata/activity-posts.json")
	if err != nil {
		t.Fatal(err)
	}
	var posts map[string]chatpublish.SystemPost
	if err := json.Unmarshal(raw, &posts); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		target   chatpublish.SystemTarget
		channels []string
	}{
		{"all", chatpublish.SystemTarget{All: true}, []string{"#build", "#space"}},
		{"offline account", chatpublish.SystemTarget{Accounts: []string{f.peerAccount}}, []string{"#space"}},
	} {
		var output bytes.Buffer
		live := view(&output, nil)
		post, ok := posts[tc.name]
		if !ok {
			t.Fatalf("no Activity fixture for %s", tc.name)
		}
		post.To = tc.target
		data, err := json.Marshal(post.Data)
		if err != nil {
			t.Fatal(err)
		}
		receipt, err := chatpublish.SystemPublish(t.Context(), control, post)
		if err != nil || len(receipt.Records) != len(tc.channels) {
			t.Fatalf("%s: receipt %+v, error %v", tc.name, receipt, err)
		}
		ids := make(map[string]string, len(receipt.Records))
		for _, record := range receipt.Records {
			ids[record.Channel] = record.MsgID
		}
		for _, channel := range tc.channels {
			if ids[channel] == "" {
				t.Fatalf("%s: no receipt for %s: %+v", tc.name, channel, receipt)
			}
		}
		if len(ids) == 2 && (ids["#build"] == ids["#space"]) != serverRouted {
			t.Fatalf("shared receipt ID inconsistent with server feature: %+v", receipt)
		}
		collect := func(messages map[string]Message, e Event) {
			m := e.Message
			if e.Kind != "message" || m.System == nil || m.Text != post.Text {
				return
			}
			s := m.System
			if _, duplicate := messages[e.Channel]; duplicate || m.Channel != e.Channel ||
				m.ID != ids[e.Channel] || !m.Time.Equal(receipt.Time) ||
				s.Origin != "local" || s.Publisher != ActivitySource || s.Kind != ActivityKind || s.Severity != "error" ||
				string(s.Data) != string(data) {
				t.Fatalf("unexpected projection %+v, system %+v", m, s)
			}
			messages[e.Channel] = m
		}
		wantLive := tc.channels
		if serverRouted && !clientRouted {
			wantLive = wantLive[:1]
		}
		messages := make(map[string]Message)
		live.next(t, "all live projections", func(e Event) bool {
			collect(messages, e)
			return len(messages) == len(wantLive)
		})
		for _, name := range wantLive {
			if m := messages[name]; m.ID == "" || m.Replay {
				t.Fatalf("live %s: %+v", name, m)
			}
		}
		// The message echo is ordered behind the post. Reading to it lets
		// the JSONL capture expose any additional SYSTEM frames.
		if e := live.deliver(t, "#space", "check live frames"); e.State != "confirmed" {
			t.Fatalf("barrier: %+v", e)
		}
		live.close()
		ready, records := readSystemFixtureOutput(t, &output, post.Text)
		if ready.SystemChannels != routed || !ready.SystemMessages {
			t.Fatalf("ready: %+v", ready)
		}
		wantFrames := len(wantLive)
		if routed {
			wantFrames = 1
		}
		if len(records) != wantFrames {
			t.Fatalf("wire SYSTEM frames %d, want %d", len(records), wantFrames)
		}
		if routed {
			var channels []string
			if err := json.Unmarshal(records[0].Channels, &channels); err != nil || !slices.Equal(channels, wantLive) {
				t.Fatalf("routed destinations %s, want %v", records[0].Channels, wantLive)
			}
		}
		coldMessages := make(map[string]Message)
		output.Reset()
		cold := view(&output, func(e Event) { collect(coldMessages, e) })
		if len(coldMessages) != len(tc.channels) {
			t.Fatalf("cold history: %+v", coldMessages)
		}
		for _, name := range tc.channels {
			if m := coldMessages[name]; m.ID == "" || !m.Replay {
				t.Fatalf("cold history %s: %+v", name, m)
			}
		}
		cold.close()
	}
}

func readSystemFixtureOutput(t *testing.T, output *bytes.Buffer, matchText string) (envelope, []record) {
	t.Helper()
	var ready envelope
	var events []record
	decoder := json.NewDecoder(output)
	for {
		var frame envelope
		if err := decoder.Decode(&frame); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if frame.Event == "ready" {
			ready = frame
		}
		if len(frame.Result) == 0 {
			continue
		}
		var page struct{ Events []record }
		if err := json.Unmarshal(frame.Result, &page); err != nil {
			t.Fatal(err)
		}
		for _, event := range page.Events {
			if event.Event == "system" && event.Batch == "" && event.Text == matchText {
				events = append(events, event)
			}
		}
	}
	return ready, events
}

func TestRealAIRCActivityTargetsLiveJoinedAccount(t *testing.T) {
	f := newRealChannelFixture(t)
	if !pairLists(t, f.bin, SystemLocalFeature) ||
		!aircLists(t, filepath.Join(f.bin, "aircd"), chatpublish.SystemLocalJoinedAccountFeature) {
		t.Skip("requires AIRC local SYSTEM publishing with joined-account targeting")
	}
	header := f.header
	header.SystemLocal = true
	openView := func(output io.Writer, collect func(Event)) *channelStream {
		t.Helper()
		cmd := exec.Command(filepath.Join(f.bin, "airc"), "--config", filepath.Join(f.dir, "human.toml"), "--jsonl", "2", "--system-messages")
		view := f.streamWithOutput(header, cmd, nil, output)
		waitHistory := func(channel string) {
			t.Helper()
			view.next(t, "initial history in "+channel, func(e Event) bool {
				collect(e)
				return e.Channel == channel && e.Kind == "history-latest" && e.Err == nil
			})
		}
		waitHistory("#space")
		if e := view.act(t, "join", "#build", nil); e.State != "confirmed" {
			t.Fatalf("join #build: %+v", e)
		}
		waitHistory("#build")
		return view
	}

	var output bytes.Buffer
	live := openView(&output, func(Event) {})
	// Both channels are readable by the target, but it joins only #space.
	target := f.peer("#space")
	post := chatpublish.SystemPost{
		Kind: ActivityKind, Severity: "error", Text: "box exec opus failed (exit 2)",
		Data: map[string]any{"exit": 2, "method": "box.exec", "operation": "AAAAJJJJBBBBIIIIEEEE", "outcome": "failed", "target": "opus"},
		To:   chatpublish.SystemTarget{JoinedAccount: f.peerAccount},
	}
	control := f.control()
	receipt, err := chatpublish.SystemPublish(t.Context(), control, post)
	if err != nil || len(receipt.Records) != 1 || receipt.Records[0].Channel != "#space" {
		t.Fatalf("joined-account receipt = %+v, %v", receipt, err)
	}
	wantData, err := json.Marshal(post.Data)
	if err != nil {
		t.Fatal(err)
	}
	checkMessage := func(e Event, replay bool) {
		t.Helper()
		m := e.Message
		if e.Channel != "#space" || m.Channel != e.Channel || m.ID != receipt.Records[0].MsgID ||
			m.Replay != replay || !m.Time.Equal(receipt.Time) || m.System == nil ||
			m.System.Origin != "local" || m.System.Publisher != ActivitySource || m.System.Kind != post.Kind ||
			m.System.Severity != post.Severity || !bytes.Equal(m.System.Data, wantData) {
			t.Fatalf("unexpected Activity event: %+v system=%+v", e, m.System)
		}
	}
	match := func(e Event) bool { return e.Kind == "message" && e.Message.Text == post.Text }
	checkMessage(live.next(t, "live Activity projection", match), false)

	target.send("PART #space")
	target.until(t, " PART #space")
	emptyPost := post
	emptyPost.Text = "box exec opus failed (exit 3)"
	emptyPost.Data = map[string]any{"exit": 3, "method": "box.exec", "operation": "BBBBIIIIEEEEAAAAJJJJ", "outcome": "failed", "target": "opus"}
	if receipt, err := chatpublish.SystemPublish(t.Context(), control, emptyPost); !errors.Is(err, chatpublish.ErrNoJoinedChannels) || len(receipt.Records) != 0 {
		t.Fatalf("receipt after final PART = %+v, %v", receipt, err)
	}
	if e := live.deliver(t, "#space", "check live frames"); e.State != "confirmed" {
		t.Fatalf("barrier: %+v", e)
	}
	live.close()
	_, records := readSystemFixtureOutput(t, bytes.NewBuffer(output.Bytes()), post.Text)
	if len(records) != 1 || string(records[0].Channels) != `["#space"]` {
		t.Fatalf("live wire frames: %+v", records)
	}
	_, records = readSystemFixtureOutput(t, &output, emptyPost.Text)
	if len(records) != 0 {
		t.Fatalf("live frames after final PART: %+v", records)
	}

	historyCount := 0
	cold := openView(nil, func(e Event) {
		if e.Kind == "message" && e.Message.Text == emptyPost.Text {
			t.Fatalf("stored Activity row after final PART: %+v", e)
		}
		if match(e) {
			checkMessage(e, true)
			historyCount++
		}
	})
	cold.close()
	if historyCount != 1 {
		t.Fatalf("cold history: got %d Activity rows, want 1", historyCount)
	}
}

func TestRealAIRCActivityMentionOnlyInJoinedChannel(t *testing.T) {
	f := newRealChannelFixture(t)
	if !pairLists(t, f.bin, SystemLocalFeature) || !pairLists(t, f.bin, systemSingleDeliveryFeature) {
		t.Skip("requires matched SYSTEM local publishing and routing")
	}
	f.serverConfig(2, []string{f.humanAccount}, nil)
	control := f.control()
	if _, err := control.Call(t.Context(), "reload"); err != nil {
		t.Fatal(err)
	}
	// The human connection uses the fixture requester's nickname and starts
	// with only #build joined. The offline peer's account routes to #space.
	f.write("operator.toml", fmt.Sprintf("unix = \"endpoint/irc.sock\"\naccount = %q\nnick = \"opus\"\ntoken_file = \"token\"\nchannels = [\"#build\"]\n", f.humanAccount))
	airc := func(args ...string) ([]byte, error) {
		return exec.CommandContext(t.Context(), filepath.Join(f.bin, "airc"),
			append([]string{"--state-dir", filepath.Join(f.dir, "named")}, args...)...).CombinedOutput()
	}
	must := func(args ...string) []byte {
		t.Helper()
		out, err := airc(args...)
		if err != nil {
			t.Fatalf("airc %v: %v %s", args, err, out)
		}
		return out
	}
	must("connect", "worker", "--config", filepath.Join(f.dir, "operator.toml"))
	defer must("disconnect", "worker")
	must("read", "worker")

	raw, err := os.ReadFile("testdata/activity-posts.json")
	if err != nil {
		t.Fatal(err)
	}
	var posts map[string]chatpublish.SystemPost
	if err := json.Unmarshal(raw, &posts); err != nil {
		t.Fatal(err)
	}
	activity := posts["offline account"]
	activity.To = chatpublish.SystemTarget{Accounts: []string{f.peerAccount}}
	publish := func(post chatpublish.SystemPost) {
		t.Helper()
		receipt, err := chatpublish.SystemPublish(t.Context(), control, post)
		if err != nil || len(receipt.Records) != 1 || receipt.Records[0].Channel != "#space" {
			t.Fatalf("publish = %+v, %v", receipt, err)
		}
	}
	waitQuiet := func() {
		t.Helper()
		out, err := airc("wait", "worker", "--wake", "mentions", "--timeout", "4")
		if err == nil || !bytes.Contains(out, []byte("wait timed out; no events consumed")) {
			t.Fatalf("expected quiet mentions wait: %v %s", err, out)
		}
	}

	publish(activity)
	waitQuiet()
	must("join", "worker", "#space")
	must("read", "worker") // the earlier failure is history
	publish(chatpublish.SystemPost{Kind: "yoloctl.quota", Severity: "info", Text: "Quota fixture 42% used", To: activity.To})
	waitQuiet()
	publish(activity)
	must("wait", "worker", "--wake", "mentions", "--timeout", "30")
	if out := must("read", "worker"); !bytes.Contains(out, []byte(activity.Text)) {
		t.Fatalf("wake did not have the live failure: %s", out)
	}
}

func TestRealAIRCRoutedSystemFollowsConfirmedMembership(t *testing.T) {
	launcher := clientLauncher(t)
	f := newRealChannelFixture(t)
	if !pairLists(t, f.bin, systemSingleDeliveryFeature) {
		t.Skip("this AIRC client or server has no " + systemSingleDeliveryFeature)
	}
	header := f.header
	header.SystemLocal = true
	argv := ClientArgv(launcher, filepath.Join(f.bin, "airc"), filepath.Join(f.dir, "human.toml"), header.Nick, false, true)
	var output bytes.Buffer
	h := f.streamWithOutput(header, exec.Command(argv[0], argv[1:]...), nil, &output)
	waitHistory := func(channel string) {
		h.next(t, "initial history in "+channel, func(e Event) bool {
			return e.Channel == channel && e.Kind == "history-latest" && e.Err == nil
		})
	}
	joinBuild := func() {
		if e := h.act(t, "join", "#build", nil); e.State != "confirmed" {
			t.Fatalf("join: %+v", e)
		}
		waitHistory("#build")
	}
	waitHistory("#space")
	control := f.control()
	post := func(text string) {
		t.Helper()
		if _, err := chatpublish.SystemPublish(t.Context(), control, chatpublish.SystemPost{
			Kind: "test.status", Severity: "info", Text: text, To: chatpublish.SystemTarget{All: true},
		}); err != nil {
			t.Fatal(err)
		}
		h.next(t, text, func(e Event) bool {
			return e.Kind == "message" && e.Channel == "#space" && e.Message.Text == text && !e.Message.Replay
		})
	}
	post("before join")
	joinBuild()
	if e := h.act(t, "part", "#build", nil); e.State != "confirmed" {
		t.Fatalf("part: %+v", e)
	}
	post("after part")
	joinBuild()
	f.serverConfig(2, []string{f.peerAccount}, []string{f.peerAccount})
	if _, err := control.Call(t.Context(), "reload"); err != nil {
		t.Fatal(err)
	}
	h.next(t, "kicked membership", func(e Event) bool {
		return e.Kind == "membership" && e.Channel == "#build" && e.State == "kicked"
	})
	post("after kick")
	h.close()
	for _, text := range []string{"before join", "after part", "after kick"} {
		ready, records := readSystemFixtureOutput(t, bytes.NewBuffer(output.Bytes()), text)
		if !ready.SystemChannels || len(records) != 1 || string(records[0].Channels) != `["#space"]` {
			t.Fatalf("%s: ready routing %v, frames %+v", text, ready.SystemChannels, records)
		}
	}
}

// A client opted in to SYSTEM records still exchanges ordinary chat with a
// server that has none (run with an older aircd beside the client): its
// ready frame reports system_messages false and nothing else changes.
func TestRealAIRCOptedInClientKeepsOrdinaryChat(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the client launcher's inherited /proc/self/fd descriptor is Linux-only")
	}
	launcher := clientLauncher(t)
	f := newRealChannelFixture(t)
	if probe, err := exec.Command(filepath.Join(f.bin, "airc"), "features").Output(); err != nil || !strings.Contains(string(probe), `"`+SystemFeature+`"`) {
		t.Skip("this AIRC client has no " + SystemFeature)
	}
	human, err := headerHuman(f.header)
	if err != nil {
		t.Fatal(err)
	}
	argv := ClientArgv(launcher, filepath.Join(f.bin, "airc"), filepath.Join(f.dir, "human.toml"), human.Nick, false, true)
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
	launcher := clientLauncher(t)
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
	argv := ClientArgv(launcher, filepath.Join(f.bin, "airc"), filepath.Join(f.dir, "human.toml"), human.Nick, false, false)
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
