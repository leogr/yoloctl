package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmwire"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

func readFixture(t *testing.T) ([]byte, chatArtifactReadRequest, *managedchat.Room) {
	t.Helper()
	p, img, room := chatImageFixture(t)
	return p, chatArtifactReadRequest{RoomID: img.RoomID, DiskID: img.DiskID, HumanID: img.HumanID, ChannelID: img.ChannelID,
		Channel: img.Channel, MessageID: "66eb4b77-cfbd-4b90-aec6-538014c4108d", Artifact: relayArtifact,
		Bytes: img.Bytes, SHA256: img.SHA256}, room
}

// localRelay runs what the controller would run in the chat runtime, here
// with a fake AIRC client: argv must be the fixed relay invocation.
func localRelay(t *testing.T, fakeAirc string, runs *int) func([]string, *os.File, io.Writer, io.Writer) error {
	return func(argv []string, in *os.File, out, notice io.Writer) error {
		*runs++
		if (len(argv) != 5 && (len(argv) != 6 || argv[5] != "--report-unavailable")) || argv[0] != browserbridge.RelayCommand ||
			argv[1] != managedchat.HumanMount+"/client.toml" || argv[2] != relayArtifact {
			t.Fatalf("unexpected relay argv %q", argv)
		}
		cmd := relayUnderTest(t, fakeAirc, "5.0").command(t.Context(), argv[1:])
		cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, notice
		return cmd.Run()
	}
}

func TestChatArtifactReadIsATypedHostOnlyReadOnlyRequest(t *testing.T) {
	_, input, _ := readFixture(t)
	request := controller.Request{ID: "0123456789abcdef0123456789abcdef", Method: "chat.artifact.read", Space: "work", Dash: -1, Payload: chatArtifactReadPayload(input)}
	if decoded, err := decodeChatArtifactReadRequest(request); err != nil || decoded != input {
		t.Fatal(decoded, err)
	}
	op := controllerOperations[request.Method]
	if op.Mutates || op.EffectGated || op.BoxAllowed || operatorChatMethod(request.Method) {
		t.Fatal("artifact read must be a host-only read", op)
	}
	for name, edit := range map[string]func(*controller.Request){
		"args":     func(r *controller.Request) { r.Args = []string{"x"} },
		"terminal": func(r *controller.Request) { r.Terminal = true },
		"payload":  func(r *controller.Request) { r.Payload = []byte(`{"artifact":"https://x"}`) },
		"size":     func(r *controller.Request) { r.Payload = []byte(strings.Repeat(" ", 3000)) },
	} {
		bad := request
		edit(&bad)
		if _, err := decodeChatArtifactReadRequest(bad); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestChatArtifactReadRunsTheRelayOnceAndVerifiesItsFrame(t *testing.T) {
	data, input, room := readFixture(t)
	runs := 0
	conn := &imageTestConnection{features: `"artifact-cli"`, run: localRelay(t, fakeDownload(string(data), ""), &runs)}
	got, err := executeChatArtifactRead(t.Context(), "work", input, room, conn, func() error { return nil })
	if err != nil || string(got) != string(data) || runs != 1 {
		t.Fatalf("read %d bytes, runs %d, err %v", len(got), runs, err)
	}
	// The relay's own failure reason reaches the caller.
	runs = 0
	conn.run = localRelay(t, fakeDownload("other", ""), &runs)
	if _, err := executeChatArtifactRead(t.Context(), "work", input, room, conn, func() error { return nil }); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("err %v", err)
	}
}

func TestChatArtifactReadRefusesBeforeRunningAnything(t *testing.T) {
	_, input, room := readFixture(t)
	runs := 0
	conn := &imageTestConnection{features: `"artifact-cli"`, run: func([]string, *os.File, io.Writer, io.Writer) error { runs++; return nil }}
	changed := *room
	changed.Human.ID = managedchat.NewID()
	if _, err := executeChatArtifactRead(t.Context(), "work", input, &changed, conn, func() error { return nil }); err == nil {
		t.Fatal("changed human accepted")
	}
	if _, err := executeChatArtifactRead(t.Context(), "work", input, room, conn, func() error { return io.ErrUnexpectedEOF }); err == nil {
		t.Fatal("failed authorization accepted")
	}
	conn.features = `"artifact-metadata"`
	if _, err := executeChatArtifactRead(t.Context(), "work", input, room, conn, func() error { return nil }); err == nil {
		t.Fatal("client without artifact-cli accepted")
	}
	if runs != 0 {
		t.Fatalf("relay ran %d times", runs)
	}
}

func TestChatArtifactReadRejectsMalformedFrames(t *testing.T) {
	data, input, room := readFixture(t)
	frame := func(n uint32, body []byte) []byte {
		b := make([]byte, 4, 4+len(body))
		binary.BigEndian.PutUint32(b, n)
		return append(b, body...)
	}
	evil := append([]byte(nil), data...)
	evil[0] ^= 1
	for name, raw := range map[string][]byte{
		"short":       data[:2],
		"wrong size":  frame(uint32(len(data))+1, data),
		"trailing":    append(frame(uint32(len(data)), data), 'x'),
		"wrong bytes": frame(uint32(len(data)), evil),
	} {
		conn := &imageTestConnection{features: `"artifact-cli"`, run: func(_ []string, _ *os.File, out, _ io.Writer) error {
			_, err := out.Write(raw)
			if name == "trailing" && err != nil {
				return err // the bounded writer refuses the extra byte
			}
			return nil
		}}
		if _, err := executeChatArtifactRead(t.Context(), "work", input, room, conn, func() error { return nil }); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestChatArtifactReadCancellationStopsTheRelay(t *testing.T) {
	_, input, room := readFixture(t)
	runs := 0
	conn := &imageTestConnection{features: `"artifact-cli"`, run: localRelay(t, "sleep 30\n", &runs)}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(300*time.Millisecond, cancel)
	start := time.Now()
	if _, err := executeChatArtifactRead(ctx, "work", input, room, conn, func() error { return nil }); err == nil {
		t.Fatal("canceled read succeeded")
	}
	if took := time.Since(start); took > 4*time.Second {
		t.Fatalf("cancel took %s", took)
	}
}

func TestChatArtifactReadOldServerAndExistingGuest(t *testing.T) {
	_, _, room := readFixture(t)
	room.Server.Name = "pictures"
	conn := managedChatConnection{Room: room, details: &container.Details{}}
	err := conn.checkArtifactRelay(t.Context(), "work", false, 1)
	var missing missingChatRelay
	if !errors.As(err, &missing) || missing.box != "pictures" || missing.space != "work" {
		t.Fatal(err)
	}
	const advice = "To read this image, run yoloctl box recreate pictures --space work. Recreation removes files stored only in that container."
	if missing.Error() != advice {
		t.Fatal(missing)
	}
	var wire bytes.Buffer
	log := prettylog.New(&wire, prettylog.Options{Format: prettylog.FormatWire, Verbosity: prettylog.Normal})
	_ = finishMissingBoxWorker(log, err)
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	records := readCLIRecords(t, &wire)
	if len(records) != 1 || records[0].Message != advice || prettylog.StructureOf(records[0]).Remedy != recreateChatRelayRemedy {
		t.Fatalf("worker outcome %v", records)
	}
	for _, tc := range []struct {
		exit *controller.ExitError
		want bool
	}{
		{&controller.ExitError{Status: 1, Outcome: advice, Remedy: recreateChatRelayRemedy}, true},
		{&controller.ExitError{Status: 1, Message: advice}, false},
		{&controller.ExitError{Status: 1, Outcome: advice, Remedy: recreateChatRelayRemedy, State: "interrupted"}, false},
	} {
		var notice chatimage.RecreateNotice
		if got := errors.As(chatArtifactPreviewError(tc.exit), &notice); got != tc.want || got && string(notice) != advice {
			t.Fatal(tc)
		}
	}
	conn.details = nil // A failed inspection is a different result.
	if err := conn.checkArtifactRelay(t.Context(), "work", false, 1); err == nil || errors.As(err, &missing) {
		t.Fatal(err)
	}
	conn.service = &vmwire.UnitProcess{}
	if err := conn.checkArtifactRelay(t.Context(), "work", false, 1); err != nil {
		t.Fatal(err)
	}
}

func TestChatArtifactExportFramesAndFinalStatus(t *testing.T) {
	_, req, room := readFixture(t)
	req.Export = true
	req.Bytes = 0
	req.SHA256 = chatImageHash(nil)
	const features = `"artifact-cli","artifact-download-unavailable"`
	for _, tc := range []struct {
		name, child     string
		missing, failed bool
	}{
		{"empty", fakeDownload("", `[ "$7" = "--report-unavailable" ] || exit 3`), false, false},
		{"expired", `[ "$7" = "--report-unavailable" ] && echo '{"unavailable":true}'`, true, false},
		{"failed completion", `echo '{"unavailable":true}'; exit 3`, false, true},
		{"empty failed completion", `exit 1`, false, true},
		{"dangling destination", `ln -s missing "$6"; echo '{"unavailable":true}'`, false, true},
		{"additional metadata", `echo '{"unavailable":true,"bytes":0}'`, false, true},
		{"missing count", strings.Replace(fakeDownload("", ""), `"bytes":0,`, "", 1), false, true},
		{"null count", strings.Replace(fakeDownload("", ""), `"bytes":0`, `"bytes":null`, 1), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runs := 0
			conn := &imageTestConnection{features: features, run: localRelay(t, tc.child, &runs)}
			data, err := executeChatArtifactRead(t.Context(), "work", req, room, conn, func() error { return nil })
			if runs != 1 || (err != nil) != tc.failed {
				t.Fatalf("runs=%d data=%x err=%v", runs, data, err)
			}
			if tc.failed {
				return
			}
			var wire bytes.Buffer
			if err := writeChatArtifactResult(&wire, req, data); err != nil {
				t.Fatal(err)
			}
			if tc.missing && wire.Len() != 0 || !tc.missing && !bytes.Equal(wire.Bytes(), []byte{0, 0, 0, 0}) {
				t.Fatalf("wire %x", wire.Bytes())
			}
			body, err := verifyChatArtifactFrame(wire.Bytes(), req)
			if err != nil || (body == nil) != tc.missing {
				t.Fatalf("body=%#v err=%v", body, err)
			}
		})
	}
	for _, bad := range [][]byte{{0}, {0, 0, 0}, {0, 0, 0, 0, 9}, {0xff, 0xff, 0xff, 0xff}} {
		if _, err := verifyChatArtifactFrame(bad, req); err == nil {
			t.Fatalf("accepted %x", bad)
		}
	}
	raw := chatArtifactReadPayload(req)
	for _, bad := range [][]byte{
		bytes.Replace(raw, []byte(`"bytes":0,`), nil, 1),
		bytes.Replace(raw, []byte(`"bytes":0`), []byte(`"bytes":null`), 1),
		bytes.Replace(raw, []byte(`"bytes":0`), []byte(`"bytes":"0"`), 1),
	} {
		if _, err := decodeChatArtifactReadRequest(controller.Request{Method: "chat.artifact.read", Payload: bad}); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	if _, err := decodeChatArtifactReadRequest(controller.Request{Method: "chat.artifact.read", Payload: raw}); err != nil {
		t.Fatal(err)
	}
}

func TestChatArtifactExportRejectsFailedWorkerAfterOutput(t *testing.T) {
	data, req, room := readFixture(t)
	req.Export = true
	frame := append(binary.BigEndian.AppendUint32(nil, uint32(len(data))), data...)
	for _, raw := range [][]byte{nil, frame} {
		conn := &imageTestConnection{features: `"artifact-cli","artifact-download-unavailable"`, run: func(_ []string, _ *os.File, out, _ io.Writer) error {
			if _, err := out.Write(raw); err != nil {
				t.Fatal(err)
			}
			return io.ErrUnexpectedEOF
		}}
		if got, err := executeChatArtifactRead(t.Context(), "work", req, room, conn, func() error { return nil }); err == nil || got != nil {
			t.Fatalf("failed worker produced data=%x err=%v", got, err)
		}
	}
}
