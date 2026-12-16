package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
)

func participationFixture() (*managedchat.Room, []boxstate.Box) {
	m := managedchat.Member{ID: managedchat.NewID(), BoxID: agentbox.NewIdentity(), Name: "peer"}
	r := &managedchat.Room{ID: managedchat.NewID(), Prepared: true, RuntimeEnabled: true, Server: managedchat.Box{Name: "chat"}, Members: []managedchat.Member{m}}
	boxes := []boxstate.Box{{Name: m.Name, Declaration: boxstate.DeclarationDeclared, Runtime: boxstate.RuntimeRunning,
		Config: &agentbox.Config{Name: m.Name, ID: m.BoxID, Space: "work"}, Container: &container.Container{Name: m.Name}}}
	return r, boxes
}

func TestChatParticipationRequiresCurrentEnrolledRuntime(t *testing.T) {
	r, boxes := participationFixture()
	if cfg, member, err := resolveChatParticipant(r, boxes, "peer"); err != nil || cfg.ID != member.BoxID || member.ID != r.Members[0].ID {
		t.Fatal(cfg, member, err)
	}
	for name, change := range map[string]func(*managedchat.Room, []boxstate.Box){
		"unprepared":  func(r *managedchat.Room, _ []boxstate.Box) { r.Prepared = false },
		"dormant":     func(r *managedchat.Room, _ []boxstate.Box) { r.RuntimeEnabled = false },
		"revoked":     func(r *managedchat.Room, _ []boxstate.Box) { r.Members[0].Revoked = true },
		"reused-name": func(_ *managedchat.Room, b []boxstate.Box) { b[0].Config.ID = agentbox.NewIdentity() },
		"unknown":     func(_ *managedchat.Room, b []boxstate.Box) { b[0].Runtime = boxstate.RuntimeUnknown },
		"stopped":     func(_ *managedchat.Room, b []boxstate.Box) { b[0].Runtime = boxstate.RuntimeStopped },
		"missing": func(_ *managedchat.Room, b []boxstate.Box) {
			b[0].Runtime = boxstate.RuntimeMissing
			b[0].Container = nil
		},
		"invalid":      func(_ *managedchat.Room, b []boxstate.Box) { b[0].Declaration = boxstate.DeclarationInvalid },
		"no-container": func(_ *managedchat.Room, b []boxstate.Box) { b[0].Container = nil },
	} {
		t.Run(name, func(t *testing.T) {
			r, boxes := participationFixture()
			change(r, boxes)
			if _, _, err := resolveChatParticipant(r, boxes, "peer"); err == nil {
				t.Fatal("unsafe participant accepted")
			}
		})
	}
	for _, name := range []string{"chat", "absent"} {
		if _, _, err := resolveChatParticipant(r, boxes, name); err == nil {
			t.Fatal("server or absent participant accepted", name)
		}
	}
}

func TestChatParticipationConfinedArgumentsAndSeparateDiagnostics(t *testing.T) {
	for _, action := range []string{"connect", "disconnect"} {
		t.Run(action, func(t *testing.T) {
			cfg := &agentbox.Config{Name: "peer"}
			result := chatParticipationResult{Box: cfg.Name, Client: "-space", Action: action}
			var diagnostics bytes.Buffer
			var calls [][]string
			exec := func(_ context.Context, got *agentbox.Config, argv []string, in *os.File, out, notice io.Writer) error {
				if got != cfg || in != nil {
					t.Fatal("participant or stdin substituted")
				}
				calls = append(calls, argv)
				if argv[1] == "features" {
					_, err := io.WriteString(out, `{"protocol":1,"features":["client-unix","named-multiline","client-presence"]}`)
					return err
				}
				if _, err := io.WriteString(out, "AIRC acknowledgment\n"); err != nil {
					return err
				}
				_, err := io.WriteString(notice, "AIRC diagnostic\n")
				return err
			}
			configPath := managedchat.MemberDataMount + "/" + managedchat.ClientConfigFile
			stateDir := managedchat.ClientDataMount + "/member-store"
			if err := executeChatParticipation(t.Context(), cfg, result, configPath, stateDir, exec, &diagnostics); err != nil {
				t.Fatal(err)
			}
			// Both actions name the box-local store the image launcher uses.
			want := []string{"/usr/local/bin/airc", action, "--state-dir", stateDir}
			if action == "connect" {
				want = append(want, "--config", configPath)
			}
			want = append(want, "--", result.Client)
			if len(calls) != 2 || !reflect.DeepEqual(calls[1], want) || !strings.Contains(diagnostics.String(), "acknowledgment") || !strings.Contains(diagnostics.String(), "diagnostic") {
				t.Fatal(calls, diagnostics.String())
			}
		})
	}
}

func TestChatParticipationFailuresDoNotReplay(t *testing.T) {
	for _, failure := range []string{"probe", "probe-notice", "unsupported", "action", "oversize", "notice"} {
		t.Run(failure, func(t *testing.T) {
			calls := 0
			exec := func(_ context.Context, _ *agentbox.Config, argv []string, _ *os.File, out, notice io.Writer) error {
				calls++
				if argv[1] == "features" {
					if failure == "probe" {
						return errors.New("probe failed")
					}
					if failure == "probe-notice" {
						_, err := io.WriteString(notice, strings.Repeat("x", managedchat.ControlLimit+1))
						return err
					}
					if failure == "unsupported" {
						_, err := io.WriteString(out, `{"protocol":1,"features":[]}`)
						return err
					}
					_, err := io.WriteString(out, `{"protocol":1,"features":["client-unix","named-multiline","client-presence"]}`)
					return err
				}
				if failure == "oversize" {
					_, err := io.WriteString(out, strings.Repeat("x", managedchat.ControlLimit+1))
					return err
				}
				if failure == "notice" {
					_, err := io.WriteString(notice, strings.Repeat("x", managedchat.ControlLimit+1))
					return err
				}
				return errors.New("reply lost")
			}
			result := chatParticipationResult{Box: "peer", Client: "space", Action: "connect"}
			if err := executeChatParticipation(t.Context(), &agentbox.Config{Name: "peer"}, result,
				managedchat.MemberDataMount+"/"+managedchat.ClientConfigFile, managedchat.ClientDataMount+"/member-store", exec, io.Discard); err == nil {
				t.Fatal("failure claimed success")
			}
			want := 2
			if failure == "probe" || failure == "probe-notice" || failure == "unsupported" {
				want = 1
			}
			if calls != want {
				t.Fatal("action was replayed", calls)
			}
		})
	}
}

func TestChatParticipationRejectsUntypedOrUnsafeRequestsBeforeRuntime(t *testing.T) {
	for _, name := range []string{"", "../peer", "space/name", "two names", "$(read-secret)", strings.Repeat("x", 33), "é"} {
		if validateChatParticipationRequest(chatParticipationRequest{Box: "peer", Client: name}) == nil {
			t.Fatal("invalid named client accepted", name)
		}
	}
	for _, req := range []controller.Request{
		{Args: []string{"peer"}}, {Flags: map[string][]string{"config": {"/private"}}}, {Terminal: true}, {View: true},
		{Payload: []byte(`{"box":"peer","client":"space","config":"/private"}`)},
		{Payload: []byte(`{"box":"peer","client":"space"} {}`)},
	} {
		req.Method = "chat.connect"
		var out bytes.Buffer
		if handled, err := runControllerChatParticipation(t.Context(), req, &out, io.Discard); !handled || err == nil || out.Len() != 0 {
			t.Fatal("unsafe request reached runtime or emitted success", handled, err, out.String())
		}
	}
}

// P1: a start connects only an active enrolled participant; the room server,
// an ordinary box and a revoked member have nothing to connect.
func TestChatStartConnectsOnlyActiveParticipants(t *testing.T) {
	r, _ := participationFixture()
	if !chatStartParticipant(r, "peer") {
		t.Fatal("an enrolled participant was skipped")
	}
	for _, name := range []string{"chat", "ordinary"} {
		if chatStartParticipant(r, name) {
			t.Fatalf("%s was treated as a participant", name)
		}
	}
	r.Members[0].Revoked = true
	if chatStartParticipant(r, "peer") || chatStartParticipant(nil, "peer") {
		t.Fatal("a revoked member or an absent room was treated as a participant")
	}
}

// P1: a failed start connect shows the service's own reason once; only a
// room that did not answer adds the explicit connect command for later.
func TestChatStartConnectWarningKeepsTheServiceRemedy(t *testing.T) {
	cfg := &agentbox.Config{Name: "peer", Space: "work"}
	if got := startChatConnectWarning(cfg, nil); got != "" {
		t.Fatalf("success warned: %q", got)
	}
	if got := startChatConnectWarning(cfg, errNotChatParticipant); got != "" {
		t.Fatalf("an ordinary box warned: %q", got)
	}
	unanswered := startChatConnectWarning(cfg, chatRoomUnanswered{errors.New("dial unix: connection refused")})
	if !strings.Contains(unanswered, "did not answer") || !strings.Contains(unanswered, "connection refused") ||
		!strings.HasSuffix(unanswered, "run yoloctl chat connect peer --space work") {
		t.Fatalf("unanswered room warning = %q", unanswered)
	}
	for _, reason := range []string{
		"participant binds are not ready; inspect chat status and explicitly recreate the box if needed: missing",
		"managed server is absent; run chat ensure explicitly",
	} {
		got := startChatConnectWarning(cfg, errors.New(reason))
		if !strings.HasSuffix(got, reason) || strings.Contains(got, "chat connect") {
			t.Fatalf("warning for %q = %q", reason, got)
		}
	}
}

// P1: at a start, a connect AIRC refused because the client is already
// connected is the wanted state. Only AIRC's own answer decides: no answer
// leaves the client's state unknown.
func TestChatStartReadsTheClientStatusOnce(t *testing.T) {
	cfg := &agentbox.Config{Name: "peer", Space: "work"}
	for _, c := range []struct {
		status string
		err    error
		want   chatClientState
	}{
		{"connected; peer(acct); epoch=e; unread=0\n", nil, chatClientIsConnected},
		{"! session space is stopped; run airc connect space --config FILE. No request was sent.\n", errors.New("exit status 1"), chatClientIsStopped},
		{"stopped; peer(acct); epoch=e; unread=5\nexplicitly disconnected\n", nil, chatClientIsStopped},
		{"", errors.New("dial unix: connection refused"), chatClientUnknown},
		{"connected; peer(acct)\n", errors.New("connection reset"), chatClientUnknown},
	} {
		var argv []string
		calls := 0
		exec := func(_ context.Context, _ *agentbox.Config, a []string, _ *os.File, out, _ io.Writer) error {
			argv, calls = a, calls+1
			_, _ = io.WriteString(out, c.status)
			return c.err
		}
		stateDir := managedchat.ClientDataMount + "/member-store"
		if got := chatClientStatus(t.Context(), cfg, "space", stateDir, exec); got != c.want || calls != 1 {
			t.Fatalf("status %q, %v: state = %v after %d reads", c.status, c.err, got, calls)
		}
		if !reflect.DeepEqual(argv, []string{"/usr/local/bin/airc", "status", "--state-dir", stateDir, "--", "space"}) {
			t.Fatalf("status argv = %q", argv)
		}
	}
	warning := startChatConnectWarning(cfg, chatConnectUncertain{chatClientUnacknowledged{errors.New("named client connect was not acknowledged; inspect its AIRC status before another action: lost")}})
	if !strings.Contains(warning, "whether its chat client \"space\" connected is unknown") ||
		!strings.HasSuffix(warning, "inspect airc status space in the box before another action") || strings.Contains(warning, "is not connected") {
		t.Fatalf("uncertain warning = %q", warning)
	}
}

// P1: an actual creation or replacement through the managed reconcile gets
// one connect; a no-op and a chat command's own recreation get none.
func TestManagedReconcileConnectsOnlyAnActualCreation(t *testing.T) {
	saved := connectStartedChatParticipantFn
	t.Cleanup(func() { connectStartedChatParticipantFn = saved })
	calls := 0
	connectStartedChatParticipantFn = func(context.Context, *agentbox.Config, io.Writer) { calls++ }
	cfg := &agentbox.Config{Name: "peer", Space: "work"}
	forwards := []agentbox.Port{{Published: 8080, Target: 80}}
	for name, c := range map[string]struct {
		ctx    context.Context
		result agentbox.ReconcileResult
		want   int
	}{
		"created":       {t.Context(), agentbox.ReconcileResult{ContainerCreated: true}, 1},
		"recreated":     {t.Context(), agentbox.ReconcileResult{ContainerRecreated: true}, 1},
		"restarted":     {t.Context(), agentbox.ReconcileResult{ContainerRestarted: true}, 1},
		"no-op":         {t.Context(), agentbox.ReconcileResult{}, 0},
		"forwards only": {t.Context(), agentbox.ReconcileResult{PortForwardsAdded: forwards}, 0},
		"chat recreate": {agentbox.WithChatRecreate(t.Context()), agentbox.ReconcileResult{ContainerRecreated: true}, 0},
	} {
		calls = 0
		if err := settleManagedReconcile(c.ctx, nil, nil, cfg, c.result, io.Discard); err != nil {
			t.Fatal(err)
		}
		if calls != c.want {
			t.Fatalf("%s: %d connects, want %d", name, calls, c.want)
		}
	}
}

// P1: a stopped box-backed server's own reason reaches the start warning
// with chat ensure; other server errors keep their text.
func TestChatStartStoppedServerGetsChatEnsure(t *testing.T) {
	cfg := &agentbox.Config{Name: "peer", Space: "work"}
	stopped := serverControlRemedy("work", &container.Details{Running: false}, errors.New("managed server container is stopped"))
	warning := startChatConnectWarning(cfg, stopped)
	if !strings.HasSuffix(warning, "is not connected: managed server container is stopped; run yoloctl chat ensure --space work") {
		t.Fatalf("stopped server warning = %q", warning)
	}
	other := errors.New("participant binds differ")
	if got := serverControlRemedy("work", &container.Details{Running: true}, other); got != other {
		t.Fatalf("a running server's error changed: %v", got)
	}
}
