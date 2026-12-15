package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/spf13/cobra"
)

func enrollConnectFixture() managedchat.Status {
	member := managedchat.Member{Name: "peer", ID: managedchat.NewID(), BoxID: agentbox.NewIdentity()}
	return managedchat.Status{Room: &managedchat.Room{ID: managedchat.NewID(), Channel: "#space", Server: managedchat.Box{Name: "chat"}, Generation: 7, Members: []managedchat.Member{member}}}
}

// Keep actual public Cobra parsing, guards and command definitions; substitute
// only the typed RPC boundary. These tests do not operate a box or chat client.
func enrollConnectCLI(t *testing.T, args []string, call chatControllerCaller) (*bytes.Buffer, error) {
	t.Helper()
	root := newClientRootCmd()
	root.SilenceErrors, root.SilenceUsage = true, true
	cmd, _, err := root.Find([]string{"chat", "enroll"})
	if err != nil {
		t.Fatal(err)
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return runChatEnrollCommand(cmd, args[0], call)
	}
	guardOperatorCommands(root)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SetArgs(append([]string{"chat", "enroll"}, args...))
	err = root.ExecuteContext(t.Context())
	return &out, err
}

func TestChatEnrollConnectRejectsOptionsBeforeMutation(t *testing.T) {
	stubOperatorClient(t, nil)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, args := range [][]string{
		{"peer", "--client", "space"}, {"peer", "--connect=false", "--client", "space"},
		{"peer", "--connect", "--client="}, {"peer", "--connect", "--client", "../other"},
		{"peer", "--connect", "--client", "two names"}, {"peer", "--connect", "--client", "é"},
		{"peer", "--connect", "--client", strings.Repeat("x", 33)},
		{"../peer", "--connect"}, {"peer", "--connect", "--unknown"},
		{"peer", "--connect", "--generation", "invalid"}, {"peer", "--connect", "--recreate=invalid"},
		{"--connect"}, {"peer", "other", "--connect"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			calls := 0
			_, err := enrollConnectCLI(t, args, func(context.Context, *cobra.Command, string, any, any) error {
				calls++
				return nil
			})
			if err == nil || calls != 0 {
				t.Fatal("invalid options reached a mutation", calls, err)
			}
		})
	}
}

func TestChatEnrollConnectSequencesExistingTypedOperations(t *testing.T) {
	stubOperatorClient(t, nil)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, client := range []string{"space", "-review"} {
		t.Run(client, func(t *testing.T) {
			var methods []string
			out, err := enrollConnectCLI(t, []string{"peer", "--connect", "--client=" + client, "--generation=7", "--recreate", "--json"}, func(_ context.Context, _ *cobra.Command, method string, input any, result any) error {
				methods = append(methods, method)
				switch method {
				case "chat.enroll":
					if input != (chatEnrollmentRequest{chatRuntimeRequest: chatRuntimeRequest{Box: "peer", Generation: 7, Recreate: true}, ExplicitConnect: true}) {
						t.Fatal("enrollment payload changed", input)
					}
					result.(*chatEnrollmentResponse).Status = enrollConnectFixture()
				case "chat.connect":
					if input != (chatParticipationRequest{Box: "peer", Client: client}) {
						t.Fatal("connect payload widened", input)
					}
					*result.(*chatParticipationResult) = chatParticipationResult{Box: "peer", Client: client, Action: "connect"}
				default:
					t.Fatal("unexpected controller method", method)
				}
				return nil
			})
			if err != nil || !reflect.DeepEqual(methods, []string{"chat.enroll", "chat.connect"}) {
				t.Fatal(methods, err)
			}
			var got chatEnrollConnectResult
			decoder := json.NewDecoder(out)
			if err := decoder.Decode(&got); err != nil || got.Enrollment.Room == nil || got.Connection == nil || got.Connection.Client != client || got.ConnectionError != "" {
				t.Fatal(got, err)
			}
			if err := decoder.Decode(new(any)); err != io.EOF {
				t.Fatal("--json emitted more than one result", err)
			}
		})
	}
}

func TestChatEnrollConnectFailureNeverConnectsOrReplays(t *testing.T) {
	stubOperatorClient(t, nil)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	failed := errors.New("enrollment application failed")
	for _, failure := range []error{failed, &controller.OutcomeUnknown{ID: "request", Cause: failed}} {
		calls := 0
		out, err := enrollConnectCLI(t, []string{"peer", "--connect"}, func(_ context.Context, _ *cobra.Command, method string, _, _ any) error {
			calls++
			if method != "chat.enroll" {
				t.Fatal("failed enrollment reached connect", method)
			}
			return failure
		})
		if !errors.Is(err, failure) || calls != 1 || out.Len() != 0 {
			t.Fatal("enrollment failure replayed or reported success", calls, err, out.String())
		}
	}
}

func TestChatEnrollConnectReportsPartialSuccessWithoutUndoOrRetry(t *testing.T) {
	stubOperatorClient(t, nil)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	failed := errors.New("connection refused")
	for _, failure := range []error{failed, &controller.OutcomeUnknown{ID: "connect-request", Cause: failed}} {
		for _, jsonOutput := range []bool{false, true} {
			var methods []string
			enrolled := false
			args := []string{"peer", "--connect"}
			if jsonOutput {
				args = append(args, "--json")
			}
			out, err := enrollConnectCLI(t, args, func(_ context.Context, _ *cobra.Command, method string, _ any, result any) error {
				methods = append(methods, method)
				if method == "chat.enroll" {
					enrolled = true
					result.(*chatEnrollmentResponse).Status = enrollConnectFixture()
					return nil
				}
				return failure
			})
			if !errors.Is(err, failure) || !enrolled || !reflect.DeepEqual(methods, []string{"chat.enroll", "chat.connect"}) || !strings.Contains(err.Error(), "Box peer is enrolled.") {
				t.Fatal("partial success lost, rolled back or retried", methods, err)
			}
			if jsonOutput {
				var result chatEnrollConnectResult
				if json.Unmarshal(out.Bytes(), &result) != nil || result.Enrollment.Room == nil || result.Connection != nil || result.ConnectionError == "" {
					t.Fatal("JSON omitted known partial success", out.String())
				}
			} else if !strings.Contains(out.String(), "#space on chat") {
				t.Fatal("enrollment observation lost on connection failure", out.String())
			}
		}
	}
}

func TestChatEnrollConnectUsesOperatorRoutingAndSelfRecreateGuard(t *testing.T) {
	stubOperatorClient(t, &controller.OperatorClient{Space: "work", Generation: "current"})
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var methods []string
	_, err := enrollConnectCLI(t, []string{"peer", "--connect"}, func(ctx context.Context, cmd *cobra.Command, method string, _ any, result any) error {
		target, err := selectControllerTarget(ctx, cmd)
		if err != nil || !target.Operator || target.Space != "work" || !operatorChatMethod(method) {
			t.Fatal("shortcut bypassed same-space operator route", target, method, err)
		}
		methods = append(methods, method)
		if method == "chat.enroll" {
			result.(*chatEnrollmentResponse).Status = enrollConnectFixture()
		} else {
			*result.(*chatParticipationResult) = chatParticipationResult{Box: "peer", Client: "space", Action: "connect"}
		}
		return nil
	})
	if err != nil || !reflect.DeepEqual(methods, []string{"chat.enroll", "chat.connect"}) {
		t.Fatal(methods, err)
	}
	calls := 0
	_, err = enrollConnectCLI(t, []string{"caller", "--connect", "--recreate"}, func(_ context.Context, _ *cobra.Command, method string, input any, _ any) error {
		calls++
		return validateOperatorChatRuntime(controller.Principal{Box: "caller", Incarnation: "live"}, method, input.(chatEnrollmentRequest).chatRuntimeRequest, nil)
	})
	if err == nil || !strings.Contains(err.Error(), "cannot recreate the calling operator") || calls != 1 {
		t.Fatal("self-recreate guard changed or reached connect", calls, err)
	}
}

func TestChatEnrollConnectRequiresActiveEnrollmentAcknowledgment(t *testing.T) {
	stubOperatorClient(t, nil)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, change := range []func(*managedchat.Status){
		func(s *managedchat.Status) { s.Room = nil },
		func(s *managedchat.Status) { s.Room.Members[0].Revoked = true },
		func(s *managedchat.Status) { s.Room.Members[0].Name = "other" },
		func(s *managedchat.Status) { s.Room.Members[0].BoxID = "" },
	} {
		calls := 0
		_, err := enrollConnectCLI(t, []string{"peer", "--connect"}, func(_ context.Context, _ *cobra.Command, _ string, _ any, result any) error {
			calls++
			s := enrollConnectFixture()
			change(&s)
			result.(*chatEnrollmentResponse).Status = s
			return nil
		})
		if err == nil || calls != 1 {
			t.Fatal("invalid enrollment acknowledgment triggered connect", calls, err)
		}
	}
}

func TestChatEnrollConnectLeavesPlainEnrollmentOutputCompatible(t *testing.T) {
	stubOperatorClient(t, nil)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	calls := 0
	out, err := enrollConnectCLI(t, []string{"peer", "--json"}, func(_ context.Context, _ *cobra.Command, method string, _ any, result any) error {
		calls++
		if method != "chat.enroll" {
			t.Fatal(method)
		}
		result.(*chatEnrollmentResponse).Status = enrollConnectFixture()
		return nil
	})
	var status managedchat.Status
	if err != nil || calls != 1 || json.Unmarshal(out.Bytes(), &status) != nil || status.Room == nil {
		t.Fatal("plain enroll changed shape or gained a connection", calls, err, out.String())
	}
}

func TestChatEnrollConnectStartsOnlyTheAcknowledgedAllocation(t *testing.T) {
	stubOperatorClient(t, nil)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, mode := range []string{"space", "custom", "unanswered", "changed membership", "wrong connection", "session failed"} {
		t.Run(mode, func(t *testing.T) {
			status := enrollConnectFixture()
			status.Room.DiskID = managedchat.NewID()
			member := status.Room.Members[0]
			target := chatEnrollmentSessionTarget{Space: "work", DiskID: status.Room.DiskID, RoomID: status.Room.ID, MemberID: member.ID, BoxID: member.BoxID, Box: member.Name,
				Run: container.Run{ID: strings.Repeat("a", 64), StartedAt: "first-run", PID: 42}}
			client := "space"
			if mode == "custom" {
				client = "-review"
			}
			var methods []string
			refusal := errors.New("session step failed")
			old := startEnrolledAgentFn
			t.Cleanup(func() { startEnrolledAgentFn = old })
			startEnrolledAgentFn = func(_ context.Context, _ *cobra.Command, got chatEnrollmentSessionTarget) error {
				methods = append(methods, "box.start")
				if got != target {
					t.Fatalf("session used a different target: %+v", got)
				}
				if mode == "session failed" {
					return refusal
				}
				return nil
			}
			out, err := enrollConnectCLI(t, []string{"peer", "--connect", "--client=" + client, "--recreate", "--json"}, func(_ context.Context, _ *cobra.Command, method string, input any, reply any) error {
				methods = append(methods, method)
				switch method {
				case "chat.enroll":
					if !input.(chatEnrollmentRequest).ExplicitConnect {
						t.Fatal("explicit connect intent was lost")
					}
					if mode == "changed membership" {
						status.Room.Members[0].ID = managedchat.NewID()
					}
					*reply.(*chatEnrollmentResponse) = chatEnrollmentResponse{Status: status, SessionTarget: &target}
				case "chat.connect":
					got := input.(chatParticipationRequest)
					if got.Client != client || got.SessionTarget == nil || *got.SessionTarget != target {
						t.Fatalf("connect lost its named client or target: %+v", got)
					}
					if mode == "unanswered" {
						return &controller.OutcomeUnknown{ID: "connect-receipt", Cause: errors.New("lost reply")}
					}
					response := chatParticipationResult{Box: target.Box, BoxID: target.BoxID, MemberID: target.MemberID, RoomID: target.RoomID, Client: client, Action: "connect"}
					if mode == "wrong connection" {
						response.MemberID = managedchat.NewID()
					}
					*reply.(*chatParticipationResult) = response
				default:
					t.Fatal(method)
				}
				return nil
			})
			want := []string{"chat.enroll", "chat.connect", "box.start"}
			switch mode {
			case "changed membership":
				want = want[:1]
			case "unanswered", "wrong connection":
				want = want[:2]
			}
			if !reflect.DeepEqual(methods, want) || (err == nil) != (mode == "space" || mode == "custom") {
				t.Fatalf("methods=%v error=%v", methods, err)
			}
			if mode == "session failed" {
				var acknowledged chatEnrollConnectResult
				if !errors.Is(err, refusal) || json.Unmarshal(out.Bytes(), &acknowledged) != nil ||
					acknowledged.Connection == nil || acknowledged.Connection.MemberID != member.ID ||
					strings.Contains(out.String(), "session_target") {
					t.Fatalf("acknowledged connection was lost: %v %s", err, out)
				}
			}
			if mode == "unanswered" && (!strings.Contains(err.Error(), "No session was requested.") || !strings.Contains(err.Error(), "connect-receipt")) {
				t.Fatalf("missing connection uncertainty: %v", err)
			}
		})
	}
}
