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

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmwire"
)

func readFixture(t *testing.T) ([]byte, chatArtifactReadRequest, *managedchat.Room) {
	t.Helper()
	p, img, room := chatImageFixture(t)
	return p, chatArtifactReadRequest{RoomID: img.RoomID, DiskID: img.DiskID, HumanID: img.HumanID, ChannelID: img.ChannelID,
		Channel: img.Channel, MessageID: "66eb4b77-cfbd-4b90-aec6-538014c4108d", Artifact: fixtureArtifact,
		Bytes: img.Bytes, SHA256: img.SHA256}, room
}

const fixtureArtifact = "01234567-89ab-cdef-0123-456789abcdef"

// guestDownload is the VM guest's fixed reader on a fixture: it checks the
// typed request and answers with one frame of data, or with no frame and
// the error when err is set.
func guestDownload(t *testing.T, input chatArtifactReadRequest, data []byte, err error, runs *int) func(vmwire.ChatClientRequest, *os.File, io.Writer, io.Writer) error {
	return func(req vmwire.ChatClientRequest, _ *os.File, out, notice io.Writer) error {
		*runs++
		want := vmwire.ChatClientDownload
		if input.Export {
			want = vmwire.ChatClientExportDownload
		}
		if req.Operation != want || req.Artifact != fixtureArtifact || req.Bytes == nil || *req.Bytes != input.Bytes || req.SHA256 != input.SHA256 {
			t.Fatalf("unexpected download request %+v", req)
		}
		if err != nil {
			_, _ = io.WriteString(notice, err.Error()+"\n")
			return err
		}
		if data == nil {
			return nil
		}
		if _, err := out.Write(binary.BigEndian.AppendUint32(nil, uint32(len(data)))); err != nil {
			return err
		}
		_, err := out.Write(data)
		return err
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

func TestChatArtifactReadRunsTheGuestReadOnceAndVerifiesItsBytes(t *testing.T) {
	data, input, room := readFixture(t)
	runs := 0
	conn := &imageTestConnection{features: `"artifact-cli"`, run: guestDownload(t, input, data, nil, &runs)}
	got, err := executeChatArtifactRead(t.Context(), "work", input, room, conn, func() error { return nil })
	if err != nil || string(got) != string(data) || runs != 1 {
		t.Fatalf("read %d bytes, runs %d, err %v", len(got), runs, err)
	}
	// The guest reader's own failure reason reaches the caller.
	runs = 0
	conn.run = guestDownload(t, input, nil, errors.New("artifact does not match its expected digest"), &runs)
	if _, err := executeChatArtifactRead(t.Context(), "work", input, room, conn, func() error { return nil }); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("err %v", err)
	}
	// Bytes of the right size but another digest are refused here too.
	other := append([]byte(nil), data...)
	other[0] ^= 1
	conn.run = guestDownload(t, input, other, nil, &runs)
	if _, err := executeChatArtifactRead(t.Context(), "work", input, room, conn, func() error { return nil }); err == nil {
		t.Fatal("bytes with another digest were accepted")
	}
}

func TestChatArtifactReadRefusesBeforeRunningAnything(t *testing.T) {
	_, input, room := readFixture(t)
	runs := 0
	conn := &imageTestConnection{features: `"artifact-cli"`, run: func(vmwire.ChatClientRequest, *os.File, io.Writer, io.Writer) error { runs++; return nil }}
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
		t.Fatalf("the guest read ran %d times", runs)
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
		conn := &imageTestConnection{features: `"artifact-cli"`, run: func(_ vmwire.ChatClientRequest, _ *os.File, out, _ io.Writer) error {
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

func TestChatArtifactReadCancellationStopsTheGuestRead(t *testing.T) {
	_, input, room := readFixture(t)
	runs := 0
	conn := &imageTestConnection{features: `"artifact-cli"`, run: func(_ vmwire.ChatClientRequest, in *os.File, _, _ io.Writer) error {
		runs++
		// Cancellation closes the reader's input: it is the reader's cancel.
		_, _ = io.Copy(io.Discard, in)
		return context.Canceled
	}}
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

func TestChatArtifactExportFramesAndFinalStatus(t *testing.T) {
	_, req, room := readFixture(t)
	req.Export = true
	req.Bytes = 0
	req.SHA256 = chatImageHash(nil)
	const features = `"artifact-cli","artifact-download-unavailable"`
	for _, tc := range []struct {
		name            string
		data            []byte
		err             error
		missing, failed bool
	}{
		{"empty", []byte{}, nil, false, false},
		{"expired", nil, nil, true, false},
		{"failed completion", nil, errors.New("artifact download failed"), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runs := 0
			conn := &imageTestConnection{features: features, run: guestDownload(t, req, tc.data, tc.err, &runs)}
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
		conn := &imageTestConnection{features: `"artifact-cli","artifact-download-unavailable"`, run: func(_ vmwire.ChatClientRequest, _ *os.File, out, _ io.Writer) error {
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
