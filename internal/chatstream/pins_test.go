package chatstream

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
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
