package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/container"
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
				done <- relayManagedChatWithExec(t.Context(), nil, input, io.Discard, io.Discard,
					managedchat.Store{}, &managedchat.Room{}, nil, false,
					func(context.Context, *agentbox.Config, []string, *os.File, io.Writer, io.Writer) error {
						// Let the filter enter its read before the launcher fails.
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
	err = relayManagedChatWithExec(ctx, nil, input, io.Discard, io.Discard,
		managedchat.Store{}, &managedchat.Room{}, nil, false,
		func(ctx context.Context, _ *agentbox.Config, _ []string, _ *os.File, _, _ io.Writer) error {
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
		err = relayManagedChatWithExec(t.Context(), nil, input, io.Discard, io.Discard,
			managedchat.Store{}, &managedchat.Room{}, nil, false,
			func(_ context.Context, _ *agentbox.Config, _ []string, filtered *os.File, _, _ io.Writer) error {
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
		err := relayManagedChatWithExec(t.Context(), nil, input, output, io.Discard,
			store, room, nil, false,
			func(_ context.Context, _ *agentbox.Config, _ []string, in *os.File, out io.Writer, _ io.Writer) error {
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
		ID, Operation, Channel, Code string
		OK                           bool
	}
	decoder := json.NewDecoder(responses)
	read := func(id, channel, cursor string) reply {
		t.Helper()
		request := chatstream.Request{ID: id, Op: operation, Channel: channel}
		if operation == chatstream.PinsRead {
			request.Cursor, request.Limit = cursor, 20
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
		denied.Operation != operation || denied.Channel != "#design" || denied.Code != code {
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

func TestChatRelayPinReadIdentityChangeEndsStream(t *testing.T) {
	store, _, room, _ := attachObserveFixture(t)
	stale := *room
	stale.Human.ID = managedchat.NewID()
	input, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = input.Close(); _ = write.Close() }()
	if err := json.NewEncoder(write).Encode(chatstream.Request{
		ID: "q1", Op: chatstream.PinsRead, Channel: "#space", Limit: 20,
	}); err != nil {
		t.Fatal(err)
	}
	var out, forwarded bytes.Buffer
	err = relayManagedChatWithExec(t.Context(), nil, input, &out, io.Discard, store, &stale, nil, false,
		func(_ context.Context, _ *agentbox.Config, _ []string, in *os.File, _, _ io.Writer) error {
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

// A stream registers the saved nickname itself through the fixed confined
// launcher. While status shows another live session of the human account it
// sends only the typed nick-held frame, before any effect or launch; the
// explicit take-over flag launches the same nickname with AIRC's regain. The
// SSH peer echoes the exec command.
func TestChatStreamUsesTheSavedNickAndRefusesAHeldOneBeforeEffects(t *testing.T) {
	// This server's bound set has chat-client-launch.
	restoreLaunch := chatClientLaunchAvailableFn
	chatClientLaunchAvailableFn = func(*container.Details) (bool, error) { return true, nil }
	t.Cleanup(func() { chatClientLaunchAvailableFn = restoreLaunch })
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f := newChatConnectionFixture(t)
	oldStore, oldOpen := nativeChatStoreFn, openManagedChatConnectionFn
	t.Cleanup(func() { nativeChatStoreFn, openManagedChatConnectionFn = oldStore, oldOpen })
	nativeChatStoreFn = func() (managedchat.Store, error) { return f.store, nil }
	openManagedChatConnectionFn = func(ctx context.Context, space string, store managedchat.Store) (*managedChatConnection, error) {
		return openManagedChatConnectionWith(ctx, space, store, f.ops)
	}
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
		rest := strings.NewReader(out)
		dec := json.NewDecoder(rest)
		if err := dec.Decode(&header); err != nil {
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
		launched, _ := io.ReadAll(io.MultiReader(dec.Buffered(), rest))
		want := remoteCommandString(chatstream.ClientArgv(browserbridge.ChatClientLaunchCommand, "/usr/local/bin/airc", managedchat.HumanMount+"/client.toml", saved, takeOver, false))
		if got := strings.TrimPrefix(string(launched), "\n"); got != want+"\n" {
			t.Fatalf("the stream did not launch the fixed client launcher (take-over=%v):\n%s", takeOver, got)
		}
	}

	out, effects, err := stream(nil)
	if err != nil || effects != 1 {
		t.Fatalf("an unheld nickname must connect: effects=%d %v", effects, err)
	}
	launches(out, false)

	f.humanLive.Store(1)
	commands := f.commands.Load()
	out, effects, err = stream(nil)
	if !errors.Is(err, chatstream.ErrNickHeld) || effects != 0 || out != `{"event":"nick-held"}`+"\n" {
		t.Fatalf("a held nickname must be refused before any effect: effects=%d out=%q %v", effects, out, err)
	}
	if ran := f.commands.Load() - commands; ran != 1 {
		t.Fatalf("a refused stream may only probe features, not launch a client: %d commands", ran)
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

	// A chat server whose set predates the launcher is refused before any
	// effect and before the header, ahead of the held nickname, naming the
	// recreation that binds the current set; a damaged current set names the
	// space recreation, at the same point.
	damaged := browserbridge.DamagedCurrentSet{Err: errors.New("box program reporter differs from its receipt")}
	for _, tc := range []struct {
		cause error
		want  string
	}{
		{nil, "To open chat, run yoloctl box recreate " + f.room.Server.Name + " --space work. Recreation removes files stored only in that container."},
		{damaged, "This VM's copy of the box programs is damaged. To open chat, run yoloctl space recreate work. It removes the files stored only in the space's containers, its images, ephemeral workdirs and sessions, and every box then needs a start. Cause: " + damaged.Error()},
	} {
		chatClientLaunchAvailableFn = func(*container.Details) (bool, error) { return false, tc.cause }
		commands = f.commands.Load()
		for _, flags := range []map[string][]string{nil, {chatstream.TakeOverFlag: {"true"}}} {
			out, effects, err = stream(flags)
			var missing missingChatClientLaunch
			if !errors.As(err, &missing) || err.Error() != tc.want || effects != 0 || out != "" {
				t.Fatalf("the chat server must be refused before any effect: effects=%d out=%q %v", effects, out, err)
			}
		}
		if ran := f.commands.Load() - commands; ran != 2 {
			t.Fatalf("a refused stream may only probe features, not launch a client: %d commands", ran)
		}
	}
}

// The stream opts its client in to typed SYSTEM records only when the
// client's probe lists system-messages (an older client refuses the flag),
// and tells the view the records carry their origin only when it also lists
// system-local. The SSH peer echoes the exec command.
func TestChatStreamOptsInToSystemRecordsByTheClientProbe(t *testing.T) {
	// This server's bound set has chat-client-launch.
	restoreLaunch := chatClientLaunchAvailableFn
	chatClientLaunchAvailableFn = func(*container.Details) (bool, error) { return true, nil }
	t.Cleanup(func() { chatClientLaunchAvailableFn = restoreLaunch })
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f := newChatConnectionFixture(t)
	oldStore, oldOpen := nativeChatStoreFn, openManagedChatConnectionFn
	t.Cleanup(func() { nativeChatStoreFn, openManagedChatConnectionFn = oldStore, oldOpen })
	nativeChatStoreFn = func() (managedchat.Store, error) { return f.store, nil }
	openManagedChatConnectionFn = func(ctx context.Context, space string, store managedchat.Store) (*managedChatConnection, error) {
		return openManagedChatConnectionWith(ctx, space, store, f.ops)
	}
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
		dec := json.NewDecoder(strings.NewReader(buf.String()))
		if err := dec.Decode(&header); err != nil {
			t.Fatal(err)
		}
		if header.SystemLocal != tc.local {
			t.Fatalf("%s: system_local %v", tc.name, header.SystemLocal)
		}
		launched := buf.String()[dec.InputOffset():]
		want := remoteCommandString(chatstream.ClientArgv(browserbridge.ChatClientLaunchCommand, "/usr/local/bin/airc", managedchat.HumanMount+"/client.toml", nicks[f.room.Human.ID], false, tc.system))
		if got := strings.TrimSpace(launched); got != want {
			t.Fatalf("%s: launched %q, want %q", tc.name, got, want)
		}
	}
}

// One choice serves the stream and the migration probe: a service room's
// arguments (only translated) and a box room whose checked bound set lists the
// program use chat-client-launch. Every other chat server is refused with the
// recreation that binds the current set, and the cause when the set cannot be
// used. When the current set itself fails its check, a box recreate would bind
// it again, so the refusal names the space recreation instead.
func TestChatClientLaunchFollowsTheServerProgramSet(t *testing.T) {
	const client, config = "/usr/local/bin/airc", managedchat.HumanMount + "/client.toml"
	const refusal = "To open chat, run yoloctl box recreate chat --space work. Recreation removes files stored only in that container."
	program := chatstream.ClientArgv(browserbridge.ChatClientLaunchCommand, client, config, "person", true, true)
	room := &managedchat.Room{Server: managedchat.Box{Name: "chat"}}
	conflict := &container.Details{Mounts: []container.DetailMount{{Source: "/elsewhere", Destination: browserbridge.Mount + "/chat-client-launch", ReadOnly: true}}}
	restore := chatClientLaunchAvailableFn
	t.Cleanup(func() { chatClientLaunchAvailableFn = restore })
	for _, tc := range []struct {
		name      string
		conn      managedChatConnection
		available func(*container.Details) (bool, error)
		want      []string
		refusal   string
	}{
		{name: "service", conn: managedChatConnection{service: &vmwire.UnitProcess{}}, want: program,
			available: func(*container.Details) (bool, error) { t.Fatal("a service room inspected a box"); return false, nil }},
		{name: "box with the program", available: func(*container.Details) (bool, error) { return true, nil }, want: program},
		{name: "box with an older set", available: func(*container.Details) (bool, error) { return false, nil }, refusal: refusal},
		{name: "server without a set", conn: managedChatConnection{details: &container.Details{}}, available: restore, refusal: refusal},
		{name: "unreadable set", available: func(*container.Details) (bool, error) { return false, errors.New("box program receipt is unavailable") },
			refusal: refusal + " Cause: box program receipt is unavailable"},
		{name: "conflicting mount", conn: managedChatConnection{details: conflict}, available: restore, refusal: refusal + " Cause: invalid chat server program mount"},
		{name: "uninspected server", available: restore, refusal: refusal + " Cause: chat server inspection unavailable"},
		{name: "damaged current set", available: func(*container.Details) (bool, error) {
			return false, browserbridge.DamagedCurrentSet{Err: errors.New("box program reporter differs from its receipt")}
		}, refusal: "This VM's copy of the box programs is damaged. To open chat, run yoloctl space recreate work. It removes the files stored only in the space's containers, its images, ephemeral workdirs and sessions, and every box then needs a start. Cause: box program reporter differs from its receipt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chatClientLaunchAvailableFn = tc.available
			tc.conn.Room = room
			got, err := tc.conn.clientArgv("work", "person", true, true)
			if tc.refusal != "" {
				var missing missingChatClientLaunch
				if !errors.As(err, &missing) || err.Error() != tc.refusal || got != nil {
					t.Fatalf("got %q, %v; want the refusal %q", got, err, tc.refusal)
				}
				return
			}
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}
