package controller

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/trigger"
)

func TestLifecycleListenerSharesTheReleasedRunAndLateForeground(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dispatched := make(chan LifecycleFact, 8)
	hook := make(chan struct{})
	scheduler := NewLifecycleScheduler(ctx, func(_ context.Context, fact LifecycleFact) {
		dispatched <- fact
	}, func(ctx context.Context, launch LifecycleFact) (LifecycleFact, bool) {
		select {
		case <-ctx.Done():
			return LifecycleFact{}, false
		case <-hook:
			launch.HookSource, launch.HookSessionID = "startup", "first"
			return launch, true
		}
	})
	defer scheduler.Close()
	s := &Server{Hello: Hello{Space: "dev"}, DiskID: "disk", Lifecycle: scheduler}
	first := s.lifecycleFacts("launch")
	common := LifecycleFact{DiskID: "disk", Space: "dev", Box: "writer", DeclarationID: "decl", State: "running",
		Run: container.Run{ID: strings.Repeat("a", 64), StartedAt: "run-one", PID: 50}}
	start := common
	start.Event = BoxStarted
	start.Entries = trigger.List{{Name: "box-arm", On: BoxStarted}}
	recreated := common
	recreated.Event = BoxRecreated
	recreated.PreviousRun.ID = strings.Repeat("b", 64)
	recreated.Entries = trigger.List{{Name: "replacement-arm", On: BoxRecreated}}
	otherRun := start
	otherRun.Run.StartedAt = "run-two"
	launch := common
	launch.Event, launch.Holder, launch.LaunchToken, launch.Generation = SessionStarted, "holder", "token", 1
	foreground := launch
	foreground.Event, foreground.Entries = AgentSessionStarted, trigger.List{{Name: "late", On: AgentSessionStarted}}
	if err := first.record(ctx, launch); err == nil {
		t.Fatal("empty session observation accepted without a listener decision")
	}
	launch.Listener = &ListenerStart{Starter: ListenerRecipe, Enrollment: ListenerEnrollment{
		RoomID: managedchat.NewID(), MemberID: managedchat.NewID(), Wake: "mentions",
	}}
	for _, fact := range []LifecycleFact{recreated, start, otherRun, launch, foreground} {
		if err := first.record(ctx, fact); err != nil {
			t.Fatalf("record %s: %v", fact.Event, err)
		}
	}
	second := s.lifecycleFacts("box-only")
	if err := second.record(ctx, start); err != nil {
		t.Fatal(err)
	}
	receive := func() LifecycleFact {
		t.Helper()
		select {
		case observation := <-dispatched:
			return observation
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return LifecycleFact{}
		}
	}
	first.release()
	replacement, beforeLaunch, different, session := receive(), receive(), receive(), receive()
	arming := session.Arming
	if arming == nil || arming.Enrollment != launch.Listener.Enrollment || arming.Holder != launch.Holder ||
		replacement.Arming != arming || beforeLaunch.Arming != arming || different.Arming != nil {
		t.Fatalf("wrong release bindings: %+v %+v %+v %+v", replacement, beforeLaunch, different, session)
	}
	second.release()
	if got := receive(); got.Arming != nil || got.Origin != "box-only" {
		t.Fatalf("box-only release borrowed an earlier launch: %+v", got)
	}
	close(hook)
	if got := receive(); got.Arming != arming || got.Event != AgentSessionStarted || got.HookSessionID != "first" {
		t.Fatalf("late foreground lost the release's starter: %+v", got)
	}
}
