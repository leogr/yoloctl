package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmwire"
	"golang.org/x/sys/unix"
)

func TestChatClientFeaturesRequirePresence(t *testing.T) {
	for _, tc := range []struct {
		name  string
		probe string
		want  string
	}{
		{"supported", `{"protocol":1,"features":["client-unix","jsonl-v2","client-presence","client-topic","nick-regain"]}`, ""},
		{"missing-regain", `{"protocol":1,"features":["client-unix","jsonl-v2","client-presence","client-topic"]}`, "nick-regain"},
		{"missing-topic", `{"protocol":1,"features":["client-unix","jsonl-v2","client-presence"]}`, "client-topic"},
		{"older-client", `{"protocol":1,"features":["client-unix","jsonl-v2"]}`, "client-presence"},
		{"server-feature-is-not-client", `{"protocol":1,"features":["client-unix","jsonl-v2","server-presence"]}`, "client-presence"},
		{"missing-unix", `{"protocol":1,"features":["jsonl-v2","client-presence"]}`, "client-unix"},
		{"missing-jsonl-v2", `{"protocol":1,"features":["client-unix","client-presence"]}`, "jsonl-v2"},
		{"unsupported-protocol", `{"protocol":2,"features":["client-unix","jsonl-v2","client-presence"]}`, "unsupported AIRC managed protocol"},
		{"malformed", `{"protocol":1`, "invalid AIRC client feature probe"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateManagedChatClientFeatures([]byte(tc.probe))
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want diagnostic containing %q", err, tc.want)
			}
		})
	}
}

// In a controller worker stdin is an inherited blocking pipe, unlike os.Pipe's
// pollable Go file. Client exit must return its real result while the host
// keeps stdin open, including when an incomplete request was buffered.
func TestChatRelayExitDoesNotWaitForStdin(t *testing.T) {
	clientErr := errors.New("client launcher failed")
	for _, tc := range []struct {
		name, partial string
		err           error
	}{
		{"failure", "", clientErr},
		{"failure-partial", `{"id":"unfinished"`, clientErr},
		{"success", "", nil},
		{"success-partial", `{"id":"unfinished"`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read, write, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			fd, err := unix.FcntlInt(read.Fd(), unix.F_DUPFD_CLOEXEC, 0)
			_ = read.Close()
			if err != nil {
				_ = write.Close()
				t.Fatal(err)
			}
			input := os.NewFile(uintptr(fd), "inherited-chat-stdin")
			defer func() { _ = write.Close(); _ = input.Close() }()
			if _, err := io.WriteString(write, tc.partial); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				done <- relayManagedChat(t.Context(), input, io.Discard, io.Discard,
					managedchat.Store{}, &managedchat.Room{}, false,
					func(context.Context, *os.File, io.Writer, io.Writer) error {
						// Let the filter enter its read before the client fails.
						time.Sleep(30 * time.Millisecond)
						return tc.err
					})
			}()
			select {
			case err := <-done:
				if !errors.Is(err, tc.err) {
					t.Fatalf("client result = %v, want %v", err, tc.err)
				}
			case <-time.After(time.Second):
				_ = write.Close() // release the blocked reader before reporting
				<-done
				t.Fatal("client exit waited for host stdin to close")
			}
		})
	}
}

func TestChatRelayPreservesFilterFailure(t *testing.T) {
	input, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = write.Close(); _ = input.Close() }()
	if _, err := io.WriteString(write, "{\"id\":\"x\",\"op\":\"unsupported\"}\n"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	err = relayManagedChat(ctx, input, io.Discard, io.Discard,
		managedchat.Store{}, &managedchat.Room{}, false,
		func(ctx context.Context, _ *os.File, _, _ io.Writer) error {
			<-ctx.Done()
			return nil // a clean client exit must not hide the filter's refusal
		})
	if err == nil || !strings.Contains(err.Error(), "invalid or unsupported managed chat stream request") {
		t.Fatalf("filter failure = %v", err)
	}
}

// A client may exit successfully on the filtered pipe's EOF rather than on
// cancellation. The refusal that produced that EOF must still be the result.
func TestChatRelayReportsRefusalBeforeClientEOF(t *testing.T) {
	for range 50 {
		input, write, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(write, "{\"id\":\"x\",\"op\":\"unsupported\"}\n"); err != nil {
			t.Fatal(err)
		}
		err = relayManagedChat(t.Context(), input, io.Discard, io.Discard,
			managedchat.Store{}, &managedchat.Room{}, false,
			func(_ context.Context, filtered *os.File, _, _ io.Writer) error {
				_, err := io.Copy(io.Discard, filtered)
				return err // nil at EOF: a clean exit caused by the refusal
			})
		_ = write.Close()
		_ = input.Close()
		if err == nil || !strings.Contains(err.Error(), "invalid or unsupported managed chat stream request") {
			t.Fatalf("EOF-first client hid the refusal: %v", err)
		}
	}
}

func TestChatRelayRefusesOnlyRevokedPinPage(t *testing.T) {
	testChatRelayRefusesOnlyRevokedChannel(t, chatstream.PinsRead, chatstream.PinAccessDenied)
}

func TestChatRelayRefusesOnlyRevokedJoin(t *testing.T) {
	testChatRelayRefusesOnlyRevokedChannel(t, "join", chatstream.JoinAccessDenied)
}

// The person's chat may not know yet that a channel was deleted.
func TestChatRelayRefusesOnlyTheSendToADeletedChannel(t *testing.T) {
	testChatRelayRefusesOnlyRevokedChannel(t, "send", "")
}

func testChatRelayRefusesOnlyRevokedChannel(t *testing.T, operation, code string) {
	t.Helper()
	store, inventory, room, _ := attachObserveFixture(t)
	room, err := store.CreateChannel(room.ID, "#design", room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	input, requests, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	responses, output := io.Pipe()
	t.Cleanup(func() { _ = requests.Close(); _ = responses.Close() })
	forwarded := make(chan chatstream.Request, 3)
	done := make(chan error, 1)
	go func() {
		err := relayManagedChat(t.Context(), input, output, io.Discard,
			store, room, false,
			func(_ context.Context, in *os.File, out io.Writer, _ io.Writer) error {
				scanner := bufio.NewScanner(in)
				for scanner.Scan() {
					var request chatstream.Request
					if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
						return err
					}
					forwarded <- request
					if err := json.NewEncoder(out).Encode(map[string]any{"id": request.ID, "ok": true}); err != nil {
						return err
					}
				}
				return scanner.Err()
			})
		_ = output.CloseWithError(err)
		done <- err
	}()
	type reply struct {
		ID, Operation, Channel, Code, Error string
		OK                                  bool
	}
	decoder := json.NewDecoder(responses)
	read := func(id, channel, cursor string) reply {
		t.Helper()
		request := chatstream.Request{ID: id, Op: operation, Channel: channel}
		if operation == chatstream.PinsRead {
			request.Cursor, request.Limit = cursor, 20
		}
		if operation == "send" {
			request.Channel, request.Target, request.Text = "", channel, "hello"
		}
		if err := json.NewEncoder(requests).Encode(request); err != nil {
			t.Fatal(err)
		}
		var response reply
		if err := decoder.Decode(&response); err != nil || response.ID != id {
			t.Fatalf("exchange %s returned %+v, %v", id, response, err)
		}
		return response
	}
	if before := read("q1", "#design", "*"); !before.OK {
		t.Fatalf("first page: %+v", before)
	}
	if _, err := store.DeleteChannel(room.ID, room.Channels[1].ID, room.Generation, inventory); err != nil {
		t.Fatal(err)
	}
	if denied := read("q2", "#design", "continuation"); denied.OK ||
		denied.Operation != operation || denied.Channel != "#design" || denied.Code != code ||
		(operation == "send") != strings.HasPrefix(denied.Error, "not sent: channel was deleted") {
		t.Fatalf("native refusal: %+v", denied)
	}
	if after := read("q3", "#space", "*"); !after.OK {
		t.Fatalf("unrelated page: %+v", after)
	}
	if err := requests.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal("channel refusal ended the stream:", err)
	}
	if len(forwarded) != 2 || (<-forwarded).ID != "q1" || (<-forwarded).ID != "q3" {
		t.Fatal("denied page reached the client")
	}
}

func TestChatRelayIdentityChangeEndsStream(t *testing.T) {
	for _, request := range []chatstream.Request{
		{ID: "q1", Op: chatstream.PinsRead, Channel: "#space", Limit: 20},
		{ID: "s1", Op: "send", Target: "#space", Text: "hello"},
	} {
		t.Run(request.Op, func(t *testing.T) { testChatRelayIdentityChangeEndsStream(t, request) })
	}
}

func testChatRelayIdentityChangeEndsStream(t *testing.T, request chatstream.Request) {
	t.Helper()
	store, _, room, _ := attachObserveFixture(t)
	stale := *room
	stale.Human.ID = managedchat.NewID()
	input, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = input.Close(); _ = write.Close() }()
	if err := json.NewEncoder(write).Encode(request); err != nil {
		t.Fatal(err)
	}
	var out, forwarded bytes.Buffer
	err = relayManagedChat(t.Context(), input, &out, io.Discard, store, &stale, false,
		func(_ context.Context, in *os.File, _, _ io.Writer) error {
			_, err := io.Copy(&forwarded, in)
			return err
		})
	if err == nil || !strings.Contains(err.Error(), "room/disk/identity changed") || forwarded.Len() != 0 || out.Len() != 0 {
		t.Fatalf("identity loss should end stream: %v, forwarded=%q, output=%q", err, &forwarded, &out)
	}
}

func TestChatRelayKeepsPinRefusalAndClientFramesIntact(t *testing.T) {
	var out bytes.Buffer
	writer := &chatStreamOutput{out: &out}
	if _, err := io.WriteString(writer, `{"event":"clo`); err != nil {
		t.Fatal(err)
	}
	if err := writer.refuseChannel(chatstream.Request{ID: "q1", Op: chatstream.PinsRead, Channel: "#space"}, chatstream.ChannelAccessDenied("channel is outside this human's current managed-room access")); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(writer, "sed\"}\n"); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(&out)
	var response, closed map[string]any
	if err := decoder.Decode(&response); err != nil || response["id"] != "q1" {
		t.Fatalf("refusal frame: %+v, %v", response, err)
	}
	if err := decoder.Decode(&closed); err != nil || closed["event"] != "closed" {
		t.Fatalf("client frame: %+v, %v", closed, err)
	}
}

// A stream registers the saved nickname itself through the VM service's
// typed client. While status shows another live session of the human
// account it sends only the typed nick-held frame, before any effect or
// launch; the explicit take-over flag launches the same nickname with AIRC's
// regain.
func TestChatStreamUsesTheSavedNickAndRefusesAHeldOneBeforeEffects(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f := newServiceChatFixture(t)
	f.system.Store(false)
	nicks, err := managedchat.RoomNicknames(f.room)
	if err != nil {
		t.Fatal(err)
	}
	saved := nicks[f.room.Human.ID]
	stream := func(flags map[string][]string) (out string, effects int, err error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		ctx = controller.WithEffectGate(ctx, func(context.Context, controller.EffectIntent) error { effects++; return nil })
		ctx = context.WithValue(ctx, controllerReleaseKey{}, func() error { return nil })
		input, err := os.Open(os.DevNull)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = input.Close() }()
		var buf bytes.Buffer
		err = runControllerChatStream(ctx, controller.Request{Method: "chat.stream", Space: "work", Flags: flags}, input, &buf, io.Discard)
		return buf.String(), effects, err
	}
	launches := func(out string, takeOver bool) {
		t.Helper()
		var header chatstream.Header
		if err := json.NewDecoder(strings.NewReader(out)).Decode(&header); err != nil {
			t.Fatal(err)
		}
		if header.Event != "managed-room" || header.Nick != saved {
			t.Fatalf("the stream must register the saved nickname %q: %+v", saved, header)
		}
		for _, identity := range header.Identities {
			if identity.Role == "human" && identity.Nick != saved {
				t.Fatalf("the identity map must keep the saved nickname: %+v", identity)
			}
		}
		sent := f.sent()
		if len(sent) != 2 || sent[0].Operation != vmwire.ChatClientFeatures {
			t.Fatalf("the stream must probe, then launch one client: %+v", sent)
		}
		want := vmwire.ChatClientRequest{Operation: vmwire.ChatClientStream, Nick: saved, TakeOver: takeOver,
			DiskID: f.room.DiskID, RoomID: f.room.ID, LaunchID: strings.Repeat("3", 32)}
		if sent[1] != want {
			t.Fatalf("the stream launched %+v, want %+v", sent[1], want)
		}
	}

	out, effects, err := stream(nil)
	if err != nil || effects != 1 {
		t.Fatalf("an unheld nickname must connect: effects=%d %v", effects, err)
	}
	launches(out, false)

	f.humanLive.Store(1)
	out, effects, err = stream(nil)
	if !errors.Is(err, chatstream.ErrNickHeld) || effects != 0 || out != `{"event":"nick-held"}`+"\n" {
		t.Fatalf("a held nickname must be refused before any effect: effects=%d out=%q %v", effects, out, err)
	}
	if sent := f.sent(); len(sent) != 1 || sent[0].Operation != vmwire.ChatClientFeatures {
		t.Fatalf("a refused stream may only probe features, not launch a client: %+v", sent)
	}

	out, effects, err = stream(map[string][]string{chatstream.TakeOverFlag: {"true"}})
	if err != nil || effects != 1 {
		t.Fatalf("an explicit take-over must connect: effects=%d %v", effects, err)
	}
	launches(out, true)

	for _, flags := range []map[string][]string{{chatstream.TakeOverFlag: {"yes"}}, {"other": {"true"}}, {chatstream.TakeOverFlag: {"true"}, "other": nil}} {
		if _, effects, err := stream(flags); err == nil || effects != 0 {
			t.Fatalf("flags %v must be refused before any effect: effects=%d %v", flags, effects, err)
		}
	}
}

// The stream opts its client in to typed SYSTEM records only when the
// client's probe lists system-messages (an older client refuses the flag),
// and tells the view the records carry their origin only when it also lists
// system-local.
func TestChatStreamOptsInToSystemRecordsByTheClientProbe(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f := newServiceChatFixture(t)
	nicks, err := managedchat.RoomNicknames(f.room)
	if err != nil {
		t.Fatal(err)
	}
	const base = `"client-unix","jsonl-v2","client-presence","client-topic","nick-regain"`
	for _, tc := range []struct {
		name          string
		extra         string
		system, local bool
	}{
		{"v0.2.0", "", false, false},
		{"v0.3.0", `,"system-messages"`, true, false},
		{"local api", `,"system-messages","system-local"`, true, true},
		{"routed delivery", `,"system-messages","system-local","system-single-delivery"`, true, true},
		{"routing without typed records", `,"system-single-delivery","system-local"`, false, false},
		{"origin without records", `,"system-local"`, false, false},
	} {
		probe := `{"protocol":1,"features":[` + base + tc.extra + `]}`
		f.features.Store(&probe)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		ctx = controller.WithEffectGate(ctx, func(context.Context, controller.EffectIntent) error { return nil })
		ctx = context.WithValue(ctx, controllerReleaseKey{}, func() error { return nil })
		input, err := os.Open(os.DevNull)
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		err = runControllerChatStream(ctx, controller.Request{Method: "chat.stream", Space: "work"}, input, &buf, io.Discard)
		cancel()
		_ = input.Close()
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		var header chatstream.Header
		if err := json.NewDecoder(strings.NewReader(buf.String())).Decode(&header); err != nil {
			t.Fatal(err)
		}
		if header.SystemLocal != tc.local {
			t.Fatalf("%s: system_local %v", tc.name, header.SystemLocal)
		}
		sent := f.sent()
		if len(sent) != 2 || sent[1].Operation != vmwire.ChatClientStream || sent[1].Nick != nicks[f.room.Human.ID] || sent[1].SystemMessages != tc.system {
			t.Fatalf("%s: launched %+v", tc.name, sent)
		}
	}
}
