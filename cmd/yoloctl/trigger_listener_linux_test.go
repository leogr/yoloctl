package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/activityui"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/internal/trigger"
)

func TestListenerDefaultDispatchRespectsSavedActions(t *testing.T) {
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, DefaultHuman: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	previous := nativeChatStoreFn
	t.Cleanup(func() { nativeChatStoreFn = previous })
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
	source := managedchat.Box{Name: "writer", ID: managedchat.NewID()}
	inventory.Declarations[source.Name] = source.ID
	room, err = store.Enroll(source, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	enrollment := controller.ListenerEnrollment{RoomID: room.ID, MemberID: room.Members[0].ID, Wake: "messages"}
	structured := func(name string) trigger.Entry {
		return trigger.Entry{Name: name, On: trigger.SessionStarted, Run: trigger.Action{Recipe: armListenerRecipe,
			Inputs: map[string]trigger.Input{"client": {From: "chat.client"}}}}
	}
	command := func(name, box, client string, flagFirst bool) trigger.Entry {
		args := []string{"recipe", "run"}
		if flagFirst {
			args = append(args, "--input", "client="+client, "--input=wake=all", armListenerRecipe, box)
		} else {
			args = append(args, armListenerRecipe, box, "--input=client="+client)
		}
		return trigger.Entry{Name: name, On: trigger.SessionStarted, Run: trigger.Action{Command: args}}
	}
	falseCondition := structured("wrong-agent")
	falseCondition.When = trigger.Conditions{"box.agent": "pi"}
	broken := structured("bad-binding")
	broken.Run.Inputs["wake"] = trigger.Input{From: "session.mode"}
	brokenCommand := command("unreadable-condition", source.Name, "space", true)
	brokenCommand.When = trigger.Conditions{"session.mode": "new"}
	for _, tc := range []struct {
		name        string
		entries     trigger.List
		want        []string
		startup     []string
		starter     controller.ListenerStarter
		bindFailure bool
	}{
		{name: "default without saved entries", want: []string{armListenerRecipe}, startup: []string{armListenerRecipe}},
		{name: "structured binding", entries: trigger.List{structured("first"), structured("second")}, want: []string{"first"}, startup: []string{"first"}},
		{name: "command flags first", entries: trigger.List{command("explicit", source.Name, "space", true)}, want: []string{"explicit"}, startup: []string{"explicit"}},
		{name: "command flags last", entries: trigger.List{command("explicit", source.Name, "space", false)}, want: []string{"explicit"}, startup: []string{"explicit"}},
		{name: "false condition", entries: trigger.List{falseCondition}, want: []string{armListenerRecipe}, startup: []string{armListenerRecipe}},
		{name: "independent peer and client", entries: trigger.List{command("peer", "peer", "space", true), command("other", source.Name, "review", false)},
			want: []string{"peer", "other", armListenerRecipe}, startup: []string{armListenerRecipe}},
		{name: "binding failure claims the attempt", entries: trigger.List{broken, structured("second")}, bindFailure: true},
		{name: "command condition failure claims the attempt", entries: trigger.List{brokenCommand, structured("second")}, bindFailure: true},
		{name: "manual opt-out", starter: "manual", entries: trigger.List{structured("explicit")}, want: []string{"explicit"}},
		{name: "native resume", starter: controller.ListenerCodex, entries: trigger.List{structured("duplicate"), command("other", source.Name, "review", false)},
			want: []string{"other"}},
		{name: "replacement", starter: controller.ListenerNewSession,
			entries: trigger.List{structured("duplicate"), command("other", source.Name, "review", false), command("peer", "peer", "review", true)},
			want:    []string{"peer"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			starter := tc.starter
			if starter == "" {
				starter = controller.ListenerRecipe
			}
			var opportunity *controller.ListenerOpportunity
			if starter != "manual" {
				opportunity = &controller.ListenerOpportunity{
					ListenerStart: controller.ListenerStart{Starter: starter, Enrollment: enrollment},
					Holder:        "holder", LaunchToken: "token", Generation: 7,
				}
			}
			server := &controller.Server{DiskID: store.DiskID, Hello: controller.Hello{Space: "dev", Generation: "fixture"},
				Receipts: controller.Receipts{Dir: t.TempDir()}}
			fact := controller.LifecycleFact{DiskID: store.DiskID, Box: source.Name, DeclarationID: source.ID, Agent: "agy",
				Entries: tc.entries, Event: controller.SessionStarted, Origin: "origin", Arming: opportunity}
			var invoked, bound []string
			dispatchTriggerActions(t.Context(), server, triggerObservationForLifecycle("fixture", fact),
				func(_ context.Context, _ *controller.Server, proof controller.TriggerProof, _ trigger.Entry, argv []string) (triggerClientResult, error) {
					invoked = append(invoked, proof.Entry)
					if proof.Listener != nil {
						bound = append(bound, proof.Entry)
						if proof.Listener.ListenerEnrollment != enrollment || proof.Holder != "holder" ||
							proof.LaunchToken != "token" || proof.Listener.Generation != 7 {
							t.Fatalf("launch binding: %+v", proof)
						}
						if proof.Listener.Default && !slices.Equal(argv, []string{"recipe", "run", armListenerRecipe, source.Name, "--input=client=space", "--input=wake=messages"}) {
							t.Fatalf("default argv: %v", argv)
						}
						if proof.Entry == "explicit" && tc.name == "command flags first" && !slices.Contains(argv, "--input=wake=all") {
							t.Fatalf("explicit wake lost: %v", argv)
						}
					}
					return triggerClientResult{Exit: exitRuntime, Outcome: "unconfirmed"}, nil
				})
			if !slices.Equal(invoked, tc.want) || !slices.Equal(bound, tc.startup) {
				t.Fatalf("invoked = %v, bound = %v, want %v and %v", invoked, bound, tc.want, tc.startup)
			}
			if tc.bindFailure {
				receipts, err := server.Receipts.List()
				if err != nil || len(receipts) != 1 || receipts[0].Trigger == nil || receipts[0].Trigger.Outcome.Failure != "bind" {
					t.Fatalf("missing binding failure: %+v, %v", receipts, err)
				}
			}
		})
	}
}

func TestListenerAttemptFollowsEarlierBoxActionsWithoutRetry(t *testing.T) {
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, DefaultHuman: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	previous := nativeChatStoreFn
	t.Cleanup(func() { nativeChatStoreFn = previous })
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
	source := managedchat.Box{Name: "writer", ID: managedchat.NewID()}
	inventory.Declarations[source.Name] = source.ID
	room, err = store.Enroll(source, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	enrollment := controller.ListenerEnrollment{RoomID: room.ID, MemberID: room.Members[0].ID, Wake: "mentions"}
	for _, starter := range []controller.ListenerStarter{controller.ListenerRecipe, controller.ListenerNewSession, controller.ListenerCodex} {
		t.Run(string(starter), func(t *testing.T) {
			arming := &controller.ListenerOpportunity{ListenerStart: controller.ListenerStart{Starter: starter, Enrollment: enrollment},
				Holder: "holder", LaunchToken: "token", Generation: 9}
			server := &controller.Server{DiskID: store.DiskID, Hello: controller.Hello{Space: "dev", Generation: "fixture"},
				Receipts: controller.Receipts{Dir: t.TempDir()}}
			var events []trigger.Event
			invoke := func(_ context.Context, _ *controller.Server, proof controller.TriggerProof, _ trigger.Entry, _ []string) (triggerClientResult, error) {
				events = append(events, proof.Event)
				if proof.Event == trigger.BoxRecreated && (proof.Listener == nil || proof.Listener.Default || proof.Holder != "holder") {
					t.Fatalf("box entry lost the launch binding: %+v", proof)
				}
				return triggerClientResult{Exit: exitRuntime, Outcome: "unconfirmed"}, nil
			}
			for _, event := range []trigger.Event{trigger.BoxRecreated, trigger.BoxStarted, trigger.SessionStarted, trigger.AgentSessionStarted} {
				entry := defaultListenerEntry("mentions")
				entry.On = event
				fact := controller.LifecycleFact{DiskID: store.DiskID, Box: source.Name, DeclarationID: source.ID, Event: event,
					Run: container.Run{ID: strings.Repeat("a", 64), StartedAt: "run-one"}, Arming: arming}
				if event != trigger.SessionStarted {
					fact.Entries = trigger.List{entry}
				}
				dispatchTriggerActions(t.Context(), server, triggerObservationForLifecycle("fixture", fact), invoke)
			}
			var want []trigger.Event
			if starter == controller.ListenerRecipe {
				want = []trigger.Event{trigger.BoxRecreated}
			}
			if !slices.Equal(events, want) {
				t.Fatalf("attempts in the release = %v, want %v", events, want)
			}
			// A box-only release with no matching launch keeps the saved action.
			entry := defaultListenerEntry("mentions")
			entry.On = trigger.BoxStarted
			fact := controller.LifecycleFact{DiskID: store.DiskID, Box: source.Name, DeclarationID: source.ID,
				Event: trigger.BoxStarted, Entries: trigger.List{entry}}
			dispatchTriggerActions(t.Context(), server, triggerObservationForLifecycle("fixture", fact), invoke)
			if !slices.Equal(events, append(want, trigger.BoxStarted)) {
				t.Fatalf("later box-only attempt was suppressed: %v", events)
			}
		})
	}
}

func TestListenerDefaultActivityUsesRecipeOutcomes(t *testing.T) {
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, DefaultHuman: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	source := managedchat.Box{Name: "writer", ID: managedchat.NewID()}
	inventory.Declarations[source.Name] = source.ID
	room, err = store.Enroll(source, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	enrollment := controller.ListenerEnrollment{RoomID: room.ID, MemberID: room.Members[0].ID, Wake: "mentions"}
	previous := nativeChatStoreFn
	t.Cleanup(func() { nativeChatStoreFn = previous })
	changed := recipe.ChangedArmListener()
	unconfirmed := recipe.UnconfirmedArmListener()
	const submitted = "The listener request was submitted. Follow the installed AIRC recovery procedure in this conversation without repeating the request."
	const partial = "A listener registered before Enter. Have the owner discard the unsent request in this composer."
	for _, tc := range []struct {
		name      string
		result    triggerClientResult
		invokeErr error
		want      controller.TriggerOutcome
		calls     int
		saved     bool
	}{
		{name: "armed", result: triggerClientResult{Outcome: recipe.OutcomeOK}, calls: 1,
			want: controller.TriggerOutcome{Recipe: recipe.OutcomeOK}},
		{name: "changed member", want: controller.TriggerOutcome{Recipe: changed.Outcome, LiteralReason: changed.PublicStopReason()}},
		{name: "unreadable room", want: controller.TriggerOutcome{Recipe: unconfirmed.Outcome, LiteralReason: unconfirmed.PublicStopReason()}},
		{name: "invocation failure", invokeErr: errors.New("private invocation error"), calls: 1,
			want: controller.TriggerOutcome{Recipe: unconfirmed.Outcome, LiteralReason: unconfirmed.PublicStopReason()}},
		{name: "generic result and changed refusal", result: triggerClientResult{Exit: exitRuntime, Outcome: recipe.OutcomeUnconfirmed, Step: "arm.yaml:44",
			LiteralReason: unconfirmed.PublicStopReason(), Refusal: controller.TriggerSessionChanged}, calls: 1,
			want: controller.TriggerOutcome{Recipe: changed.Outcome, Step: "arm.yaml:44", LiteralReason: changed.PublicStopReason()}},
		{name: "submitted result and changed refusal", result: triggerClientResult{Exit: exitRuntime, Outcome: recipe.OutcomeUnconfirmed, Step: "arm.yaml:44",
			LiteralReason: submitted, Refusal: controller.TriggerSessionChanged}, calls: 1,
			want: controller.TriggerOutcome{Recipe: recipe.OutcomeUnconfirmed, Step: "arm.yaml:44", LiteralReason: submitted}},
		{name: "partial result and changed refusal", result: triggerClientResult{Exit: exitRuntime, Outcome: recipe.OutcomePartial, Step: "arm.yaml:44",
			LiteralReason: partial, Refusal: controller.TriggerSessionChanged}, calls: 1,
			want: controller.TriggerOutcome{Recipe: recipe.OutcomePartial, Step: "arm.yaml:44", LiteralReason: partial}},
		{name: "delivery unknown", result: triggerClientResult{Exit: exitRuntime, Outcome: recipe.OutcomeDeliveryUnknown, Step: "arm.yaml:44",
			Refusal: controller.TriggerSessionChanged}, calls: 1,
			want: controller.TriggerOutcome{Recipe: recipe.OutcomeDeliveryUnknown, Step: "arm.yaml:44"}},
		{name: "same saved name", saved: true, invokeErr: controller.TriggerEntryChanged, calls: 1,
			want: controller.TriggerOutcome{Refusal: controller.TriggerEntryChanged}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nativeChatStoreFn = func() (managedchat.Store, error) {
				if tc.name == "unreadable room" {
					return managedchat.Store{}, errors.New("private room read error")
				}
				return store, nil
			}
			binding := enrollment
			if tc.name == "changed member" {
				binding.MemberID = managedchat.NewID()
			}
			fact := controller.LifecycleFact{
				DiskID: store.DiskID, Box: source.Name, DeclarationID: source.ID, Event: controller.SessionStarted, Origin: "originating-request",
				Arming: &controller.ListenerOpportunity{
					ListenerStart: controller.ListenerStart{Starter: controller.ListenerRecipe, Enrollment: binding},
					Holder:        "holder", LaunchToken: "token", Generation: 9,
				},
			}
			if tc.saved {
				fact.Entries = trigger.List{defaultListenerEntry(binding.Wake)}
			}
			server := &controller.Server{DiskID: store.DiskID, Hello: controller.Hello{Space: "dev", Generation: "fixture"},
				Receipts: controller.Receipts{Dir: t.TempDir()}}
			calls := 0
			dispatch := func() {
				dispatchTriggerActions(t.Context(), server, triggerObservationForLifecycle("fixture", fact),
					func(context.Context, *controller.Server, controller.TriggerProof, trigger.Entry, []string) (triggerClientResult, error) {
						calls++
						return tc.result, tc.invokeErr
					})
			}
			dispatch()
			dispatch() // The release's opportunity has already been consumed.
			receipts, err := server.Receipts.List()
			if err != nil || len(receipts) != 1 || calls != tc.calls {
				t.Fatalf("receipts=%+v calls=%d, want one receipt and %d calls: %v", receipts, calls, tc.calls, err)
			}
			record := receipts[0]
			if record.Trigger == nil || record.Trigger.Automatic == tc.saved || record.Trigger.Outcome != tc.want {
				t.Fatalf("receipt %+v, want %+v", record.Trigger, tc.want)
			}
			var model tea.Model = activityui.New(activityui.Options{Space: "dev", Operation: record.ID, Host: true})
			model, _ = model.Update(tea.WindowSizeMsg{Width: 140, Height: 34})
			model, _ = model.Update(activityui.FrameMsg{Frame: controller.ReceiptWatchFrame{
				Operations: []controller.WatchedOperation{{Receipt: record}}, HistoryComplete: true,
			}})
			body := model.View().Content
			if !strings.Contains(body, "originating operation "+fact.Origin) ||
				!strings.Contains(body, "action arm-chat-listener matched session.started on box writer") ||
				strings.Contains(body, "saved action arm-chat-listener") != tc.saved ||
				strings.Contains(body, "saved entry") != tc.saved {
				t.Fatalf("Activity lost the action origin or displayed the wrong advice\n%s", body)
			}
			// A literal can wrap over more than one line in the detail pane.
			bodyText := strings.Join(strings.Fields(body), " ")
			if tc.want.Recipe != "" && !strings.Contains(bodyText, "recipe outcome "+tc.want.Recipe) ||
				tc.want.LiteralReason != "" && !strings.Contains(bodyText, tc.want.LiteralReason) {
				t.Fatalf("Activity lost the recipe result\n%s", body)
			}
			if strings.Contains(body, "private room read error") || strings.Contains(body, "private invocation error") {
				t.Fatalf("Activity exposed private failure details\n%s", body)
			}
		})
	}
}
