package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmwire"
)

const activityTestOperation = "AAAABBBBCCCCDDDDEEEE"

func activityRecord(change func(*chatstream.SystemRecord)) *chatstream.SystemRecord {
	s := &chatstream.SystemRecord{Kind: chatstream.ActivityKind, Severity: "error", Publisher: chatstream.ActivitySource, Origin: "local",
		Data: json.RawMessage(`{"operation":"` + activityTestOperation + `","method":"box.restart","target":"sol5","outcome":"failed","exit":1}`)}
	if change != nil {
		change(s)
	}
	return s
}

// Only the room server's own local record, under yoloctl's source name and
// kind, with strict version 1 data, is an Activity line.
func TestChatActivityTrustsOnlyTheRoomServersLocalRecords(t *testing.T) {
	data := func(raw string) func(*chatstream.SystemRecord) {
		return func(s *chatstream.SystemRecord) { s.Data = json.RawMessage(raw) }
	}
	a := chatActivity(activityRecord(nil), "box restart sol5 failed")
	if a == nil || a.Outcome != chatui.ActivityFailed || a.Operation != activityTestOperation || a.Sentence != "box restart sol5 failed" {
		t.Fatalf("%+v", a)
	}
	for outcome, want := range map[string]chatui.ActivityOutcome{"done": chatui.ActivityDone, "running": chatui.ActivityRunning, "interrupted": chatui.ActivityInterrupted} {
		raw := `{"operation":"` + activityTestOperation + `","method":"space.upgrade","outcome":"` + outcome + `"}`
		if a := chatActivity(activityRecord(data(raw)), "x"); a == nil || a.Outcome != want {
			t.Fatalf("%s: %+v", outcome, a)
		}
	}
	for name, change := range map[string]func(*chatstream.SystemRecord){
		"a granted account posting the same name and kind": func(s *chatstream.SystemRecord) { s.Origin = "account" },
		"a client that cannot report the origin":           func(s *chatstream.SystemRecord) { s.Origin = "" },
		"another local source":                             func(s *chatstream.SystemRecord) { s.Publisher = "other" },
		"another kind":                                     func(s *chatstream.SystemRecord) { s.Kind = "yoloctl.call" },
		"no data":                                          func(s *chatstream.SystemRecord) { s.Data = nil },
		"an unknown field":                                 data(`{"operation":"` + activityTestOperation + `","method":"box.restart","outcome":"done","extra":1}`),
		"a null field":                                     data(`{"operation":"` + activityTestOperation + `","method":"box.restart","outcome":"done","exit":null}`),
		"no operation":                                     data(`{"method":"box.restart","outcome":"done"}`),
		"a short operation ID":                             data(`{"operation":"op-1","method":"box.restart","outcome":"done"}`),
		"an operation ID with a space":                     data(`{"operation":"AAAABBBB CCCCDDDDEEEE","method":"box.restart","outcome":"done"}`),
		"no method":                                        data(`{"operation":"` + activityTestOperation + `","outcome":"done"}`),
		"a method without a dot":                           data(`{"operation":"` + activityTestOperation + `","method":"restart","outcome":"done"}`),
		"another outcome":                                  data(`{"operation":"` + activityTestOperation + `","method":"box.restart","outcome":"ok"}`),
		"an empty target":                                  data(`{"operation":"` + activityTestOperation + `","method":"box.restart","target":"","outcome":"done"}`),
		"a target with a space":                            data(`{"operation":"` + activityTestOperation + `","method":"box.restart","target":"a b","outcome":"done"}`),
		"a string exit":                                    data(`{"operation":"` + activityTestOperation + `","method":"box.restart","outcome":"failed","exit":"1"}`),
		"a number operation":                               data(`{"operation":7,"method":"box.restart","outcome":"done"}`),
	} {
		if a := chatActivity(activityRecord(change), "x"); a != nil {
			t.Fatalf("%s became an Activity line: %+v", name, a)
		}
	}
}

// A record that fails the trust check is a plain row with its severity; a
// SYSTEM record never has a sender.
func TestChatViewMapsSystemRecordsToEventRows(t *testing.T) {
	at := time.Date(2026, 12, 2, 17, 0, 0, 0, time.UTC)
	m := chatstream.Message{Channel: "#space", ID: "sys-1", Text: "box restart sol5 failed", Time: at, System: activityRecord(nil)}
	row := chatViewMessage(m, "#space", chatstream.Header{})
	if row.Activity == nil || row.System != nil || row.Account != "" || row.Nick != "" || row.ID != "sys-1" || !row.Time.Equal(at) {
		t.Fatalf("%+v", row)
	}
	for severity, want := range map[string]chatui.SystemSeverity{"info": chatui.SystemInfo, "warning": chatui.SystemWarning, "error": chatui.SystemError} {
		m.System = activityRecord(func(s *chatstream.SystemRecord) { s.Origin, s.Severity = "account", severity })
		row := chatViewMessage(m, "#space", chatstream.Header{})
		if row.Activity != nil || row.System == nil || row.System.Severity != want || row.Text != m.Text {
			t.Fatalf("%s: %+v", severity, row)
		}
	}
	m.System = nil
	if row := chatViewMessage(m, "#space", chatstream.Header{}); row.Activity != nil || row.System != nil {
		t.Fatalf("an ordinary message became an event row: %+v", row)
	}
}

// The VM chat service keeps a stream's opt-in only when the guest's init
// accepts it: an older init gets the request without the field, a failed
// query starts nothing, and a stream without the opt-in asks nothing.
func TestChatServiceStreamOptInFollowsTheGuest(t *testing.T) {
	prevAsk, prevRun := chatClientSystemMessagesFn, runChatClientFn
	t.Cleanup(func() { chatClientSystemMessagesFn, runChatClientFn = prevAsk, prevRun })
	const client = "/usr/local/bin/airc"
	const config = managedchat.HumanMount + "/client.toml"
	c := &managedChatConnection{Room: &managedchat.Room{DiskID: strings.Repeat("1", 32), ID: strings.Repeat("2", 32)},
		service: &vmwire.UnitProcess{Name: "yoloctl-chat-x.service", LaunchID: strings.Repeat("3", 32)}, space: "dev"}
	for _, test := range []struct {
		name       string
		system     bool
		takeOver   bool
		answer     bool
		queryErr   error
		asked, ran bool
		want       bool
	}{
		{name: "accepted", system: true, answer: true, asked: true, ran: true, want: true},
		{name: "take over", system: true, takeOver: true, answer: true, asked: true, ran: true, want: true},
		{name: "older init", system: true, asked: true, ran: true},
		{name: "failed query", system: true, queryErr: errors.New("connection reset"), asked: true},
		{name: "not opted in", ran: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			asked, ran := false, false
			chatClientSystemMessagesFn = func(_ context.Context, _ *container.Client, unit string) (bool, error) {
				asked = true
				if unit != c.service.Name {
					t.Fatalf("asked about %q", unit)
				}
				return test.answer, test.queryErr
			}
			runChatClientFn = func(_ context.Context, _ *container.Client, req vmwire.ChatClientRequest, _ *os.File, _, _ io.Writer) error {
				ran = true
				if req.Operation != vmwire.ChatClientStream || req.SystemMessages != test.want || req.LaunchID != c.service.LaunchID || req.Nick != "person" || req.TakeOver != test.takeOver {
					t.Fatalf("%+v", req)
				}
				return nil
			}
			err := c.runChatServiceClient(t.Context(), chatstream.ClientArgv(browserbridge.ChatClientLaunchCommand, client, config, "person", test.takeOver, test.system), nil, io.Discard, io.Discard)
			if asked != test.asked || ran != test.ran || (err != nil) != (test.queryErr != nil) {
				t.Fatalf("asked %v ran %v err %v", asked, ran, err)
			}
		})
	}
}

// The stream's argv with the opt-in asks the VM guest for SYSTEM records;
// without it the request carries no field, so an older guest's strict
// decoder accepts it. runChatServiceClient keeps the field only for a guest
// that answers the capability query. Nothing else is accepted.
func TestChatServiceTranslatesBothStreamForms(t *testing.T) {
	const client = "/usr/local/bin/airc"
	const config = managedchat.HumanMount + "/client.toml"
	for _, system := range []bool{false, true} {
		want := vmwire.ChatClientRequest{Operation: vmwire.ChatClientStream, Nick: "person", SystemMessages: system}
		got, err := chatServiceClientOperation(chatstream.ClientArgv(browserbridge.ChatClientLaunchCommand, client, config, "person", false, system))
		if err != nil || got != want {
			t.Fatalf("system=%v: %+v %v", system, got, err)
		}
		got.DiskID, got.RoomID, got.LaunchID = strings.Repeat("1", 32), strings.Repeat("2", 32), strings.Repeat("3", 32)
		raw, err := json.Marshal(got)
		if err != nil || strings.Contains(string(raw), "system_messages") != system {
			t.Fatalf("system=%v: %s %v", system, raw, err)
		}
	}
	other := chatstream.ClientArgv(browserbridge.ChatClientLaunchCommand, client, config, "person", false, true)
	other[5] = "--unconfined"
	if _, err := chatServiceClientOperation(other); err == nil {
		t.Fatal("another sixth argument was translated")
	}
}

// An export keeps the room's messages only, as before the stream read
// SYSTEM records.
func TestChatExportLeavesSystemRecordsOut(t *testing.T) {
	plan := chatExportPlan{space: "work", format: "text", exported: exportNow, targets: map[string]string{"#ux": "-"}}
	messages := []chatstream.Message{
		{Channel: "#ux", ID: "m1", Nick: "opus", Text: "hello", Time: exportNow.Add(-time.Minute)},
		{Channel: "#ux", ID: "s1", Text: "box restart sol5 failed", Time: exportNow, System: activityRecord(nil)},
	}
	var stdout, report bytes.Buffer
	if err := writeChatExport(plan, chatstream.ExportResult{Channel: "#ux", Messages: messages}, &stdout, &report); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout.String(), "sol5") || !strings.Contains(stdout.String(), "hello") || !strings.Contains(report.String(), "1 messages written") {
		t.Fatalf("%s\n%s", stdout.String(), report.String())
	}
}
