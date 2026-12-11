package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/internal/terminal"
	"github.com/leogr/yoloctl/internal/trigger"
)

func TestDeployedTriggerClientUsesPrivateController(t *testing.T) {
	executable := os.Getenv("YOLOCTL_TEST_TRIGGER_CLIENT")
	if executable == "" {
		t.Skip("set YOLOCTL_TEST_TRIGGER_CLIENT to the built yoloctl executable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	version, err := readTriggerFixtureVersion(ctx, executable, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: version, Space: "work", Generation: "fixture"}
	disk, source := agentbox.NewIdentity(), "trigger-source"
	uid, gid := os.Geteuid(), os.Getegid()
	if uid == 0 || gid == 0 {
		t.Skip("run the recording fixture with a non-root UID and GID")
	}

	view, err := terminal.New(3, 32, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = view.Close() }()
	if _, err := view.Write([]byte("READY")); err != nil {
		t.Fatal(err)
	}
	snapshot, err := view.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	replacement := newReplacementFixture(t)
	const commandOutput = "child-output-sentinel"
	const inputValue = "bound-input-sentinel"
	const expandedValue = "expanded-message-sentinel"
	var attached atomic.Int32
	var requestRead atomic.Bool
	const refusedEntry = "revoked-before-admission"
	const changedRunEntry = "changed-before-effect"
	const rawError = "raw-error-sentinel"
	var sawChat, sawAttach, sawExec, sawReceipt atomic.Bool
	server := &controller.Server{
		Hello: hello, DiskID: disk, Receipts: controller.Receipts{Dir: t.TempDir()},
		Operations: map[string]controller.Operation{
			"box.inventory": {BoxAllowed: true},
			"box.attach":    {BoxAllowed: true},
			"box.exec":      {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintBox},
			"box.recreate":  {BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintBox},
			"chat.status":   {BoxAllowed: true},
		},
		CheckPrincipal: func(ctx context.Context, p controller.Principal) error {
			if p.Box != source || !p.Trigger() {
				return errors.New("invalid fixture principal")
			}
			if controller.TriggerProofFrom(ctx).Entry == refusedEntry && requestRead.Load() {
				return fmt.Errorf("%s: %w", rawError, controller.TriggerEntryChanged)
			}
			return nil
		},
		Execute: func(ctx context.Context, p controller.Principal, req controller.Request, streams controller.Streams) (int, error) {
			switch req.Method {
			case "chat.status":
				sawChat.Store(true)
				return 0, json.NewEncoder(streams.Out).Encode(managedchat.Status{})
			case "box.inventory":
				state := exactBox(3, exactHolder, exactHolder)
				state.Name, state.Declaration = "peer", boxstate.DeclarationDeclared
				return 0, json.NewEncoder(streams.Out).Encode([]controllerBoxView{{
					State:  state,
					Config: &agentbox.Config{ID: agentbox.NewIdentity(), Agent: "claude", Account: expandedValue},
				}})
			case "box.attach":
				if streams.View == nil || !req.View {
					return 2, errors.New("expected framed session view")
				}
				if err := boxUseBootstrap(streams.View, snapshot); err != nil {
					return 2, err
				}
				attached.Add(1)
				defer attached.Add(-1)
				sawAttach.Store(true)
				select {
				case <-ctx.Done():
				case <-streams.Signals:
				}
				return 0, nil
			case "box.exec":
				if attached.Load() != 1 {
					return 2, errors.New("recipe closed the view before exec")
				}
				sawExec.Store(true)
				_, _ = io.WriteString(streams.Out, commandOutput)
				// Refuse before the effect gate. The recipe client must open its own
				// receipt while the independent terminal attachment is still open.
				return 2, errors.New("recording fixture refused before command dispatch")
			case "box.recreate":
				cmd := newAgentboxRecreateCmd()
				cmd.SetContext(ctx)
				cmd.SetIn(streams.In)
				cmd.SetErr(streams.Err)
				var err error
				if proof := controller.TriggerProofFrom(ctx); proof.Entry == changedRunEntry {
					err = checkTriggerSourceRun(proof, boxTarget{Present: true, Running: true})
					if err == nil {
						return 2, errors.New("fixture did not refuse a replaced source run")
					}
					err = fmt.Errorf("%s: %w", rawError, err)
				} else {
					err = recreateAgentbox(cmd, hello.Space, replacement.cfg.Name, false, false, true, nil)
				}
				refusal, ok := triggerWorkerRefusal(p, err)
				if !ok {
					return 2, errors.New("fixture did not produce the worker refusal")
				}
				record := slog.NewRecord(time.Now(), slog.LevelWarn, commandOutput, 0)
				record.AddAttrs(refusal)
				_ = streams.Log.Handle(ctx, record)
				return classifyError(err), err
			}
			return 2, errors.New("unexpected fixture request")
		},
	}

	named := recipe.Snapshot{Recipe: recipe.Item{Name: "probe", Raw: []byte(
		"version: 1\nscreens: {claude: sample}\nsteps:\n  - wait: {for: [ready]}\n  - exec: {run: [true]}\n",
	)}, Screens: map[string]recipe.Item{"screens/sample": {Name: "screens/sample", Raw: []byte(
		"version: 1\nscreens: {ready: {line: 'READY', kind: free}}\n",
	)}}}
	stop := func(name, reason string) *recipe.Snapshot {
		return &recipe.Snapshot{Recipe: recipe.Item{Name: name, Raw: []byte(
			"version: 1\ninputs: {target: {required: true}}\nsteps:\n  - stop: {outcome: needs_human, reason: '" + reason + "'}\n",
		)}}
	}
	for _, test := range []struct {
		argv     []string
		recipe   *recipe.Snapshot
		expected int
		outcome  controller.TriggerOutcome
		entry    string
	}{
		{[]string{"chat", "status", "--json"}, nil, 0, controller.TriggerOutcome{}, "probe"},
		{[]string{"box", "use", "peer", "screen"}, nil, 0, controller.TriggerOutcome{}, "probe"},
		{[]string{"recipe", "run", "probe", "peer"}, &named, exitUser, controller.TriggerOutcome{}, "probe"},
		{[]string{"box", "recreate", replacement.cfg.Name}, nil, exitUser, controller.TriggerOutcome{Refusal: controller.TriggerRecreateConfirmation}, "probe"},
		{[]string{"box", "recreate", replacement.cfg.Name}, nil, exitRuntime, controller.TriggerOutcome{Refusal: controller.TriggerEntryChanged}, refusedEntry},
		{[]string{"box", "recreate", replacement.cfg.Name}, nil, exitRuntime, controller.TriggerOutcome{Refusal: controller.TriggerRunChanged}, changedRunEntry},
		{[]string{"recipe", "run", "literal", "peer", "--input=target=" + inputValue},
			stop("literal", "Return to the agent prompt"), exitUser,
			controller.TriggerOutcome{Recipe: "needs_human", Step: "literal.yaml:4", LiteralReason: "Return to the agent prompt"}, "probe"},
		{[]string{"recipe", "run", "expanded", "peer", "--input=target=" + inputValue},
			stop("expanded", "Use ${input.target} in ${box.account}"), exitUser,
			controller.TriggerOutcome{Recipe: "needs_human", Step: "expanded.yaml:4"}, "probe"},
	} {
		proof := controller.TriggerProof{Invocation: agentbox.NewIdentity(), AttemptID: agentbox.NewIdentity(), Source: source, Entry: test.entry,
			Run:   container.Run{ID: "previous", StartedAt: "2026-01-02T03:04:05Z", PID: 50},
			Event: trigger.BoxStarted, Space: hello.Space, DiskID: disk, Generation: hello.Generation}
		server.BeginTriggerAttempt(proof, "originating-request")
		input := triggerClientInput{Hello: hello, DiskID: disk, Source: source, Entry: test.entry, Argv: test.argv, Recipe: test.recipe}
		result, err := runTriggerExecutable(ctx, executable, uid, gid, input, func(ctx context.Context, conn net.Conn) {
			server.ServeTriggerConn(ctx, &triggerFixtureConn{Conn: conn, observe: func(req controller.Request) {
				if test.entry == refusedEntry {
					requestRead.Store(true)
				}
				if req.Method == "control.status" && attached.Load() == 1 {
					sawReceipt.Store(true)
				}
			}}, proof)
		})
		if err != nil || result.Exit != test.expected {
			t.Fatalf("private client %s: result=%+v, err=%v", strings.Join(test.argv, " "), result, err)
		}
		server.FinishTriggerAttempt(proof, result.Exit, result.publicOutcome())
		receipt, err := server.Receipts.Read(proof.AttemptID)
		if err != nil || receipt.Trigger == nil || receipt.State != "complete" || receipt.Status != test.expected {
			t.Fatalf("saved trigger receipt = %+v, %v", receipt, err)
		}
		if test.outcome != (controller.TriggerOutcome{}) && receipt.Trigger.Outcome != test.outcome {
			t.Fatalf("saved trigger outcome = %+v, want %+v", receipt.Trigger.Outcome, test.outcome)
		}
		if test.entry == refusedEntry && len(receipt.Trigger.ChildIDs) != 0 {
			t.Fatalf("refused request produced a child: %+v", receipt.Trigger)
		}
		if test.argv[1] == "recreate" && test.entry != refusedEntry && len(receipt.Trigger.ChildIDs) != 1 {
			t.Fatalf("recreate admission was not linked: %+v", receipt.Trigger)
		}
		raw, err := json.Marshal(receipt)
		if err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{commandOutput, inputValue, expandedValue, rawError} {
			if bytes.Contains(raw, []byte(private)) {
				t.Fatalf("saved trigger receipt exposed %s: %s", private, raw)
			}
		}
	}
	if !sawChat.Load() || !sawAttach.Load() || !sawExec.Load() || !sawReceipt.Load() {
		t.Fatalf("private controller coverage: chat=%v attach=%v exec=%v receipt with view open=%v", sawChat.Load(), sawAttach.Load(), sawExec.Load(), sawReceipt.Load())
	}
}

func readTriggerFixtureVersion(ctx context.Context, exe, home string) (string, error) {
	command := exec.CommandContext(ctx, exe, "version", "--json")
	command.Env = []string{"HOME=" + home, "YOLOCTL_HOME=" + home}
	raw, err := command.Output()
	if err != nil {
		return "", err
	}
	var version struct{ Bundle string }
	if err := json.Unmarshal(raw, &version); err != nil {
		return "", err
	}
	if version.Bundle == "" {
		return "", errors.New("fixture executable returned no bundle identity")
	}
	return version.Bundle, nil
}

type triggerFixtureConn struct {
	net.Conn
	read    bytes.Buffer
	observe func(controller.Request)
}

func (c *triggerFixtureConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if c.observe == nil || n == 0 {
		return n, err
	}
	_, _ = c.read.Write(p[:n])
	for c.read.Len() >= 4 {
		length := int(binary.BigEndian.Uint32(c.read.Bytes()[:4]))
		if length > controller.MaxFrame || c.read.Len() < 4+length {
			break
		}
		frame := c.read.Next(4 + length)
		var msg controller.Frame
		if json.Unmarshal(frame[4:], &msg) == nil && msg.Type == "request" && msg.Request != nil {
			c.observe(*msg.Request)
			c.observe = nil
			break
		}
	}
	return n, err
}
