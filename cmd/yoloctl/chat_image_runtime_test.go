package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strconv"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmwire"
	"golang.org/x/crypto/ssh"
)

// sshExit is the box transport's remote exit status, as *ssh.ExitError
// reports it.
type sshExit int

func (e sshExit) ExitStatus() int { return int(e) }
func (e sshExit) Error() string   { return fmt.Sprint("Process exited with status ", int(e)) }

var _ interface{ ExitStatus() int } = (*ssh.ExitError)(nil)

type imageTestConnection struct {
	verifyErr error
	run       func([]string, *os.File, io.Writer, io.Writer) error
	uploads   int
	probes    int
	// features overrides the client probe's default feature list, server
	// the running server's.
	features string
	server   []string
}

// imageTestFeatures is a client of a build with upload IDs.
const imageTestFeatures = `"artifact-cli","artifact-metadata","message-attachments","upload-id"`

func (c *imageTestConnection) Verify(context.Context) error { return c.verifyErr }
func (c *imageTestConnection) ServerFeatures() managedchat.Features {
	if c.server == nil {
		return managedchat.Features{Protocol: 1, Features: []string{"upload-id"}}
	}
	return managedchat.Features{Protocol: 1, Features: c.server}
}
func (c *imageTestConnection) Run(_ context.Context, argv []string, in *os.File, out, notice io.Writer) error {
	if len(argv) == 2 && argv[1] == "features" {
		c.probes++
		features := c.features
		if features == "" {
			features = imageTestFeatures
		}
		_, err := io.WriteString(out, `{"protocol":1,"features":[`+features+`]}`)
		return err
	}
	c.uploads++
	return c.run(argv, in, out, notice)
}

func TestChatImageUploadUsesFixedConfinedStdin(t *testing.T) {
	p, input, room := chatImageFixture(t)
	conn := &imageTestConnection{run: func(argv []string, in *os.File, out, _ io.Writer) error {
		want := []string{"/usr/local/bin/airc", "artifact", "upload", "--config", managedchat.HumanMount + "/client.toml", "--channel", "#space", "--name", input.filename(), "--stdin", "--stage",
			"--expect-bytes", strconv.FormatInt(input.Bytes, 10), "--expect-sha256", input.SHA256, "--report-failure"}
		if !reflect.DeepEqual(argv, want) {
			t.Fatal(argv)
		}
		got, err := io.ReadAll(in)
		if err != nil || !bytes.Equal(got, p) {
			t.Fatal("stdin changed image bytes", err)
		}
		_, err = out.Write(chatUploadReply(input))
		return err
	}}
	authorized := 0
	gates := 0
	ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { gates++; return nil })
	result, err := executeChatImageUpload(ctx, "request1", input, p, room, conn, func() error { authorized++; return nil })
	if err != nil || result.RequestID != "request1" || !result.Staged || result.Kind != "" || conn.uploads != 1 || conn.probes != 1 || authorized != 1 || gates != 1 {
		t.Fatal(result, err, conn, authorized, gates)
	}
}

func TestChatImageFailsBeforeLaunchForInvalidOrStaleAuthority(t *testing.T) {
	p, input, room := chatImageFixture(t)
	for _, test := range []struct {
		name      string
		change    func(*chatImageRequest, **managedchat.Room, *[]byte)
		verifyErr error
		authErr   error
	}{
		{name: "PNG", change: func(_ *chatImageRequest, _ **managedchat.Room, p *[]byte) { *p = []byte("not PNG") }},
		{name: "room", change: func(r *chatImageRequest, _ **managedchat.Room, _ *[]byte) { r.RoomID = managedchat.NewID() }},
		{name: "channel", change: func(r *chatImageRequest, _ **managedchat.Room, _ *[]byte) { r.ChannelID = managedchat.NewID() }},
		{name: "disk", change: func(r *chatImageRequest, _ **managedchat.Room, _ *[]byte) { r.DiskID = managedchat.NewID() }},
		{name: "server replaced", verifyErr: errors.New("container incarnation changed")},
		{name: "private binds changed", verifyErr: errors.New("private bind verification failed")},
		{name: "access revoked", authErr: errors.New("native channel access changed")},
	} {
		t.Run(test.name, func(t *testing.T) {
			next, r, data := input, room, p
			if test.change != nil {
				test.change(&next, &r, &data)
			}
			conn := &imageTestConnection{verifyErr: test.verifyErr, run: func([]string, *os.File, io.Writer, io.Writer) error {
				t.Fatal("invalid publication launched")
				return nil
			}}
			_, err := executeChatImageUpload(t.Context(), "request1", next, data, r, conn, func() error { return test.authErr })
			var uncertain *controller.EffectsUncertain
			if err == nil || errors.As(err, &uncertain) || conn.uploads != 0 {
				t.Fatal("pre-launch error must have no publication effect", err, conn.uploads)
			}
		})
	}
}

// Only a verified reply or AIRC's verified report after its own exit status
// 1 is a result; anything else after launch is unverified.
func TestChatImagePostLaunchFailureAlwaysUncertainWithoutReplay(t *testing.T) {
	p, input, room := chatImageFixture(t)
	for _, test := range []struct {
		name string
		run  func(io.Writer, io.Writer) error
	}{
		{"lost HTTP reply", func(io.Writer, io.Writer) error { return io.ErrUnexpectedEOF }},
		{"503 after possible commit", func(io.Writer, io.Writer) error { return errors.New("503 response unavailable") }},
		{"timeout", func(io.Writer, io.Writer) error { return context.DeadlineExceeded }},
		{"forged reply", func(out, _ io.Writer) error { _, err := io.WriteString(out, `{}`); return err }},
		{"oversized reply", func(out, _ io.Writer) error { _, err := out.Write(make([]byte, chatImageReplyLimit+1)); return err }},
		{"oversized stderr", func(_, notice io.Writer) error {
			_, err := notice.Write(make([]byte, chatImageReplyLimit+1))
			return err
		}},
		{"report after another exit status", func(out, _ io.Writer) error {
			_, _ = out.Write(failureReport(nil))
			return sshExit(2)
		}},
		{"report with a guest error", func(out, _ io.Writer) error {
			_, _ = out.Write(failureReport(nil))
			return errors.New("confined chat client: exit status 1")
		}},
		{"report with success", func(out, _ io.Writer) error {
			_, err := out.Write(failureReport(nil))
			return err
		}},
		{"incomplete report", func(out, _ io.Writer) error {
			_, _ = out.Write(failureReport(nil)[:20])
			return vmwire.ChatClientExit{Status: 1}
		}},
		{"invalid report", func(out, _ io.Writer) error {
			_, _ = out.Write(failureReport(map[string]any{"kind": "maybe"}))
			return vmwire.ChatClientExit{Status: 1}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			conn := &imageTestConnection{run: func(_ []string, in *os.File, out, notice io.Writer) error {
				if _, err := io.Copy(io.Discard, in); err != nil {
					t.Fatal(err)
				}
				return test.run(out, notice)
			}}
			ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
			_, err := executeChatImageUpload(ctx, "request1", input, p, room, conn, func() error { return nil })
			var uncertain *controller.EffectsUncertain
			if !errors.As(err, &uncertain) || conn.uploads != 1 {
				t.Fatal("possible publication was retried or marked safe", err, conn.uploads)
			}
		})
	}
}

func TestChatImageCancelledPipeReleasesWriter(t *testing.T) {
	p, input, _ := chatImageFixture(t)
	p = append(p, make([]byte, chatImageLimit-len(p))...)
	ctx, cancel := context.WithCancel(t.Context())
	conn := &imageTestConnection{run: func(_ []string, _ *os.File, _, _ io.Writer) error {
		cancel() // before reading the full pipe; writer must be joined
		return ctx.Err()
	}}
	if _, err := runChatImageCommand(ctx, conn, input, p); err == nil {
		t.Fatal("cancelled upload succeeded")
	}
}

func TestChatImageControllerCancellationClosesIncompleteInput(t *testing.T) {
	_, input, _ := chatImageFixture(t)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close(); _ = writer.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	request := controller.Request{ID: "request1", Method: "chat.artifact.upload", Space: "work", Dash: -1, Payload: chatImagePayload(input)}
	// No bytes or EOF arrive. Cancellation must close the owned descriptor
	// and return before attempting any native store/runtime access.
	if err := runControllerChatImage(ctx, request, reader, io.Discard); err == nil {
		t.Fatal("incomplete cancelled stream succeeded")
	}
}

func TestChatImageEffectGateDenialAndPreGateCancellationNeverPublish(t *testing.T) {
	p, input, room := chatImageFixture(t)
	for _, mode := range []string{"missing", "denied", "cancelled before gate"} {
		t.Run(mode, func(t *testing.T) {
			conn := &imageTestConnection{run: func([]string, *os.File, io.Writer, io.Writer) error {
				t.Fatal("publication bypassed the effect gate")
				return nil
			}}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			gates := 0
			if mode != "missing" {
				ctx = controller.WithEffectGate(ctx, func(context.Context, controller.EffectIntent) error {
					gates++
					return errors.New("receipt write refused")
				})
			}
			authorize := func() error {
				if mode == "cancelled before gate" {
					cancel()
				}
				return nil
			}
			_, err := executeChatImageUpload(ctx, "request1", input, p, room, conn, authorize)
			var uncertain *controller.EffectsUncertain
			if err == nil || errors.As(err, &uncertain) || conn.uploads != 0 || mode == "cancelled before gate" && gates != 0 || mode == "denied" && gates != 1 {
				t.Fatal("pre-effect rejection crossed the publication boundary", err, conn.uploads, gates)
			}
		})
	}
}

// A complete report after the client's own exit status 1 is a typed result
// on both transports: the box's SSH exit status and the VM service's guest
// status. Only no_answer names the backend.
func TestChatImageFailureReportAfterExitOne(t *testing.T) {
	p, input, room := chatImageFixture(t)
	for _, transport := range []struct {
		name string
		exit error
	}{
		{"box", sshExit(1)},
		{"VM service", vmwire.ChatClientExit{Status: 1}},
	} {
		for _, report := range []map[string]any{nil, {"kind": "no_answer", "status": nil, "code": nil}} {
			conn := &imageTestConnection{run: func(_ []string, in *os.File, out, _ io.Writer) error {
				_, _ = io.ReadAll(in)
				_, _ = out.Write(failureReport(report))
				return transport.exit
			}}
			ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
			result, err := executeChatImageUpload(ctx, "request1", input, p, room, conn, func() error { return nil })
			if err != nil || result.UploadID != testUploadID || result.RequestID != "request1" || result.ID != "" || result.Staged {
				t.Fatalf("%s: %+v %v", transport.name, result, err)
			}
			if report == nil && (result.Kind != "resolve_refused" || result.Status != 403 || result.Code != "forbidden" || result.Backend != "") {
				t.Fatalf("%s: %+v", transport.name, result)
			}
			if report != nil && (result.Kind != "no_answer" || result.Backend != chatImageBackendBox || result.Server != "chat") {
				t.Fatalf("%s: no_answer names the box backend and its server: %+v", transport.name, result)
			}
			if _, err := decodeChatImageResult(mustJSON(t, result), input, "request1"); err != nil {
				t.Fatalf("%s: the host accepts the typed result: %v", transport.name, err)
			}
		}
	}
	room.Backend = managedchat.ServerBackendVM
	if backend, server := chatImageBackend(room); backend != chatImageBackendService || server != "" {
		t.Fatal("the VM service names no server box", backend, server)
	}
}

// chatClientExitStatus reads the client's own status from each transport.
func TestChatClientExitStatusFromBothTransports(t *testing.T) {
	for err, want := range map[error]int{
		sshExit(1):                        1,
		fmt.Errorf("run: %w", sshExit(2)): 2,
		vmwire.ChatClientExit{Status: 1}:  1,
		errors.New("exit status 1"):       -1,
		context.Canceled:                  -1,
	} {
		if got := chatClientExitStatus(err); got != want {
			t.Errorf("%v: %d", err, got)
		}
	}
}

// Uploads need upload IDs on both sides of the running pair: a client or a
// server without them is refused before any effect, on either backend.
func TestChatImageAdmissionRefusesAPairWithoutUploadIDs(t *testing.T) {
	p, input, room := chatImageFixture(t)
	for _, tc := range []struct {
		name, features string
		server         []string
	}{
		{"old client", `"artifact-cli","artifact-metadata","message-attachments"`, nil},
		{"client without attachments", `"artifact-cli","artifact-metadata","upload-id"`, nil},
		{"client without artifact-cli", `"artifact-metadata","message-attachments","upload-id"`, nil},
		{"client without artifact-metadata", `"artifact-cli","message-attachments","upload-id"`, nil},
		{"new client, old box server", imageTestFeatures, []string{"message-attachments"}},
		{"new client, old service server", imageTestFeatures, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gates := 0
			ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { gates++; return nil })
			conn := &imageTestConnection{features: tc.features, server: tc.server, run: func([]string, *os.File, io.Writer, io.Writer) error {
				t.Fatal("a pair without upload IDs must not run")
				return nil
			}}
			authorized := 0
			result, err := executeChatImageUpload(ctx, "request1", input, p, room, conn, func() error { authorized++; return nil })
			if err != nil || result.Kind != chatImageNeedsUpgrade || result.RequestID != "request1" || conn.uploads != 0 || gates != 0 || authorized != 0 {
				t.Fatalf("refused before any effect as a typed result: %+v %v (gates %d)", result, err, gates)
			}
			if _, err := decodeChatImageResult(mustJSON(t, result), input, "request1"); err != nil {
				t.Fatal("the host accepts the refusal", err)
			}
		})
	}
}
