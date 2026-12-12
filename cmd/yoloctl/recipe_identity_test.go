package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/spf13/cobra"
)

func TestRecipeRunOnBoxWithoutDeclarationID(t *testing.T) {
	oldTarget, oldResolve := controllerTargetForCommand, resolveChatSessionBox
	t.Cleanup(func() {
		controllerTargetForCommand, resolveChatSessionBox = oldTarget, oldResolve
	})
	const private = "private-recipe-account-sentinel"
	const fixtureAttach = "fixture reached the verified holder"
	const attach = "From the host, run yoloctl box attach coder --space dev"
	const inspect = "Inspect the current session with yoloctl box session coder --space dev."
	for _, tt := range []struct {
		name, agent, recipeName       string
		untracked, replaced, attaches bool
		wantOutcome, wantReason       string
		wantRemedy                    string
	}{
		{name: "tracked Pi", agent: "pi", attaches: true, wantOutcome: "unconfirmed", wantReason: fixtureAttach, wantRemedy: inspect},
		{name: "tracked Pi new-session", agent: "pi", recipeName: "new-session", wantOutcome: "unconfirmed", wantReason: "managed new-session needs a declaration ID", wantRemedy: attach + " and use the agent's native new-conversation action."},
		{name: "tracked Claude", agent: "claude", attaches: true, wantOutcome: "unconfirmed", wantReason: fixtureAttach, wantRemedy: inspect},
		{name: "first-prompt OpenCode", agent: "opencode", attaches: true, wantOutcome: "unconfirmed", wantReason: fixtureAttach, wantRemedy: inspect},
		{name: "holder replaced after inventory", agent: "claude", replaced: true, attaches: true, wantOutcome: recipe.OutcomeNoRunningSession, wantReason: "session changed", wantRemedy: inspect},
		{name: "untracked Claude", agent: "claude", untracked: true, wantOutcome: "unconfirmed", wantReason: "has no managed launch identity"},
		{name: "Pi without an attachment identity", agent: "pi", untracked: true, wantOutcome: "unconfirmed", wantReason: "Pi's recipe attachment needs a declaration ID", wantRemedy: attach + " and do the task in Pi."},
		{name: "Pi compact without an attachment identity", agent: "pi", recipeName: "compact", untracked: true, wantOutcome: "unconfirmed", wantReason: "Pi's recipe attachment needs a declaration ID", wantRemedy: attach + " and use Pi's native /compact."},
		{name: "new-session with ordinary airc storage", agent: "codex", recipeName: "new-session", wantOutcome: "unconfirmed", wantReason: "managed new-session needs a declaration ID", wantRemedy: attach + " and use the agent's native new-conversation action."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			box := exactBox(3, exactHolder, exactHolder)
			box.Config = &agentbox.Config{Name: box.Name, Space: "dev", Agent: tt.agent, Account: private}
			box.Declaration = boxstate.DeclarationDeclared
			if tt.agent == "opencode" {
				box.Conversation.Provider, box.Conversation.Tracked = "opencode", true
				box.Conversation.Note = "OpenCode remembers the selected conversation after an accepted prompt"
				box.Conversation.Launch.Kind = agentsession.KindLearn
			}
			if tt.agent == "pi" && !tt.untracked {
				box.Conversation.Provider, box.Conversation.Tracked = "pi", true
			}
			if tt.untracked {
				box.Conversation = nil
			}
			name := tt.recipeName
			if name == "" {
				name = "screen-proof"
			} else {
				box.Config.DataMounts = boxdata.Declarations{"airc": boxdata.ReadWrite}
			}
			snapshot := recipe.Snapshot{Recipe: recipe.Item{Name: name, Source: recipe.SourceCustom, Raw: []byte(
				"version: 1\nscreens: {claude: claude, opencode: opencode-1.19.6, pi: pi-1.9}\nsteps:\n  - wait: {for: prompt_empty}\n",
			)}}
			if tt.recipeName != "" {
				var err error
				snapshot, err = recipe.NamedSnapshot(t.TempDir(), name, 1<<20)
				if err != nil {
					t.Fatal(err)
				}
			}
			worker := box
			if tt.replaced {
				worker.Session.Holder = "replacement"
			}
			resolveChatSessionBox = func(context.Context, string, string) (boxstate.Box, error) {
				return worker, nil
			}

			var requests []string
			controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
				return controllerTarget{Operator: true, Space: "dev", Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
					requests = append(requests, req.Method)
					switch req.Method {
					case "box.inventory":
						return json.NewEncoder(streams.Out).Encode([]controllerBoxView{{State: box, Config: box.Config}})
					case "box.attach":
						if len(req.Flags) != 4 ||
							!slices.Equal(req.Flags["chat-generation"], []string{"3"}) ||
							!slices.Equal(req.Flags["chat-holder"], []string{exactHolder}) ||
							!slices.Equal(req.Flags["box-use"], []string{"true"}) ||
							!slices.Equal(req.Flags["no-autoupdate"], []string{"true"}) {
							return errors.New("fixture got different attach flags")
						}
						cmd := newAgentboxAttachCmd()
						cmd.SetContext(ctx)
						for flag, values := range req.Flags {
							if err := cmd.Flags().Set(flag, values[0]); err != nil {
								return err
							}
						}
						if err := validateChatAttachCommand(cmd, req.Space, req.Args); err != nil {
							return err
						}
						// End before accepting terminal input. This seam checks the
						// original inventory proof through worker admission.
						return errors.New(fixtureAttach)
					default:
						return errors.New("fixture got an unexpected request")
					}
				}}, nil
			}

			client := &triggerClient{startup: triggerClientInput{Recipe: &snapshot}}
			cmd := newRecipeCmd()
			cmd.SilenceUsage = true
			cmd.SetContext(context.WithValue(t.Context(), triggerClientKey{}, client))
			out, _, err := execCmd(t, cmd, "", "run", name, box.Name, "--json")
			if err == nil {
				t.Fatal("expected the recipe to end at or before attachment")
			}
			var result recipe.Result
			if err := json.Unmarshal([]byte(out), &result); err != nil {
				t.Fatalf("recipe result: %v\n%s", err, out)
			}
			if result.Outcome != tt.wantOutcome || !strings.Contains(result.Reason, tt.wantReason) ||
				result.Remedy != tt.wantRemedy || len(result.Sent) != 0 {
				t.Errorf("result %+v, want outcome %q reason %q remedy %q and zero input", result, tt.wantOutcome, tt.wantReason, tt.wantRemedy)
			}
			wantRequests := []string{"box.inventory"}
			if tt.attaches {
				wantRequests = append(wantRequests, "box.attach")
			}
			if !slices.Equal(requests, wantRequests) {
				t.Errorf("requests %v, want %v", requests, wantRequests)
			}
			public := tt.wantRemedy
			if tt.attaches {
				public = "" // attachment diagnostics are local
			}
			if completion := client.completion(1); completion.LiteralReason != public || strings.Contains(completion.LiteralReason, private) {
				t.Errorf("public recipe reason %q, want %q", completion.LiteralReason, public)
			}
		})
	}
}
