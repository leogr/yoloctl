package chatstream

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestChannelLookupUsesOneExactRecordFromCompletedBatch(t *testing.T) {
	d, events, requests := channelDriverFixture(t)
	r := HistoryRequest{ID: "lookup", Channel: "#build", Lookup: "target"}
	d.requestHistory(r, false)
	if err := d.advance(); err != nil {
		t.Fatal(err)
	}
	if len(*requests) != 1 {
		t.Fatalf("wire requests: %+v", *requests)
	}
	wire := (*requests)[0]
	if wire.Op != "history" || wire.Channel != r.Channel || wire.Direction != "AROUND" || wire.Reference != "msgid=target" || wire.Limit != 1 {
		t.Fatalf("lookup request: %+v", wire)
	}
	for _, record := range []record{
		{Command: "BATCH", Prefix: d.serverPrefix(), Params: []string{"+h1", "chathistory", "#build"}},
		{Command: "PRIVMSG", Prefix: "peer!peer-account@airc", Params: []string{"#build", "live"}, Tags: map[string]string{"msgid": "live"}},
		{Command: "PRIVMSG", Prefix: "peer!peer-account@airc", Params: []string{"#build", "one\nassembled\nmessage"}, Tags: map[string]string{
			"batch": "h1", "msgid": r.Lookup, "account": "peer-account", "time": "2026-11-10T15:04:05Z",
		}},
	} {
		if err := d.record(record); err != nil {
			t.Fatal(err)
		}
	}
	if len(*events) != 1 || (*events)[0].Kind != "message" || (*events)[0].Message.ID != "live" {
		t.Fatalf("lookup streamed or swallowed a record before batch close: %+v", *events)
	}
	if err := d.record(record{Command: "BATCH", Prefix: d.serverPrefix(), Params: []string{"-h1"}}); err != nil {
		t.Fatal(err)
	}
	if len(*events) != 2 {
		t.Fatalf("batch did not complete exactly once: %+v", *events)
	}
	result := (*events)[1]
	msg := result.Message
	if result.Kind != "history-lookup" || result.ID != r.ID || result.Channel != r.Channel || result.Err != nil ||
		msg.ID != r.Lookup || msg.Channel != r.Channel || msg.Account != "peer-account" || msg.Time.IsZero() || msg.Text != "one\nassembled\nmessage" {
		t.Fatalf("lookup result: %+v", result)
	}
}

func TestChannelLookupDistinguishesMissAndFailure(t *testing.T) {
	for _, test := range []struct {
		name, code, wrong, failure string
	}{
		{name: "empty batch"},
		{name: "retention miss", code: "HISTORY_LOST"},
		{name: "refused", code: "INVALID_PARAMS", failure: "refused"},
		{name: "wrong ID", wrong: "other", failure: "different message ID"},
		{name: "lost connection", failure: "connection ended"},
		{name: "deadline", failure: "timed out"},
	} {
		t.Run(test.name, func(t *testing.T) {
			d, events, _ := channelDriverFixture(t)
			d.requestHistory(HistoryRequest{ID: "lookup", Channel: "#build", Lookup: "target"}, false)
			if err := d.advance(); err != nil {
				t.Fatal(err)
			}
			feed := func(r record) {
				t.Helper()
				if err := d.record(r); err != nil {
					t.Fatal(err)
				}
			}
			switch {
			case test.code != "":
				feed(record{Command: "FAIL", Prefix: d.serverPrefix(), Params: []string{"CHATHISTORY", test.code, "#build", "detail"}})
			case test.name == "lost connection":
				d.endPending(errors.New("connection ended"))
			case test.name == "deadline":
				d.historyGap(errors.New("history response timed out"))
			default:
				feed(record{Command: "BATCH", Prefix: d.serverPrefix(), Params: []string{"+h1", "chathistory", "#build"}})
				if test.wrong != "" {
					feed(record{Command: "PRIVMSG", Prefix: "peer!peer-account@airc", Params: []string{"#build", "wrong"}, Tags: map[string]string{"batch": "h1", "msgid": test.wrong}})
				}
				feed(record{Command: "BATCH", Prefix: d.serverPrefix(), Params: []string{"-h1"}})
			}
			if slices.ContainsFunc(*events, func(e Event) bool { return e.Kind == "message" || e.Kind == "history-page" }) {
				t.Fatalf("lookup entered the transcript/page stream: %+v", *events)
			}
			i := slices.IndexFunc(*events, func(e Event) bool { return e.Kind == "history-lookup" })
			if i < 0 {
				t.Fatalf("no lookup completion: %+v", *events)
			}
			result := (*events)[i]
			if result.ID != "lookup" || result.Channel != "#build" || result.Message.ID != "" ||
				(test.failure == "") != (result.Err == nil) ||
				(result.Err != nil && !strings.Contains(result.Err.Error(), test.failure)) {
				t.Fatalf("unexpected disposition: %+v", result)
			}
		})
	}
}

func TestPreviewLookupKeepsExactWireReadBelowExplicitHistory(t *testing.T) {
	d, _, _ := channelDriverFixture(t)
	preview := HistoryRequest{ID: "preview", Channel: "#build", Lookup: "target", Preview: true}
	explicit := HistoryRequest{ID: "page", Channel: "#build", Before: "edge"}
	d.requestHistory(preview, false)
	d.requestHistory(explicit, false)
	if len(d.queue) != 2 || d.queue[0].ID != explicit.ID || d.queue[1].ID != preview.ID {
		t.Fatalf("the preview blocked the explicit page: %+v", d.queue)
	}
	if r := d.queue[1].wireRequest(); r.Op != "history" || r.Direction != "AROUND" ||
		r.Reference != "msgid=target" || r.Limit != 1 {
		t.Fatalf("preview used something other than one exact read: %+v", r)
	}
	d.history, d.queue = d.queue[1], nil
	d.requestHistory(explicit, false)
	if len(d.queue) != 1 || d.queue[0].ID != explicit.ID {
		t.Fatalf("the in-flight preview refused the explicit page: %+v", d.queue)
	}
}

func TestPreviewLookupDrainsWhenItsChannelIsLeft(t *testing.T) {
	d, events, _ := channelDriverFixture(t)
	d.requestHistory(HistoryRequest{ID: "preview", Channel: "#build", Lookup: "target", Preview: true}, false)
	if err := d.advance(); err != nil {
		t.Fatal(err)
	}
	d.cancelChannelHistory("#build")
	for _, record := range []record{
		{Command: "BATCH", Prefix: d.serverPrefix(), Params: []string{"+preview", "chathistory", "#build"}},
		{Command: "PRIVMSG", Prefix: "peer!peer@airc", Params: []string{"#build", "retained"}, Tags: map[string]string{"batch": "preview", "msgid": "target", "account": "peer"}},
		{Command: "BATCH", Prefix: d.serverPrefix(), Params: []string{"-preview"}},
	} {
		if err := d.record(record); err != nil {
			t.Fatal(err)
		}
	}
	var rejected int
	for _, event := range *events {
		if event.Kind == "history-lookup" && event.ID == "preview" && event.Err != nil && event.Message.ID == "" {
			rejected++
		}
		if event.Kind == "gap" || event.Kind == "message" {
			t.Fatalf("leaving a preview leaked a record or quarantined history: %+v", event)
		}
	}
	if rejected != 1 || d.history != nil || d.historyLost {
		t.Fatalf("preview was not drained: %+v", *events)
	}
}
