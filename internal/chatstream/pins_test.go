package chatstream

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/managedchat"
)

func TestPinRelaySharesChannelAuthorizationAndBounds(t *testing.T) {
	valid := []string{
		`{"id":"read","op":"pins_list","channel":"#space","cursor":"*","limit":20}`,
		`{"id":"state","op":"pins_state","channel":"#space","msgids":["one","two"]}`,
		`{"id":"add","op":"pins_add","channel":"#space","msgid":"one"}`,
		`{"id":"remove","op":"pins_remove","channel":"#space","msgid":"two"}`,
	}
	for _, line := range valid {
		var out bytes.Buffer
		err := FilterChannels(strings.NewReader(line+"\n"), &out, func(name string) error {
			if name != "#space" {
				t.Fatalf("authorization for %q", name)
			}
			return nil
		}, false)
		if err != nil || out.Len() == 0 {
			t.Fatalf("authorized request %s: %v", line, err)
		}
		out.Reset()
		denied := errors.New("membership revoked")
		err = FilterChannels(strings.NewReader(line+"\n"), &out, func(string) error { return denied }, false)
		if !errors.Is(err, denied) || out.Len() != 0 {
			t.Fatalf("revoked channel request reached the peer: %s (%v)", out.String(), err)
		}
	}
	for _, line := range []string{
		`{"id":"bad","op":"pins_list","channel":"#space","limit":501}`,
		`{"id":"bad","op":"pins_state","channel":"#space","msgids":[]}`,
		`{"id":"bad","op":"pins_state","channel":"#space","msgids":[":one"]}`,
		`{"id":"bad","op":"pins_add","channel":"#space","msgid":"one","target":"#else"}`,
		`{"id":"bad","op":"pins_remove","channel":"#space","msgid":"one","msgids":["one"]}`,
	} {
		if _, err := DecodeRequest([]byte(line), "#space"); err == nil {
			t.Fatalf("admitted %s", line)
		}
	}
	name := "#" + strings.Repeat("x", 47)
	ids := make([]string, MaxPinStateIDs)
	for i := range ids {
		ids[i] = strings.Repeat("a", 36)
	}
	if !PinStateRequestFits(name, ids[:12]) || PinStateRequestFits(name, ids) {
		t.Fatal("STATE bounds differ from the IRC byte limit")
	}
}

func pinDriverFixture(t *testing.T) (*channelDriver, *[]Event, *[]Request) {
	t.Helper()
	d, events, requests := channelDriverFixture(t)
	d.wire.channelPins = true
	d.wire.exchangeFn = func(request Request) (envelope, error) {
		*requests = append(*requests, request)
		return envelope{OK: true, Result: json.RawMessage(`{"status":"queued","request":"0123456789abcdef0123456789abcdef"}`)}, nil
	}
	return d, events, requests
}

func readPinFixture(t *testing.T, d *channelDriver, lines ...string) {
	t.Helper()
	for _, line := range lines {
		var event record
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		if err := d.record(event); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPinReplyWaitsForCorrelatedWholeBatch(t *testing.T) {
	d, events, requests := pinDriverFixture(t)
	if err := d.action(Action{ID: "state-one", Kind: PinsState, Channel: "#space", Pins: &PinQuery{MsgIDs: []string{"one", "two"}}}); err != nil {
		t.Fatal(err)
	}
	if len(*events) != 0 || len(*requests) != 1 || (*requests)[0].Op != PinsState {
		t.Fatalf("queue reply acted as confirmation: %v %v", *events, *requests)
	}
	readPinFixture(t, d,
		`{"event":"pins","kind":"state_start","channel":"#build","revision":9,"request":"0123456789abcdef0123456789abcdef","batch":"wrong"}`,
		`{"event":"pins","kind":"state_start","channel":"#space","revision":4,"request":"0123456789abcdef0123456789abcdef","batch":"correct"}`,
		`{"event":"pins","kind":"state","channel":"#space","msgid":"one","state":"pinned","batch":"correct"}`,
		`{"event":"pins","kind":"end","batch":"wrong"}`,
		`{"event":"pins","kind":"state","channel":"#space","msgid":"two","state":"unavailable","batch":"correct"}`,
	)
	if len(*events) != 0 {
		t.Fatalf("partial pin state reached the view: %+v", *events)
	}
	readPinFixture(t, d, `{"event":"pins","kind":"end","batch":"correct"}`)
	if len(*events) != 1 {
		t.Fatalf("completed state: %+v", *events)
	}
	got := (*events)[0]
	if got.ID != "state-one" || got.Channel != "#space" || got.Pins.Revision != 4 ||
		len(got.Pins.States) != 2 || got.Pins.States[1] != (PinStatus{MsgID: "two", State: "unavailable"}) {
		t.Fatalf("state result missing context: %+v %+v", got, got.Pins)
	}
}

func TestPinGapRetiresBatchAndMutationIsUncertain(t *testing.T) {
	d, events, requests := pinDriverFixture(t)
	if err := d.action(Action{ID: "state", Kind: PinsState, Channel: "#space", Pins: &PinQuery{MsgIDs: []string{"one"}}}); err != nil {
		t.Fatal(err)
	}
	readPinFixture(t, d, `{"event":"pins","kind":"state_start","channel":"#space","revision":4,"request":"0123456789abcdef0123456789abcdef","batch":"old"}`)
	d.gap()
	before := len(*events)
	d.channels["#space"].membership = "joined"
	readPinFixture(t, d,
		`{"event":"pins","kind":"state","channel":"#space","msgid":"one","state":"pinned","batch":"old"}`,
		`{"event":"pins","kind":"end","batch":"old"}`,
	)
	if len(*events) != before {
		t.Fatal("retired pre-gap state appeared after membership recovered")
	}
	if err := d.action(Action{ID: "pin", Kind: PinsAdd, Channel: "#space", Pins: &PinQuery{MsgID: "one"}}); err != nil {
		t.Fatal(err)
	}
	d.endPending(errors.New("stream ended"))
	last := (*events)[len(*events)-1]
	if last.ID != "pin" || last.State != "uncertain" || len(*requests) != 2 {
		t.Fatalf("lost acknowledgment was replayed or classified as refusal: %+v", last)
	}
}

func TestRealAIRCPins(t *testing.T) {
	f := newRealChannelFixture(t)
	h := f.human()
	ready := h.next(t, "authenticated connection", func(e Event) bool { return e.Kind == "connection" && e.Connected })
	h.next(t, "initial #space history", func(e Event) bool { return e.Kind == "history-latest" && e.Channel == "#space" && e.Err == nil })
	if !ready.ChannelPins {
		probe, err := exec.Command(filepath.Join(f.bin, "airc"), "features").Output()
		if err != nil || bytes.Contains(probe, []byte(`"channel-pins"`)) {
			t.Fatalf("the supplied AIRC binaries did not negotiate channel-pins: %s (%v)", probe, err)
		}
		sent := h.deliver(t, "#space", "ordinary chat on the older binary")
		if sent.State != "confirmed" || sent.MessageID == "" {
			t.Fatalf("old-binary send: %+v", sent)
		}
		got := h.next(t, "old-binary echo", func(e Event) bool { return e.Kind == "message" && e.Message.ID == sent.MessageID })
		if got.Message.Pin != nil {
			t.Fatal("an older connection supplied a pin marker")
		}
		t.Log("older AIRC completes ordinary chat with no pins")
		return
	}
	if e := h.act(t, "join", "#build", nil); e.State != "confirmed" {
		t.Fatalf("join: %+v", e)
	}
	h.next(t, "initial #build history", func(e Event) bool { return e.Kind == "history-latest" && e.Channel == "#build" && e.Err == nil })
	classic := f.peer("#build")
	pinAct := func(id, kind, channel string, query PinQuery) Event {
		t.Helper()
		h.actions <- Action{ID: id, Kind: kind, Channel: channel, Pins: &query}
		return h.next(t, id, func(e Event) bool { return e.Kind == "pins" && e.ID == id })
	}
	var originals []string
	for i, body := range []string{"First release note", "Second release note"} {
		sent := h.deliver(t, "#build", body)
		if sent.State != "confirmed" || sent.MessageID == "" {
			t.Fatalf("send: %+v", sent)
		}
		h.next(t, "original publication", func(e Event) bool { return e.Kind == "message" && e.Message.ID == sent.MessageID })
		originals = append(originals, sent.MessageID)
		if e := pinAct(fmt.Sprintf("add-%d", i), PinsAdd, "#build", PinQuery{MsgID: sent.MessageID}); e.Err != nil || e.Pins.Kind != "ack" || e.Pins.MsgID != sent.MessageID {
			t.Fatalf("pin: %+v / %+v", e, e.Pins)
		}
	}
	classic.send("PING :pin-compat")
	if err := classic.conn.SetReadDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for {
		line, err := classic.read.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(line, " PINS ") || strings.Contains(line, "airc.dev/pin") {
			t.Fatalf("classic client observed pin traffic: %q", line)
		}
		if strings.Contains(line, " PONG ") && strings.Contains(line, "pin-compat") {
			break
		}
	}
	page := pinAct("page1", PinsList, "#build", PinQuery{Cursor: "*", Limit: 1})
	if page.Err != nil || page.Pins == nil || len(page.Pins.Items) != 1 || page.Pins.Items[0].MsgID != originals[1] || page.Pins.Items[0].Snippet != "Second release note" || page.Pins.Next == "" {
		t.Fatalf("first page: %+v / %+v", page, page.Pins)
	}
	next := pinAct("page2", PinsList, "#build", PinQuery{Cursor: page.Pins.Next, Limit: 1})
	if next.Err != nil || next.Pins == nil || len(next.Pins.Items) != 1 || next.Pins.Items[0].MsgID != originals[0] || next.Pins.Next != "" {
		t.Fatalf("second page: %+v / %+v", next, next.Pins)
	}
	h.older <- HistoryRequest{ID: "pin-around", Channel: "#build", Around: originals[0], Window: true}
	history := h.next(t, "replayed pin marks", func(e Event) bool { return e.Kind == "history-window" && e.ID == "pin-around" })
	if history.Err != nil || !slices.ContainsFunc(history.Messages, func(m Message) bool {
		return m.ID == originals[0] && m.Pin != nil && m.Pin.Pinned && m.Pin.Revision >= next.Pins.Revision
	}) {
		t.Fatalf("history pin snapshot missing: %+v", history)
	}
	denied := pinAct("member-pin", PinsAdd, "#space", PinQuery{MsgID: originals[0]})
	if denied.State != "refused" || denied.Code != "NOT_OPERATOR" {
		t.Fatalf("non-operator got: %+v", denied)
	}
	if e := pinAct("remove", PinsRemove, "#build", PinQuery{MsgID: originals[0]}); e.Err != nil || e.Pins.Status != "unpinned" {
		t.Fatalf("unpin: %+v / %+v", e, e.Pins)
	}
	state := pinAct("state", PinsState, "#build", PinQuery{MsgIDs: originals})
	want := []PinStatus{{MsgID: originals[0], State: "unpinned"}, {MsgID: originals[1], State: "pinned"}}
	if state.Err != nil || state.Pins == nil || !slices.Equal(state.Pins.States, want) {
		t.Fatalf("state %+v / %+v, want %+v", state, state.Pins, want)
	}
}

func TestRealAIRCReadablePinsWithoutJoin(t *testing.T) {
	f := newRealChannelFixture(t)
	private := fmt.Sprintf("\n[[channels]]\nname = \"#private\"\nmembers = [%q]\noperators = [%q]\n", f.peerAccount, f.peerAccount)
	reload := func(generation uint64, members []string) {
		t.Helper()
		f.serverConfig(generation, members, []string{f.peerAccount})
		conf, err := os.ReadFile(filepath.Join(f.dir, "server.toml"))
		if err != nil {
			t.Fatal(err)
		}
		f.write("server.toml", string(conf)+private)
		if _, err := f.control().Call(t.Context(), "reload"); err != nil {
			t.Fatal(err)
		}
	}
	reload(2, []string{f.humanAccount, f.peerAccount})
	// Model an older trusted catalog which still includes #private.
	f.header.Channels = append(f.header.Channels, managedchat.Channel{
		ID: managedchat.NewID(), Name: "#private", Members: slices.Clone(f.header.Channels[0].Members),
	})
	operator := f.peer("#build", "#private")
	operator.send("CAP REQ :message-tags server-time batch echo-message airc.dev/channel-pins")
	operator.until(t, " CAP opus ACK ")
	publish := func(channel, text string) string {
		t.Helper()
		operator.send("PRIVMSG " + channel + " :" + text)
		line := operator.until(t, " PRIVMSG "+channel+" "+text)
		tagline, _, _ := strings.Cut(line, " ")
		var msgid string
		for _, tag := range strings.Split(strings.TrimPrefix(tagline, "@"), ";") {
			if id, ok := strings.CutPrefix(tag, "msgid="); ok {
				msgid = id
				break
			}
		}
		if msgid == "" {
			t.Fatalf("no message ID in %q", line)
		}
		operator.send("PINS ADD " + channel + " " + msgid)
		operator.until(t, " PINS ACK "+channel+" ADD "+msgid+" ")
		return msgid
	}
	publish("#build", "Older readable pin")
	newest := publish("#build", "Unvisited readable pin")
	publish("#private", "Unreachable private pin")

	h := f.human()
	ready := h.next(t, "pin read negotiation", func(e Event) bool { return e.Kind == "connection" && e.Connected })
	if !ready.ChannelPinReads {
		t.Skip("AIRC fixture has the older joined-channel pin protocol")
	}
	assertUnjoined := true
	read := func(id, channel, cursor string) Event {
		t.Helper()
		query := PinQuery{Cursor: cursor, Limit: 1}
		h.actions <- Action{ID: id, Kind: PinsRead, Channel: channel, Pins: &query}
		return h.next(t, id, func(e Event) bool {
			if assertUnjoined && e.Kind == "membership" && e.State == "joined" && e.Channel != "#space" {
				t.Fatalf("a read joined another channel: %+v", e)
			}
			return e.Kind == "pins" && e.ID == id
		})
	}
	first := read("first", "#build", "*")
	if first.Err != nil || len(first.Pins.Items) != 1 || first.Pins.Items[0].MsgID != newest || first.Pins.Next == "" {
		t.Fatalf("unvisited channel page: %+v / %+v", first, first.Pins)
	}
	if refused := read("private", "#private", "*"); refused.Err == nil || refused.Code != PinAccessDenied ||
		len(refused.Pins.Items) != 0 || refused.Pins.Next != "" {
		t.Fatalf("denied channel exposed pin metadata: %+v / %+v", refused, refused.Pins)
	}
	assertUnjoined = false
	if e := h.act(t, "join", "#build", nil); e.State != "confirmed" {
		t.Fatalf("deliberate join: %+v", e)
	}
	h.next(t, "initial #build history", func(e Event) bool { return e.Kind == "history-latest" && e.Channel == "#build" })
	if e := h.act(t, "part", "#build", nil); e.State != "confirmed" {
		t.Fatalf("voluntary part: %+v", e)
	}
	if next := read("parted", "#build", first.Pins.Next); next.Err != nil || len(next.Pins.Items) != 1 {
		t.Fatalf("voluntary part lost read access: %+v / %+v", next, next.Pins)
	}

	reload(3, []string{f.peerAccount})
	if refused := read("revoked", "#build", first.Pins.Next); refused.Err == nil || refused.Code != PinAccessDenied ||
		len(refused.Pins.Items) != 0 || refused.Pins.Next != "" {
		t.Fatalf("revoked continuation exposed pin metadata: %+v / %+v", refused, refused.Pins)
	}
	if after := read("next", "#space", "*"); after.Err != nil || after.Pins.Kind != "list" {
		t.Fatalf("another channel failed on the same connection: %+v", after)
	}
}

func TestPinReadCompletesWhileChannelIsJoining(t *testing.T) {
	d, events, requests := pinDriverFixture(t)
	d.wire.channelPinReads = true
	d.channels["#build"].membership = "left"
	if err := d.action(Action{ID: "older-pins", Kind: PinsRead, Channel: "#build", Pins: &PinQuery{Cursor: "build-next", Limit: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := d.action(Action{ID: "visit", Kind: "join", Channel: "#build"}); err != nil {
		t.Fatal(err)
	}
	if d.channels["#build"].membership != "joining" || len(*requests) != 2 || (*requests)[1].Op != "join" {
		t.Fatalf("expected the JOIN to be queued after the read: %+v", *requests)
	}
	readPinFixture(t, d,
		`{"event":"pins","kind":"list_start","channel":"#build","revision":4,"request":"0123456789abcdef0123456789abcdef","batch":"build-page"}`,
		`{"event":"pins","kind":"item","channel":"#build","msgid":"older","sender":"human","time":"2026-12-04T12:00:00Z","snippet":"Earlier choice","batch":"build-page"}`,
		`{"event":"pins","kind":"end","batch":"build-page"}`,
	)
	if d.pins != nil || len(*events) != 2 {
		t.Fatalf("correlated page did not release its slot before self JOIN: pending=%v events=%+v", d.pins != nil, *events)
	}
	page := (*events)[1]
	if page.ID != "older-pins" || page.Channel != "#build" || page.State != "confirmed" || page.Err != nil ||
		page.Pins == nil || page.Pins.Kind != "list" || len(page.Pins.Items) != 1 || page.Pins.Items[0].MsgID != "older" {
		t.Fatalf("wrong page result while joining: %+v", page)
	}

	if err := d.record(selfRecord(d, "JOIN", "#build")); err != nil {
		t.Fatal(err)
	}
	if d.channels["#build"].membership != "joined" || d.control != nil {
		t.Fatal("self JOIN did not finish the visit")
	}
	if err := d.action(Action{ID: "next-channel", Kind: PinsRead, Channel: "#space", Pins: &PinQuery{Limit: 1}}); err != nil {
		t.Fatal(err)
	}
	if len(*requests) != 3 || (*requests)[2].Op != PinsRead || (*requests)[2].Channel != "#space" {
		t.Fatalf("next channel's read did not issue immediately: %+v", *requests)
	}
	readPinFixture(t, d,
		`{"event":"pins","kind":"list_start","channel":"#space","revision":1,"request":"0123456789abcdef0123456789abcdef","batch":"space-page"}`,
		`{"event":"pins","kind":"end","batch":"space-page"}`,
	)
	next := (*events)[len(*events)-1]
	if d.pins != nil || next.ID != "next-channel" || next.Channel != "#space" || next.State != "confirmed" {
		t.Fatalf("next channel's reply did not complete: %+v", next)
	}
}
