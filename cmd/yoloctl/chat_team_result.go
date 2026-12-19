package main

import (
	"context"
	"errors"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
)

const (
	teamSkipped = "skipped"
	teamDone    = "done"
	teamFailed  = "failed"
	teamUnknown = "unknown"
)

// teamBoxOutcome records only effects this command actually reached. A
// started agent is not evidence that its asynchronous listener registered.
// A manifest receipt uses the same states as the human-facing output.
type teamBoxOutcome struct {
	Declaration       string `json:"declaration"`
	MembershipSaved   string `json:"membership_saved"`
	MembershipApplied string `json:"membership_applied"`
	Invitation        string `json:"invitation"`
	Container         string `json:"container"`
	Session           string `json:"session"`
	Client            string `json:"client"`
	Listener          string `json:"listener"`
	name              string
}

type teamOutcomeKey struct{}

func withTeamBoxOutcome(ctx context.Context, name string, active bool) (context.Context, *teamBoxOutcome) {
	if !active {
		return ctx, nil
	}
	r := &teamBoxOutcome{name: name, Declaration: teamSkipped, MembershipSaved: teamSkipped, MembershipApplied: teamSkipped, Invitation: teamSkipped, Container: teamSkipped, Session: teamSkipped, Client: teamSkipped, Listener: teamSkipped}
	return context.WithValue(ctx, teamOutcomeKey{}, r), r
}

func teamOutcome(ctx context.Context) *teamBoxOutcome {
	r, _ := ctx.Value(teamOutcomeKey{}).(*teamBoxOutcome)
	return r
}

func teamEffectStatus(err error) string {
	if err == nil {
		return teamDone
	}
	var commit *atomicfile.CommitError
	var runUnknown *container.RunUnknown
	if errors.As(err, &runUnknown) || cliUncertain(err) || workerEffectsUncertain(err) || errors.As(err, &commit) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return teamUnknown
	}
	return teamFailed
}

func (r *teamBoxOutcome) declaration(err error) {
	if r != nil {
		var saved *agentbox.SavedDeclarationError
		if errors.As(err, &saved) {
			r.Declaration = teamDone
		} else {
			r.Declaration = teamEffectStatus(err)
		}
	}
}
func (r *teamBoxOutcome) enrollment(outcome enrollOutcome, err error) {
	if r == nil {
		return
	}
	if outcome.Target.MemberID == "" {
		r.MembershipSaved = teamEffectStatus(err)
		return
	}
	r.MembershipSaved = teamDone
	if outcome.MembershipApplied {
		r.MembershipApplied = teamDone
	} else {
		r.MembershipApplied = teamUnknown
	}
	if outcome.Invitations != nil {
		group := outcome.Invitations
		switch {
		case len(group.Completed) > 0 && group.Failed == nil && len(group.Unattempted) == 0:
			r.Invitation = teamDone
		case group.Failed != nil && group.Failed.State == "refused":
			r.Invitation = teamFailed
		case group.Failed != nil:
			r.Invitation = teamUnknown
		}
	}
}
func (r *teamBoxOutcome) container(err error) {
	if r != nil {
		r.Container = teamEffectStatus(err)
	}
}
func (r *teamBoxOutcome) session(err error) {
	if r == nil {
		return
	}
	r.Session = teamEffectStatus(err)
}
func (r *teamBoxOutcome) listenerStarted(listener *controller.ListenerStart) {
	if r != nil && listener != nil {
		r.Listener = teamUnknown
	}
}

func (r *teamBoxOutcome) client(err error) {
	if r == nil || errors.Is(err, errNotChatParticipant) {
		return
	}
	var stopped chatConnectStopped
	if errors.As(err, &stopped) {
		r.Client = teamFailed
		return
	}
	var uncertain chatConnectUncertain
	if errors.As(err, &uncertain) {
		r.Client = teamUnknown
		return
	}
	r.Client = teamEffectStatus(err)
}
func (r *teamBoxOutcome) publish() {
	if r == nil || (r.Declaration == teamSkipped && r.MembershipSaved == teamSkipped) {
		return
	}
	cliNotice(logging.Box, "box %s effects: declaration %s, membership saved %s, membership applied %s, invitation %s, container %s, session %s, client %s, listener %s", r.name, r.Declaration, r.MembershipSaved, r.MembershipApplied, r.Invitation, r.Container, r.Session, r.Client, r.Listener)
	if r.Listener == teamUnknown {
		cliNotice(logging.Chat, "Check the listener in the box with airc status space.")
	}
}
