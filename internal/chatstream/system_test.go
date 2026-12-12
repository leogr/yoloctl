package chatstream

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/managedchat"
)

// systemFrame is a typed AIRC `system` event as the JSONL v2 client writes
// it (AIRC src/client.rs Ring::message), decoded the way the drivers read it.
func systemFrame(t *testing.T, fields map[string]any) record {
	t.Helper()
	event := map[string]any{"event": "system", "version": 1, "kind": "yoloctl.activity", "severity": "info",
		"text": "box restart sol5 done", "channel": "#space", "publisher": "yoloctl", "origin": "local",
		"msgid": "sys-1", "time": "2026-12-02T17:00:00.000Z", "data": map[string]any{"operation": "op"}}
	for k, v := range fields {
		if v == nil {
			delete(event, k)
		} else {
			event[k] = v
		}
	}
	raw, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	var r record
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// Every field is checked against AIRC's own envelope (src/system.rs); any
// other value is a frame error.
func TestSystemRecordDecodeFollowsTheAIRCEnvelope(t *testing.T) {
	h := testHeader(t)
	h.SystemLocal = true
	deep := map[string]any{}
	for level, at := 1, deep; level < 8; level++ { // eight nested containers
		next := map[string]any{}
		at["n"], at = next, next
	}
	tooDeep := map[string]any{"n": deep}
	for _, tc := range []struct {
		name   string
		fields map[string]any
		ok     bool
	}{
		{"valid", nil, true},
		{"no data", map[string]any{"data": nil}, true},
		{"eight levels", map[string]any{"data": deep}, true},
		{"nine levels", map[string]any{"data": tooDeep}, false},
		{"data array", map[string]any{"data": []int{1}}, false},
		{"data null", map[string]any{"data": json.RawMessage("null")}, false},
		{"data too big", map[string]any{"data": map[string]string{"x": strings.Repeat("a", 1020)}}, false},
		{"version 2", map[string]any{"version": 2}, false},
		{"no version", map[string]any{"version": nil}, false},
		{"kind without dot", map[string]any{"kind": "activity"}, false},
		{"kind uppercase", map[string]any{"kind": "yoloctl.Activity"}, false},
		{"kind digit first", map[string]any{"kind": "yoloctl.1x"}, false},
		{"kind long", map[string]any{"kind": "a." + strings.Repeat("b", 63)}, false},
		{"kind hyphen", map[string]any{"kind": "box-op.re-start"}, true},
		{"severity", map[string]any{"severity": "fatal"}, false},
		{"warning", map[string]any{"severity": "warning"}, true},
		{"error", map[string]any{"severity": "error"}, true},
		{"blank text", map[string]any{"text": "  "}, false},
		{"text newline", map[string]any{"text": "a\nb"}, false},
		{"text separator", map[string]any{"text": "a b"}, false},
		{"text 300", map[string]any{"text": strings.Repeat("é", 150)}, true},
		{"text 301", map[string]any{"text": strings.Repeat("é", 150) + "x"}, false},
		{"channel", map[string]any{"channel": "space"}, false},
		{"no msgid", map[string]any{"msgid": nil}, false},
		{"msgid space", map[string]any{"msgid": "a b"}, false},
		{"no time", map[string]any{"time": nil}, false},
		{"bad time", map[string]any{"time": "yesterday"}, false},
		{"publisher uppercase", map[string]any{"publisher": "Yoloctl"}, false},
		{"publisher bracket", map[string]any{"publisher": "[ops]"}, false},
		{"publisher folded", map[string]any{"publisher": "{ops}"}, true},
		{"publisher digit first", map[string]any{"publisher": "1ops"}, false},
		{"no publisher", map[string]any{"publisher": nil}, false},
		{"account origin", map[string]any{"origin": "account"}, true},
		{"no origin", map[string]any{"origin": nil}, false},
		{"other origin", map[string]any{"origin": "host"}, false},
	} {
		m, err := systemMessage(systemFrame(t, tc.fields), h)
		if (err == nil) != tc.ok {
			t.Fatalf("%s: err %v", tc.name, err)
		}
		if tc.ok && (m.System == nil || m.Account != "" || m.Nick != "" || m.Channel != "#space" || m.ID != "sys-1") {
			t.Fatalf("%s: %+v", tc.name, m)
		}
	}
}

// Without the header's system_local (a v0.3.0 client) a record never has
// an origin, so none is the room server's own; with it the origin is
// required.
func TestSystemOriginIsReadOnlyWithTheHeaderFlag(t *testing.T) {
	h := testHeader(t)
	for _, origin := range []any{nil, "local", "host"} {
		m, err := systemMessage(systemFrame(t, map[string]any{"origin": origin}), h)
		if err != nil || m.System.Origin != "" {
			t.Fatalf("origin %v without the flag: %+v %v", origin, m.System, err)
		}
	}
	h.SystemLocal = true
	m, err := systemMessage(systemFrame(t, nil), h)
	if err != nil || m.System.Origin != "local" || m.System.Publisher != "yoloctl" || string(m.System.Data) != `{"operation":"op"}` {
		t.Fatalf("%+v %v", m.System, err)
	}
}

// A record follows a room message's path: live, or replay counted in its
// history page; nothing before the ready frame opted in.
func TestSystemRecordsInTheSingleChannelDriver(t *testing.T) {
	var events []Event
	d := &driver{header: testHeader(t), batches: map[string]*historyBatch{"h": {older: true}}, emit: func(e Event) { events = append(events, e) }}
	if err := d.record(systemFrame(t, nil)); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("a record without the opt-in: %v", err)
	}
	d.systemMessages = true
	if err := d.record(systemFrame(t, nil)); err != nil {
		t.Fatal(err)
	}
	if err := d.record(systemFrame(t, map[string]any{"msgid": "sys-0", "batch": "h"})); err != nil {
		t.Fatal(err)
	}
	if err := d.record(systemFrame(t, map[string]any{"channel": "#build"})); err != nil {
		t.Fatal(err)
	}
	if err := d.record(systemFrame(t, map[string]any{"version": 2})); err == nil {
		t.Fatal("a malformed record was not a frame error")
	}
	if len(events) != 2 || events[0].Message.Replay || events[0].Message.System == nil || !events[1].Message.Replay || !events[1].Message.Older || d.batches["h"].messages != 1 {
		t.Fatalf("%+v", events)
	}
}

func TestSystemRecordsInTheChannelDriver(t *testing.T) {
	d, events, requests := channelDriverFixture(t)
	if err := d.record(systemFrame(t, nil)); err == nil {
		t.Fatal("a record without the opt-in was accepted")
	}
	d.wire.systemMessages = true
	if err := d.record(systemFrame(t, map[string]any{"channel": "#build", "msgid": "live"})); err != nil {
		t.Fatal(err)
	}
	if err := d.record(systemFrame(t, map[string]any{"channel": "#elsewhere"})); err != nil {
		t.Fatal(err) // not a channel of this stream: dropped, as a room message is
	}
	d.requestHistory(HistoryRequest{ID: "older-build", Channel: "#build", Before: "anchor"}, false)
	if err := d.advance(); err != nil || len(*requests) != 1 {
		t.Fatal(err, *requests)
	}
	if err := d.record(record{Command: "BATCH", Prefix: d.serverPrefix(), Params: []string{"+h1", "chathistory", "#build"}}); err != nil {
		t.Fatal(err)
	}
	if err := d.record(systemFrame(t, map[string]any{"channel": "#space", "batch": "h1"})); err == nil {
		t.Fatal("a page's record escaped its channel")
	}
	if err := d.record(systemFrame(t, map[string]any{"channel": "#build", "batch": "h1", "msgid": "old"})); err != nil {
		t.Fatal(err)
	}
	if err := d.record(record{Command: "BATCH", Prefix: d.serverPrefix(), Params: []string{"-h1"}}); err != nil {
		t.Fatal(err)
	}
	var live, old *Message
	var page Event
	for i := range *events {
		e := &(*events)[i]
		switch {
		case e.Kind == "message" && e.Message.ID == "live":
			live = &e.Message
		case e.Kind == "message" && e.Message.ID == "old":
			old = &e.Message
		case e.Kind == "history-page":
			page = *e
		}
	}
	if live == nil || live.Channel != "#build" || live.Replay || old == nil || !old.Replay || !old.Older || page.Count != 1 || page.ID != "older-build" {
		t.Fatalf("%+v %+v %+v", live, old, page)
	}
}

func TestSystemRecordRouting(t *testing.T) {
	for _, tc := range []struct {
		name     string
		routed   bool
		batch    string
		channels any
		want     []string
	}{
		{name: "legacy scalar", want: []string{"#build"}},
		{name: "legacy singleton", channels: []string{"#build"}, want: []string{"#build"}},
		{name: "legacy rejects multiple", channels: []string{"#build", "#space"}},
		{name: "routed requires list", routed: true},
		{name: "null", routed: true, channels: json.RawMessage("null")},
		{name: "scalar", routed: true, channels: "#build"},
		{name: "empty", routed: true, channels: []string{}},
		{name: "duplicate", routed: true, channels: []string{"#build", "#build"}},
		{name: "unsorted", routed: true, channels: []string{"#build", "#space", "#elsewhere"}},
		{name: "invalid final element", routed: true, channels: []string{"#build", "#space", "bad"}},
		{name: "mismatched first", routed: true, channels: []string{"#space"}},
		{name: "routed live", routed: true, channels: []string{"#build", "#space"}, want: []string{"#build", "#space"}},
		{name: "routed replay", routed: true, batch: "h", channels: []string{"#build"}, want: []string{"#build"}},
		{name: "routed replay requires list", routed: true, batch: "h"},
		{name: "replay rejects multiple", routed: true, batch: "h", channels: []string{"#build", "#space"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, events, _ := channelDriverFixture(t)
			d.wire.systemMessages, d.wire.systemChannels = true, tc.routed
			d.batchOwner["h"] = "#build"
			batch := &historyBatch{older: true}
			d.channels["#build"].adapter.batches["h"] = batch
			r := systemFrame(t, map[string]any{"channel": "#build", "channels": tc.channels, "batch": tc.batch})
			err := d.record(r)
			if (err != nil) != (tc.want == nil) {
				t.Fatalf("route error %v, want channels %v", err, tc.want)
			}
			var got []string
			for _, e := range *events {
				if e.Kind != "message" || e.Message.Channel != e.Channel || e.Message.ID != "sys-1" ||
					e.Message.Replay != (tc.batch != "") || e.Message.Older != e.Message.Replay {
					t.Fatalf("unexpected projection %+v", e)
				}
				got = append(got, e.Channel)
			}
			if !slices.Equal(got, tc.want) || (batch.messages == 1) != (tc.batch != "" && tc.want != nil) {
				t.Fatalf("channels %v, want %v, history count %d", got, tc.want, batch.messages)
			}
		})
	}
}

func TestSystemRouteSkipsUnknownFirstNameAndSurvivesCatalogRefresh(t *testing.T) {
	d, events, _ := channelDriverFixture(t)
	d.wire.systemMessages, d.wire.systemChannels = true, true
	d.wire.header.SystemLocal = true
	next := normalizedHeader(d.catalog)
	next.Generation++
	next.Channels = append(next.Channels, managedchat.Channel{
		ID: managedchat.NewID(), Name: "#tools", Members: slices.Clone(next.Channels[0].Members),
	})
	if err := d.refreshCatalog(Catalog{Header: next}); err != nil {
		t.Fatal(err)
	}
	r := systemFrame(t, map[string]any{"channel": "#absent", "channels": []string{"#absent", "#space", "#tools"}})
	if err := d.record(r); err != nil {
		t.Fatal(err)
	}
	var messages []string
	for _, e := range *events {
		if e.Kind == "message" {
			if e.Message.System.Origin != "local" {
				t.Fatalf("lost live SystemLocal after refresh: %+v", e.Message.System)
			}
			messages = append(messages, e.Channel)
		}
	}
	if !slices.Equal(messages, []string{"#space", "#tools"}) || d.channels["#absent"] != nil {
		t.Fatalf("projection channels %q, adapters %+v", messages, d.channels)
	}

	var single []Event
	one := &driver{header: testHeader(t), systemChannels: true, emit: func(e Event) { single = append(single, e) }}
	if err := one.record(r); err == nil {
		t.Fatal("routing alone enabled SYSTEM records")
	}
	one.systemMessages = true
	if err := one.record(r); err != nil || len(single) != 1 || single[0].Message.Channel != "#space" {
		t.Fatalf("single channel projection %+v, error %v", single, err)
	}
}

func TestSystemRouteSurvivesEventBufferGap(t *testing.T) {
	d, events, _ := channelDriverFixture(t)
	d.wire.systemMessages, d.wire.systemChannels = true, true
	d.wire.cursor = 8
	d.wire.exchangeFn = func(request Request) (envelope, error) {
		if request.Op != "read" || request.After != 8 {
			t.Fatalf("read request %+v", request)
		}
		return envelope{OK: true, Result: json.RawMessage(`{
			"epoch":"epoch-one","gap":true,"next":12,"latest":14,"events":[{
				"cursor":12,"event":"system","version":1,"kind":"test.status","severity":"info",
				"text":"service ready","channel":"#build","channels":["#build","#space"],
				"publisher":"yoloctl","origin":"local","msgid":"after-gap","time":"2026-12-12T10:00:00Z"
			}]}`)}, nil
	}
	if err := d.readOne(); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range *events {
		if e.Kind == "message" && e.Message.ID == "after-gap" {
			got = append(got, e.Channel)
		}
	}
	if !slices.Equal(got, []string{"#build", "#space"}) || d.wire.cursor != 12 || d.latest != 14 ||
		d.channels["#build"].membership != "unknown" || d.channels["#space"].membership != "unknown" {
		t.Fatalf("projections %q, cursor %d, latest %d, channels %+v", got, d.wire.cursor, d.latest, d.channels)
	}
}

// The launcher adds the client's opt-in only when asked, and refuses any
// other opt-in argument.
func TestClientLauncherAddsTheSystemOptInOnlyWhenAsked(t *testing.T) {
	program := clientLauncher(t)
	dir := t.TempDir()
	published := filepath.Join(dir, "client.toml")
	if err := os.WriteFile(published, []byte("account = \"mhuman\"\nnick = \"leogr\"\ntoken_file = \"token\"\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(dir, "airc")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	launch := func(argv []string) ([]string, error) {
		out, err := exec.Command(argv[0], argv[1:]...).Output()
		return strings.Fields(string(out)), err
	}
	for _, takeOver := range []bool{false, true} {
		plain := ClientArgv(program, fake, published, "leogr", takeOver, false)
		system := ClientArgv(program, fake, published, "leogr", takeOver, true)
		if !slices.Equal(system, append(slices.Clone(plain), SystemFeature)) {
			t.Fatalf("%q %q", plain, system)
		}
		got, err := launch(plain)
		if err != nil || slices.Contains(got, "--system-messages") || got[len(got)-1] != "2" {
			t.Fatalf("%q %v", got, err)
		}
		want := append(got[2:], "--system-messages")
		got, err = launch(system)
		if err != nil || len(got) < 2 || got[0] != "--config" ||
			!strings.HasPrefix(got[1], "/proc/self/fd/") || !slices.Equal(got[2:], want) {
			t.Fatalf("%q, want %q: %v", got, want, err)
		}
		other := slices.Clone(system)
		other[len(plain)] = "system-channels"
		if got, err := launch(other); err == nil {
			t.Fatalf("another opt-in started the client: %q", got)
		}
	}
}
