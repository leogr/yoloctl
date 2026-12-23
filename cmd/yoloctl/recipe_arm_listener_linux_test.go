package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	"github.com/leogr/yoloctl/internal/terminal"
	"github.com/leogr/yoloctl/internal/trigger"
	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
)

const armFixtureID = "01a26284-af51-72f3-9f53-1b01fcf299f7"
const armFixtureWake = "messages"

func TestRecipeArmListenerDirectAndSavedUseExactHolder(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	previous := controllerTargetForCommand
	t.Cleanup(func() { controllerTargetForCommand = previous })
	for _, agent := range []string{"agy", "claude", "codex", "opencode", "pi"} {
		for _, scenario := range []string{"direct", "saved", "automatic", "pending batch", "automatic pending batch", "copy restart automatic pending batch",
			"stopped reply", "failed status"} {
			t.Run(agent+"/"+scenario, func(t *testing.T) {
				checkRecipeArmListenerFixture(t, agent, scenario, false)
			})
		}
	}
	for _, scenario := range []string{"resumed saved", "false enrollment", "stale holder", "no session", "named client", "named client working",
		"automatic re-enrolled", "automatic holder replaced before input",
		"automatic edit before Text", "automatic edit before Enter"} {
		t.Run("agy/"+scenario, func(t *testing.T) {
			checkRecipeArmListenerFixture(t, "agy", scenario, false)
		})
	}
	// With a pending batch a native wait stops first; a subscriber still
	// stops on a changed enrollment, an existing draft or a peer edit.
	for _, scenario := range []string{"automatic re-enrolled", "automatic edit before Text", "automatic edit before Enter"} {
		t.Run("pi/"+scenario+" with pending batch", func(t *testing.T) {
			checkRecipeArmListenerFixture(t, "pi", scenario+" pending batch", false)
		})
	}
	for _, phase := range []string{"initial inventory", "capture inventory", "capture recheck"} {
		for _, issue := range []string{"runtime unavailable", "unreadable holder", "changed holder"} {
			scenario := "automatic " + issue + " at " + phase
			t.Run("agy/"+scenario, func(t *testing.T) {
				checkRecipeArmListenerFixture(t, "agy", scenario, false)
			})
		}
	}
	for _, tc := range []struct{ agent, scenario string }{
		{"agy", "vanished at capture"}, {"agy", "vanished before Enter"},
		{"claude", "vanished at capture"}, {"codex", "vanished at thread verification"},
	} {
		t.Run(tc.agent+"/"+tc.scenario, func(t *testing.T) {
			checkRecipeArmListenerFixture(t, tc.agent, tc.scenario, false)
		})
	}
	t.Run("codex/changed member after role restart", func(t *testing.T) {
		checkRecipeArmListenerFixture(t, "codex", "copy restart automatic re-enrolled pending batch", false)
	})
	t.Run("agy/another client after role restart", func(t *testing.T) {
		checkRecipeArmListenerFixture(t, "agy", "copy restart named client pending batch", false)
	})
	for _, scenario := range []string{"direct", "saved", "copy restart direct pending batch"} {
		t.Run("agy/occupied "+scenario, func(t *testing.T) {
			checkRecipeArmListenerFixture(t, "agy", scenario, true)
		})
	}
	t.Run("codex/automatic panel closes during inventory", func(t *testing.T) {
		checkRecipeArmListenerFixture(t, "codex", "automatic panel closes during inventory", false)
	})
	t.Run("pi/automatic manual holder", func(t *testing.T) {
		checkRecipeArmListenerFixture(t, "pi", "automatic manual holder", false)
	})
}

// Feed the packaged recipe the enrollment selected at a role restart.
// The restart boundary stands in for stop and start of the same container.
func restartedRecipeListener(t *testing.T, box *boxstate.Box, room, member string) controller.ListenerEnrollment {
	t.Helper()
	cfg := box.Config
	cfg.Agent = copyLaunchProfile(t, cfg.Agent)
	box.Conversation.Provider = cfg.Agent
	installed := agentbox.PromptLaunch{Version: agentbox.PromptTextVersion(agentbox.Mode(cfg)), Role: "dev", PendingRole: true}
	restart, identity := restartForRoleChange, listenerIdentityFn
	defer func() { restartForRoleChange, listenerIdentityFn = restart, identity }()
	listenerIdentityFn = func(*agentbox.Config) (string, string) { return room, member }
	start := func() *controller.ListenerStart {
		return sessionListenerStart(t.Context(), promptLaunchConfig(cfg, installed), nil, false, armFixtureID)
	}
	if got := start(); got == nil || got.Enrollment.Wake != "mentions" {
		t.Fatalf("before restart: %+v", got)
	}
	var launch *controller.ListenerStart
	restartForRoleChange = func(cmd *cobra.Command, _, _ string, options restartOptions) (restartOutcome, error) {
		if launch != nil || launchOptions(cmd).Override != "" {
			t.Fatal("role restart replaced or repeated the conversation")
		}
		if err := options.between(cmd.Context()); err != nil {
			return restartOutcome{}, err
		}
		box.Conversation.Launch.Kind = agentsession.KindResume
		launch = start()
		return restartOutcome{stopped: true, published: true, started: true}, nil
	}
	publish := launchRolePublication(func() { installed.Role = cfg.Role; installed.PendingRole = false })
	if err := installChangedRole(t.Context(), nil, io.Discard, cfg, boxstate.RuntimeRunning, publish); err != nil {
		t.Fatal(err)
	}
	if launch == nil || launch.Starter != controller.ListenerRecipe || launch.Enrollment.Wake != armFixtureWake {
		t.Fatalf("after restart: %+v", launch)
	}
	return launch.Enrollment
}

func checkRecipeArmListenerFixture(t *testing.T, agent, scenario string, occupied bool) {
	t.Helper()
	// "pending batch" adds a real pending UUID to the named scenario.
	scenario, restart := strings.CutPrefix(scenario, "copy restart ")
	scenario, pendingBatch := strings.CutSuffix(scenario, "pending batch")
	if scenario = strings.TrimSpace(scenario); scenario == "" {
		scenario = "direct"
	}
	gen := uint64(3)
	at := time.Now().UTC()
	fixture := newArmRecipeFixture(t, agent)
	box := exactBox(gen, exactHolder, exactHolder)
	box.Config = &agentbox.Config{Name: box.Name, Agent: agent, Account: "agent-account", Role: "coordinator", ID: agentbox.NewIdentity()}
	box.Conversation.Provider, box.Conversation.Tracked = agent, true
	box.Conversation.Launch.Kind = agentsession.KindLearn
	box.Declaration = boxstate.DeclarationDeclared
	if scenario == "resumed saved" {
		box.Conversation.Launch.Kind = agentsession.KindResume
	}
	if scenario == "no session" {
		box.Session = boxstate.SessionInfo{State: boxstate.SessionNone}
		box.Conversation = nil
	}
	if scenario == "automatic manual holder" {
		gen = 0
		box.Conversation = &agentsession.Status{Provider: "pi", Note: agentsession.Untracked}
	}
	membership := managedchat.NewID()
	account, err := managedchat.AuthAccount(membership)
	if err != nil {
		t.Fatal(err)
	}
	roomID := managedchat.NewID()
	enrollment := controller.ListenerEnrollment{RoomID: roomID, MemberID: membership, Wake: armFixtureWake}
	if restart {
		enrollment = restartedRecipeListener(t, &box, roomID, membership)
	}
	status := managedchat.Status{Room: &managedchat.Room{ID: roomID}}
	if scenario != "false enrollment" {
		status.Members = []managedchat.MemberStatus{{ID: membership, BoxID: box.Config.ID, Name: box.Name, Bound: true}}
	}
	if scenario == "automatic re-enrolled" {
		status.Members[0].ID = managedchat.NewID()
	}
	clientName := "space"
	if strings.HasPrefix(scenario, "named client") {
		clientName = "review"
	}
	statusReads, verifierReads, inventoryReads := 0, 0, 0
	typeReads, submitReads := 0, 0
	edited := false
	inventoryIssue, inventoryPhase, checkInventory := strings.Cut(strings.TrimPrefix(scenario, "automatic "), " at ")
	checkInventory = checkInventory && strings.HasPrefix(scenario, "automatic ")
	inventoryFault := false
	const draftEdit = "\x1b[3;3H\x1b[Kviewer draft"
	registration := func() bool {
		switch scenario {
		case "vanished at capture":
			return statusReads == 1
		case "vanished before Enter":
			return statusReads == 3
		case "vanished at thread verification":
			return statusReads == 4
		default:
			return occupied || fixture.entered.Load() != 0 || agent == "claude" && statusReads >= 2
		}
	}
	controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{Space: "dev", Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
			if strings.HasPrefix(scenario, "automatic") {
				proof := &controller.TriggerProof{Source: box.Name, Declaration: box.Config.ID, Holder: exactHolder,
					Listener: &controller.TriggerListenerProof{Generation: gen, Default: true}}
				if !defaultListenerRequestAllowed(proof, req) {
					return fmt.Errorf("the shipped recipe requested an operation outside the default grant: %+v", req)
				}
			}
			switch req.Method {
			case "box.inventory":
				view := controllerBoxView{State: box, Config: box.Config, RecipeReadAt: at}
				if len(req.Flags) == 0 {
					inventoryReads++
					switch statusReads {
					case 2:
						typeReads++
					case 3:
						submitReads++
					}
					// Before Enter, edit during its last identity read. Counting
					// Text's reads also catches a per-key RPC after the screen check.
					if !edited && (scenario == "automatic edit before Text" && statusReads == 2 ||
						scenario == "automatic edit before Enter" && statusReads == 3 && submitReads == typeReads) {
						if err := fixture.updateView(draftEdit, true); err != nil {
							return err
						}
						edited = true
					}
					if scenario == "automatic panel closes during inventory" && !edited && fixture.statusPanel.Load() {
						if err := fixture.updateView("\x1b[2J\x1b[H"+fixture.idle, false); err != nil {
							return err
						}
						edited = true
					}
				}
				if scenario == "stale holder" && len(req.Flags) != 0 {
					view.State.Session.Holder = "replacement"
				}
				if scenario == "automatic holder replaced before input" && inventoryReads > 1 {
					view.State.Session.Holder = "replacement"
				}
				if box.Conversation != nil {
					conversation := *box.Conversation
					conversation.Current = &agentsession.CurrentView{ID: armFixtureID, Generation: gen, At: at}
					conversation.Observed = &agentsession.ObservedView{Generation: gen, Live: "current", Health: string(observe.HealthOK),
						State: &agentsession.StateView{Kind: "idle"}}
					if scenario == "named client working" {
						conversation.Observed.State.Kind = "working"
					}
					view.State.Conversation = &conversation
					switch agent {
					case "opencode":
						view.OpenCodeAIRC = &observe.OpenCodeAIRC{State: "ready"}
						conversation.Observed.OpenCodeHome = !registration()
						conversation.Observed.OpenCodeDirectory, conversation.Observed.OpenCodeRouteAt = "/workdir", at
						if registration() {
							const root = "ses_0123456789abcdef"
							view.OpenCodeAIRC = &observe.OpenCodeAIRC{State: "armed", Root: root, Directory: "/workdir", PID: 29, Since: at.Add(time.Second)}
							conversation.Observed.OpenCodeRoot, conversation.Observed.OpenCodeDirectory = root, "/workdir"
						}
					case "pi":
						view.PiRecipe = &observe.PiRecipeEvidence{Session: "foreground-fingerprint", StartedAt: at, NewSessionReady: true}
						if registration() {
							view.PiRecipe.ListenerPID, view.PiRecipe.ListenerSince = 29, at.Add(time.Second)
						}
					}
				}
				if checkInventory && !inventoryFault {
					switch inventoryPhase {
					case "initial inventory":
						inventoryFault = len(req.Flags) == 0 && inventoryReads == 1
					case "capture inventory":
						inventoryFault = len(req.Flags) != 0 && statusReads == 0
					case "capture recheck":
						inventoryFault = len(req.Flags) == 0 && statusReads == 1
					}
					if inventoryFault {
						switch inventoryIssue {
						case "runtime unavailable":
							view.State.Runtime = boxstate.RuntimeUnavailable
							view.State.Session = boxstate.SessionInfo{}
							view.State.Conversation = nil
						case "unreadable holder":
							view.State.Session.Holder = ""
						case "changed holder":
							// The separate conversation record still names the old holder.
							view.State.Session.Holder = "replacement"
						default:
							t.Errorf("unknown inventory issue %q", inventoryIssue)
						}
					}
				}
				return json.NewEncoder(streams.Out).Encode([]controllerBoxView{view})
			case "chat.status":
				if clientName != "space" {
					t.Error("named client looked up managed membership")
				}
				return json.NewEncoder(streams.Out).Encode(status)
			case "box.attach":
				identityFlag, identity := "chat-generation", []string{"3"}
				if gen == 0 {
					identityFlag, identity = recipeDeclarationFlag, []string{box.Config.ID}
				}
				if agent == "claude" || scenario == "no session" ||
					!slices.Equal(req.Args, []string{box.Name}) ||
					!slices.Equal(req.Flags[identityFlag], identity) ||
					!slices.Equal(req.Flags["chat-holder"], []string{exactHolder}) {
					return fmt.Errorf("wrong attachment %+v", req)
				}
				return fixture.serve(streams)
			case "box.exec":
				var body string
				switch req.Args[1] {
				case "airc":
					if !slices.Equal(req.Args[2:], []string{"status", clientName}) {
						return fmt.Errorf("wrong client %+v", req)
					}
					statusReads++
					// No saved state: AIRC's reply on stdout and exit 1.
					if failed := map[string]string{
						"stopped reply": "! session space is stopped; run airc connect space --config FILE. No request was sent.\n",
						"failed status": "! private diagnostic\n",
					}[scenario]; failed != "" {
						_, _ = io.WriteString(streams.Out, failed)
						_, _ = io.WriteString(streams.Err, "! private stderr\n")
						record := slog.NewRecord(at, slog.LevelDebug, "Remote command exited", 0)
						record.AddAttrs(slog.Int(ExecExitStatusKey, 1))
						if err := streams.Log.Handle(ctx, record); err != nil {
							return err
						}
						return &controller.ExitError{Status: 1}
					}
					consumer := "none"
					if registration() {
						kind := "subscribe"
						if agent == "agy" {
							kind = "wait"
						}
						since := at.Add(time.Second).Format(time.RFC3339Nano)
						consumer = kind + " pid=29 since=" + since + " last_request=" + since + " wake=" + armFixtureWake
					}
					delivery := "delivery: unused"
					if pendingBatch {
						// A real pending UUID through capture, both input checks
						// and verification; AIRC skips it for a new subscriber.
						delivery = "delivery: cursor=7 pending=7e9f4b0d-505d-497b-8547-86c2f887dca6 since=" +
							at.Format(time.RFC3339Nano) + " events=8..10 last=none"
					}
					body = fmt.Sprintf("connected; writer(%s); epoch=fixture; unread=0\n%s\nwaiter: none\ndelivery consumer: %s\n", account, delivery, consumer)
				case features.AgentNewSessionListener:
					if req.Args[2] == "inspect" {
						if !slices.Equal(req.Args[3:], []string{agent, "29", armFixtureWake, armFixtureID}) {
							return fmt.Errorf("wrong process proof %+v", req)
						}
						verifierReads++
						body = "1000\n"
					}
				default:
					return fmt.Errorf("unexpected exec %+v", req)
				}
				_, _ = io.WriteString(streams.Out, body)
				record := slog.NewRecord(at, slog.LevelDebug, "Remote command exited", 0)
				record.AddAttrs(slog.Int(ExecExitStatusKey, 0))
				return streams.Log.Handle(ctx, record)
			default:
				return fmt.Errorf("unexpected request %s", req.Method)
			}
		}}, nil
	}

	cmd := newRecipeCmd()
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	argv := []string{"recipe", "run", "arm-chat-listener", box.Name, "--input=client=" + clientName}
	if clientName != "space" {
		argv = append(argv, "--input=wake=messages")
	}
	var client *triggerClient
	if strings.Contains(scenario, "saved") || scenario == "false enrollment" || scenario == "stale holder" {
		argv, client = armListenerTriggerFixture(t, box)
		ctx = context.WithValue(ctx, triggerClientKey{}, client)
	}
	if strings.HasPrefix(scenario, "automatic") {
		entry := defaultListenerEntry(enrollment.Wake)
		var ok bool
		argv, ok, err = bindTriggerAction(box.Name, entry, &triggerValues{})
		if err != nil || !ok {
			t.Fatalf("default binding: %v, %v", ok, err)
		}
		snapshot, err := recipe.NamedSnapshot(t.TempDir(), armListenerRecipe, controller.MaxDocument)
		if err != nil {
			t.Fatal(err)
		}
		client = &triggerClient{startup: triggerClientInput{Recipe: &snapshot, Listener: &triggerListenerTarget{
			Enrollment: enrollment,
			BoxID:      box.Config.ID, Holder: exactHolder, Generation: gen,
		}}}
		ctx = context.WithValue(ctx, triggerClientKey{}, client)
	}
	cmd.SetContext(ctx)
	out, _, err := execCmd(t, cmd, "", append(argv[1:], "--json")...)
	want := recipe.OutcomeOK
	switch {
	case occupied || scenario == "false enrollment" || scenario == "automatic edit before Text" || scenario == "automatic edit before Enter",
		agent == "agy" && pendingBatch, scenario == "stopped reply" || scenario == "failed status":
		want = recipe.OutcomeNeedsHuman
	case scenario == "automatic panel closes during inventory":
		want = recipe.OutcomeUnexpectedScreen
	case scenario == "vanished before Enter":
		want = recipe.OutcomePartial
	case checkInventory || scenario == "stale holder" || strings.HasPrefix(scenario, "vanished") ||
		scenario == "automatic re-enrolled" || scenario == "automatic holder replaced before input":
		want = recipe.OutcomeUnconfirmed
	case scenario == "no session":
		want = recipe.OutcomeNoRunningSession
	case scenario == "named client working":
		want = recipe.OutcomeBusy
	}
	if (want == recipe.OutcomeOK) != (err == nil) {
		t.Fatalf("recipe result: %v\n%s", err, out)
	}
	var result recipe.Result
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("recipe JSON: %v\n%s", err, out)
	}
	if result.Outcome != want {
		t.Fatalf("result = %+v, want %s", result, want)
	}
	if want == recipe.OutcomeOK {
		observed := "submitted"
		if agent == "claude" {
			observed = "not_submitted"
		}
		wantInputs := fixture.wantInputs(clientName)
		if result.Outputs["listener"] != "armed" || result.Outputs["observed"] != observed ||
			!slices.Equal(fixture.inputs, wantInputs) || statusReads < 2 {
			t.Fatalf("result = %+v, input = %q, want %q; status reads = %d", result, fixture.inputs, wantInputs, statusReads)
		}
	} else {
		var wantInputs []string
		switch scenario {
		case "vanished before Enter":
			wantInputs = fixture.wantInputs(clientName)[:1]
			if result.Reason != "A listener registered before Enter. Have the owner discard the unsent request in this composer." {
				t.Fatalf("wrong queued draft result: %+v", result)
			}
		case "vanished at thread verification":
			wantInputs = fixture.wantInputs(clientName)[:4]
		case "automatic edit before Enter":
			wantInputs = fixture.wantInputs(clientName)[:1]
			if !slices.Contains(result.Sent, "enter not sent") {
				t.Fatalf("the draft refusal was not recorded: %+v", result)
			}
		case "automatic panel closes during inventory":
			wantInputs = fixture.wantInputs(clientName)[:2]
		}
		if !slices.Equal(fixture.inputs, wantInputs) || result.Outputs["listener"] == "armed" {
			t.Fatalf("unsafe result = %+v, input = %q, wanted %q", result, fixture.inputs, wantInputs)
		}
		if strings.HasPrefix(scenario, "vanished") &&
			(result.Outputs["observed"] != "not_submitted" || result.Outputs["listener"] != "unconfirmed" || verifierReads == 0) {
			t.Fatalf("lost observation result = %+v, verifier reads = %d", result, verifierReads)
		}
	}
	if agent == "agy" && pendingBatch {
		reason := "Delivery is pending."
		if clientName != "space" {
			reason = "A delivery is pending."
		}
		if !strings.HasPrefix(result.Reason, reason) {
			t.Fatalf("a native wait must keep its pending refusal: %+v", result)
		}
	}
	if agent != "agy" && pendingBatch && strings.Contains(result.Reason, "pending") {
		t.Fatalf("a pending batch alone stopped a subscriber: %+v", result)
	}
	wantReason := map[string]string{
		"stopped reply": "space is stopped. Run yoloctl chat connect " + box.Name + " --client space --space dev.",
		"failed status": "Could not read space's connection or listener registration. Inspect airc status space in " + box.Name + ".",
	}[scenario]
	if wantReason != "" && (result.Reason != wantReason || statusReads != 1 || strings.Contains(out, "private")) {
		t.Fatalf("result = %+v after %d status reads, want %q without client output", result, statusReads, wantReason)
	}
	if (strings.HasPrefix(scenario, "automatic edit") || scenario == "automatic panel closes during inventory") &&
		(!edited || fixture.entered.Load() != 0) {
		t.Fatalf("the expected view change did not prevent submission: changed=%t input=%q", edited, fixture.inputs)
	}
	if occupied && verifierReads == 0 {
		t.Fatal("fixture did not establish the matching agy wait argv")
	}
	if scenario == "no session" && !strings.Contains(result.Remedy, "yoloctl box attach") {
		t.Fatalf("missing attach remedy: %+v", result)
	}
	if client != nil {
		completion := client.completion(classifyError(err))
		if completion.Outcome != result.Outcome || completion.Step != result.Step || strings.Contains(completion.LiteralReason, account) {
			t.Fatalf("unexpected Activity result: %+v", completion)
		}
		if checkInventory {
			expected := recipe.UnconfirmedArmListener()
			if inventoryIssue == "changed holder" {
				expected = recipe.ChangedArmListener()
			}
			if !inventoryFault || result.Reason != expected.Reason || completion.LiteralReason != expected.PublicStopReason() ||
				result.Outputs["observed"] != "not_submitted" || len(result.Sent) != 0 || len(fixture.inputs) != 0 {
				t.Fatalf("inventory evidence and input = %+v, %q, want %q and no input", completion, fixture.inputs, expected.Reason)
			}
		}
	}
}

func armListenerTriggerFixture(t *testing.T, box boxstate.Box) ([]string, *triggerClient) {
	t.Helper()
	list, err := trigger.Parse(`[{name: arm-chat, on: session.started, when: {chat.enrolled: "true"}, run: {recipe: arm-chat-listener, inputs: {client: {from: chat.client}}}}]`)
	if err != nil {
		t.Fatal(err)
	}
	fact := controller.LifecycleFact{Box: box.Name, Event: controller.SessionStarted, Entries: list,
		Mode: box.Conversation.Launch.Kind, Holder: exactHolder, Generation: box.Conversation.Launch.Generation}
	obs := triggerObservationForLifecycle("fixture", fact)
	if len(obs.entries) != 1 {
		t.Fatalf("saved action was not selected: %+v", obs)
	}
	values := &triggerValues{seen: map[string]triggerValue{
		"chat.enrolled": {value: "true", found: true}, "chat.client": {value: "space", found: true},
	}}
	argv, matched, err := bindTriggerAction(box.Name, obs.entries[0], values)
	if err != nil || !matched {
		t.Fatalf("trigger binding: %v %v", argv, err)
	}
	snapshot, err := recipe.NamedSnapshot(t.TempDir(), argv[2], controller.MaxDocument)
	if err != nil {
		t.Fatal(err)
	}
	return argv, &triggerClient{startup: triggerClientInput{Recipe: &snapshot}}
}

type armRecipeFixture struct {
	agent       string
	idle        string
	snapshot    []byte
	inputs      []string
	entered     atomic.Int32
	statusPanel atomic.Bool
	viewMu      sync.Mutex
	emitter     *boxUseEmitter
	// onEnter, when set, receives the submitted text as the agent would.
	onEnter func(text string)
}

func newArmRecipeFixture(t *testing.T, agent string) *armRecipeFixture {
	t.Helper()
	f := &armRecipeFixture{agent: agent}
	switch agent {
	case "agy":
		f.idle = "? for shortcuts\r\n────────\r\n> \r\n────────\x1b[3;3H"
	case "codex":
		f.idle = "› Ask Codex to do anything\x1b[1;3H"
	case "opencode":
		f.idle = "   ┃\r\n   ┃  Ask anything… \"Fix broken tests\"\r\n   ┃\r\n   shift+tab agents  ctrl+p commands\x1b[2;7H"
	case "pi":
		f.idle = "\r\n────────\r\n\r\n────────\r\n8.0%/32k    fixture\x1b[3;1H"
	case "claude":
		return f
	}
	vt, err := terminal.New(8, 100, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = vt.Close() }()
	if _, err := vt.Write([]byte(f.idle)); err != nil {
		t.Fatal(err)
	}
	f.snapshot, err = vt.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *armRecipeFixture) wantInputs(client string) []string {
	switch f.agent {
	case "agy":
		return []string{"Daemon task: airc wait " + client + " --deliver --wake " + armFixtureWake, "\r"}
	case "codex":
		return []string{"/status", "\r", "\x1b[D", "\x1b", "Arm AIRC space once with the Codex skill recipe, wake=" + armFixtureWake + ".", "\r", "/status", "\r", "\x1b[D", "\x1b"}
	case "opencode":
		return []string{"Call airc_listen_here once.", "\r"}
	case "pi":
		return []string{"/airc-listen " + armFixtureWake, "\r"}
	default:
		return nil
	}
}

// The structured frontend gets screen updates and holder input receipts over
// the private view. The input itself travels on its ordinary stream.
func (f *armRecipeFixture) serve(streams controller.ClientIO) error {
	// The client can act on the first screen before this goroutine goes on.
	f.viewMu.Lock()
	err := boxUseBootstrap(streams.View, f.snapshot)
	f.emitter = &boxUseEmitter{view: streams.View}
	f.viewMu.Unlock()
	if err != nil {
		return err
	}
	var accepted uint64
	buf := make([]byte, 256)
	lastText := ""
	for {
		n, err := streams.In.Read(buf)
		if n > 0 {
			input := string(buf[:n])
			f.inputs = append(f.inputs, input)
			update := input
			switch input {
			case "\r":
				if lastText == "/status" {
					f.statusPanel.Store(true)
					update = armRecipeStatusPanel(false)
				} else {
					f.entered.Add(1)
					update = "\x1b[2J\x1b[H" + f.idle
					if f.onEnter != nil {
						f.onEnter(lastText)
					}
				}
			case "\x1b[D":
				update = armRecipeStatusPanel(true)
			case "\x1b":
				update = "\x1b[2J\x1b[H" + f.idle
			default:
				lastText = input
				if f.agent == "codex" || f.agent == "opencode" {
					update = "\x1b[K" + input // replace the placeholder at the cursor
				}
			}
			accepted += uint64(n)
			f.viewMu.Lock()
			err := f.emitter.emit('d', []byte(update))
			if err == nil {
				err = f.emitter.accept("self", accepted)
			}
			f.viewMu.Unlock()
			if err != nil {
				return err
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (f *armRecipeFixture) updateView(update string, peer bool) error {
	f.viewMu.Lock()
	defer f.viewMu.Unlock()
	if err := f.emitter.emit('d', []byte(update)); err != nil {
		return err
	}
	if peer {
		if err := f.emitter.accept("viewer", uint64(len(update))); err != nil {
			return err
		}
	}
	// The production view is a buffered socket. Make the test writer wait
	// for the reader to apply the edit before the inventory request returns.
	view := f.emitter.view.(*drainingView).ReadWriteCloser.(*os.File)
	raw, err := view.SyscallConn()
	if err != nil {
		return err
	}
	var socketErr error
	if err := raw.Control(func(fd uintptr) {
		socketErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_SNDBUF, 4096)
	}); err != nil {
		return err
	}
	if socketErr != nil {
		return socketErr
	}
	// A frame of ignored NULs exceeds the send buffer. The view reader
	// applies preceding frames before it can drain this frame's bytes.
	return f.emitter.emit('d', make([]byte, 16<<10))
}

func armRecipeStatusPanel(sessionTab bool) string {
	panel := "\x1b[2J\x1b[H  >_ Session status           v0.175.0\r\n   Overview   Configuration   Session\r\n"
	if sessionTab {
		panel += "  Collaboration mode:  Default\r\n  Session:             " + armFixtureID + "\r\n"
	}
	return panel + "  ←/→ tabs · ↑/↓/j/k select · c copy all · esc close"
}
