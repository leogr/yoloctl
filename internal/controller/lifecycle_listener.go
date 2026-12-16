package controller

import (
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
)

type ListenerStarter string

const (
	ListenerRecipe     ListenerStarter = "recipe"
	ListenerNewSession ListenerStarter = "new-session"
	ListenerCodex      ListenerStarter = "codex-holder"
)

// ListenerEnrollment identifies the projected client at launch. Wake is the
// launch role's mode, used only when the action has no explicit override.
type ListenerEnrollment struct {
	RoomID   string
	MemberID string
	Wake     string
}

func (e ListenerEnrollment) Valid() bool {
	return layout.ValidateIdentity(e.RoomID) == nil && layout.ValidateIdentity(e.MemberID) == nil &&
		(e.Wake == "mentions" || e.Wake == "messages")
}

// ListenerStart is private worker evidence on session.started.
type ListenerStart struct {
	Starter    ListenerStarter
	Enrollment ListenerEnrollment
}

func (s ListenerStart) valid() bool {
	return s.Enrollment.Valid() && (s.Starter == ListenerRecipe || s.Starter == ListenerNewSession || s.Starter == ListenerCodex) ||
		s.Starter == ListenerNewSession && s.Enrollment == (ListenerEnrollment{})
}

// ListenerOpportunity belongs to one released operation and run. Only the
// serial dispatcher claims it. A foreground observer can carry it to a late
// event without moving the event's conditions into session.started.
type ListenerOpportunity struct {
	ListenerStart
	Holder      string
	LaunchToken string
	Generation  uint64
	Claimed     bool
}

type listenerRunKey struct {
	disk, space, box, declaration, container, startedAt string
}

func listenerKey(f LifecycleFact) listenerRunKey {
	return listenerRunKey{f.DiskID, f.Space, f.Box, f.DeclarationID, f.Run.ID, f.Run.StartedAt}
}

func bindListenerOpportunities(facts []LifecycleFact) {
	first := make(map[listenerRunKey]int)
	for i := range facts {
		fact := &facts[i]
		if fact.Event != SessionStarted || fact.Listener == nil {
			continue
		}
		key := listenerKey(*fact)
		if _, exists := first[key]; exists {
			continue
		}
		first[key] = i
		fact.Arming = &ListenerOpportunity{
			ListenerStart: *fact.Listener, Holder: fact.Holder,
			LaunchToken: fact.LaunchToken, Generation: fact.Generation,
		}
	}
	for i := range facts {
		fact := &facts[i]
		launchIndex, ok := first[listenerKey(*fact)]
		if !ok {
			continue
		}
		launch := &facts[launchIndex]
		if !container.SameRun(launch.Run, fact.Run) {
			continue
		}
		switch fact.Event {
		case BoxStarted, BoxRecreated, SessionStarted:
			fact.Arming = launch.Arming
		case AgentSessionStarted:
			if fact.Holder == launch.Holder && fact.LaunchToken == launch.LaunchToken && fact.Generation == launch.Generation {
				fact.Arming = launch.Arming
			}
		}
	}
}
