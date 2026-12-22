package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/spf13/cobra"
)

// A real pending ID, read through the same status reader the recipe uses,
// stops new-session at capture: no restart, no /new, no listener request.
func TestNewSessionPendingBatchStopsBeforeSwitchOrRestart(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	previous := controllerTargetForCommand
	t.Cleanup(func() { controllerTargetForCommand = previous })
	const pending = "7e9f4b0d-505d-497b-8547-86c2f887dca6"
	for _, tc := range []struct {
		agent              string
		restart, unmanaged bool
		inputs             []string // only the Codex thread read before capture
	}{
		{agent: "pi"},
		{agent: "pi", unmanaged: true},
		{agent: "pi", restart: true},
		{agent: "codex", restart: true, inputs: []string{"/status", "\r", "\x1b[D", "\x1b"}},
		{agent: "codex", inputs: []string{"/status", "\r", "\x1b[D", "\x1b"}},
		{agent: "codex", unmanaged: true, inputs: []string{"/status", "\r", "\x1b[D", "\x1b"}},
	} {
		name := tc.agent
		if tc.restart {
			name += " copy after role restart"
		}
		if tc.unmanaged {
			name += " unmanaged with saved keep"
		}
		t.Run(name, func(t *testing.T) {
			gen := uint64(3)
			at := time.Now().UTC()
			fixture := newArmRecipeFixture(t, tc.agent)
			box := exactBox(gen, exactHolder, exactHolder)
			box.Config = &agentbox.Config{Name: box.Name, Agent: tc.agent, Account: "agent-account", Role: "coordinator", ID: agentbox.NewIdentity()}
			box.Conversation.Provider, box.Conversation.Tracked = tc.agent, true
			box.Conversation.Launch.Kind = agentsession.KindLearn
			box.Declaration = boxstate.DeclarationDeclared
			membership := managedchat.NewID()
			account, err := managedchat.AuthAccount(membership)
			if err != nil {
				t.Fatal(err)
			}
			room := managedchat.Status{Room: &managedchat.Room{ID: managedchat.NewID()},
				Members: []managedchat.MemberStatus{{ID: membership, BoxID: box.Config.ID, Name: box.Name, Bound: true}}}
			if tc.restart {
				restartedRecipeListener(t, &box, room.Room.ID, membership)
			}
			if tc.unmanaged {
				box.Session.LaunchPolicy = agentbox.AgentSessionUnmanaged
				box.Session.LaunchToken = strings.Repeat("a", 32)
				box.Session.Tracked = false
			}
			since := at.Add(-time.Minute)
			statusReads := 0
			var unexpected []string
			controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
				return controllerTarget{Space: "dev", Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
					switch req.Method {
					case "box.inventory":
						view := controllerBoxView{State: box, Config: box.Config, RecipeReadAt: at, RecipeSelector: untrackedRecipeSelector(box)}
						conversation := *box.Conversation
						conversation.Current = &agentsession.CurrentView{ID: armFixtureID, Generation: gen, At: at}
						conversation.Observed = &agentsession.ObservedView{Generation: gen, Live: "current", Health: string(observe.HealthOK),
							State: &agentsession.StateView{Kind: "idle"}}
						view.State.Conversation = &conversation
						if tc.agent == "pi" {
							view.PiRecipe = &observe.PiRecipeEvidence{Session: "foreground-fingerprint", StartedAt: at, NewSessionReady: true,
								ListenerPID: 29, ListenerSince: since}
						}
						return json.NewEncoder(streams.Out).Encode([]controllerBoxView{view})
					case "chat.status":
						return json.NewEncoder(streams.Out).Encode(room)
					case "box.attach":
						if tc.unmanaged && !slices.Equal(req.Flags[recipeDeclarationFlag], []string{box.Config.ID + ":" + untrackedRecipeSelector(box)}) {
							return fmt.Errorf("untracked attachment did not match the live launch")
						}
						return fixture.serve(streams)
					case "box.exec":
						var body string
						switch {
						case slices.Equal(req.Args[1:], []string{"airc", "status", "space"}):
							statusReads++
							at := since.Format(time.RFC3339Nano)
							body = fmt.Sprintf("connected; writer(%s); epoch=fixture; unread=0\nconnected; no automatic reconnect or resend\n"+
								"delivery: cursor=7 pending=%s since=%s events=8..10 last=none\nwaiter: none\n"+
								"delivery consumer: subscribe pid=29 since=%s last_request=%s wake=messages max-bytes=8192 wrap=off min-interval=0\n",
								account, pending, at, at, at)
						case slices.Equal(req.Args[1:], []string{features.AgentNewSessionListener, "ready", tc.agent}):
						case slices.Equal(req.Args[1:], []string{features.AgentNewSessionListener, "inspect", tc.agent, "29", "messages", armFixtureID}):
							body = "1000\n"
						default:
							unexpected = append(unexpected, fmt.Sprint(req.Args))
							return fmt.Errorf("unexpected exec %+v", req)
						}
						_, _ = io.WriteString(streams.Out, body)
						record := slog.NewRecord(at, slog.LevelDebug, "Remote command exited", 0)
						record.AddAttrs(slog.Int(ExecExitStatusKey, 0))
						return streams.Log.Handle(ctx, record)
					}
					unexpected = append(unexpected, req.Method)
					return fmt.Errorf("unexpected request %s", req.Method)
				}}, nil
			}
			cmd := newRecipeCmd()
			cmd.SilenceUsage, cmd.SilenceErrors = true, true
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd.SetContext(ctx)
			out, _, err := execCmd(t, cmd, "", "run", "new-session", box.Name, "--json")
			var result recipe.Result
			if jsonErr := json.Unmarshal([]byte(out), &result); jsonErr != nil || err == nil {
				t.Fatalf("recipe: %v %v\n%s", err, jsonErr, out)
			}
			const reason = "A delivery is pending on space. Review that batch in the original conversation using the installed AIRC recovery procedure."
			if result.Outcome != recipe.OutcomeNeedsHuman || result.Reason != reason || statusReads == 0 ||
				!slices.Equal(fixture.inputs, tc.inputs) || len(unexpected) != 0 {
				t.Fatalf("result = %+v, input = %q, status reads = %d, unexpected = %q", result, fixture.inputs, statusReads, unexpected)
			}
		})
	}
}
