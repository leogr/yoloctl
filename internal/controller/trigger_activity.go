package controller

import (
	"errors"
	"slices"
	"time"

	"github.com/leogr/yoloctl/internal/trigger"
)

const triggerAttemptMethod = "trigger.run"

// TriggerRefusal is a fixed diagnostic that may reach the public attempt receipt.
type TriggerRefusal string

const (
	TriggerRecreateConfirmation  TriggerRefusal = "recreate-confirmation"
	TriggerInvocationUnavailable TriggerRefusal = "saved trigger invocation proof is unavailable"
	TriggerContextChanged        TriggerRefusal = "saved trigger no longer matches this controller and declaration"
	TriggerDeclarationChanged    TriggerRefusal = "saved trigger source declaration has changed"
	TriggerEntryChanged          TriggerRefusal = "saved trigger entry was changed or removed before this request"
	TriggerStoppedRunUnverified  TriggerRefusal = "saved trigger's source could not be verified as the stopped run"
	TriggerRunUnverified         TriggerRefusal = "saved trigger's observed source run could not be verified"
	TriggerRunChanged            TriggerRefusal = "saved trigger's observed source run has changed"
	TriggerRunStopped            TriggerRefusal = "saved trigger's observed source run has stopped"
	TriggerSessionUnverified     TriggerRefusal = "saved trigger's observed source session could not be verified"
	TriggerSessionChanged        TriggerRefusal = "saved trigger's observed source session has changed"
)

func (r TriggerRefusal) Error() string { return string(r) }

func (r TriggerRefusal) Known() bool {
	switch r {
	case TriggerRecreateConfirmation, TriggerInvocationUnavailable, TriggerContextChanged,
		TriggerDeclarationChanged, TriggerEntryChanged, TriggerStoppedRunUnverified,
		TriggerRunUnverified, TriggerRunChanged, TriggerRunStopped,
		TriggerSessionUnverified, TriggerSessionChanged:
		return true
	}
	return false
}

func TriggerRefusalFrom(err error) TriggerRefusal {
	var refusal TriggerRefusal
	if errors.As(err, &refusal) && refusal.Known() {
		return refusal
	}
	return ""
}

// TriggerAttempt contains the public evidence for one lifecycle action. ChildIDs
// name controller admissions, and Origin names the operation that observed
// the event when one exists.
type TriggerAttempt struct {
	Entry     string         `json:"entry"`
	Event     trigger.Event  `json:"event"`
	Origin    string         `json:"origin,omitempty"`
	Automatic bool           `json:"automatic,omitempty"`
	ChildIDs  []string       `json:"child_ids,omitempty"`
	Outcome   TriggerOutcome `json:"outcome"`
}

// TriggerOutcome comes from the binding stage and the private client result.
// Recipe reasons include literal stop text and validated recipe remedies.
type TriggerOutcome struct {
	Failure       string         `json:"failure,omitempty"`
	Recipe        string         `json:"recipe,omitempty"`
	Step          string         `json:"step,omitempty"`
	LiteralReason string         `json:"literal_reason,omitempty"`
	Refusal       TriggerRefusal `json:"refusal,omitempty"`
}

func (s *Server) BeginTriggerAttempt(proof TriggerProof, origin string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.beginRecordedExecution(Request{ID: proof.AttemptID, Method: triggerAttemptMethod, Dash: -1}, proof.Principal(), false,
		&TriggerAttempt{Entry: proof.Entry, Event: proof.Event, Origin: origin, Automatic: proof.Listener != nil && proof.Listener.Default})
}

func (s *Server) FinishTriggerAttempt(proof TriggerProof, status int, outcome TriggerOutcome) {
	s.settleTriggerAttempt(proof, status, &outcome)
}

func (s *Server) InterruptTriggerAttempt(proof TriggerProof) {
	s.settleTriggerAttempt(proof, 0, nil)
}

func (s *Server) settleTriggerAttempt(proof TriggerProof, status int, outcome *TriggerOutcome) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.triggerAttempt(proof.AttemptID, proof.Principal())
	if !ok {
		return
	}
	if outcome == nil {
		r.interrupt()
	} else {
		details := *r.Trigger
		details.Outcome = *outcome
		r.Trigger = &details
		r.Status = status
		r.State = "complete"
	}
	r.Finished = time.Now().UTC()
	_ = s.persistExecution(r, true)
}

func (s *Server) triggerAttempt(id string, principal Principal) (Receipt, bool) {
	entry := s.executions[id]
	if entry == nil || entry.settled {
		return Receipt{}, false
	}
	r := *entry.receipt
	return r, r.Method == triggerAttemptMethod && r.Trigger != nil && r.Principal == principal &&
		r.DiskID == s.DiskID && r.Generation == s.Hello.Generation
}

// The worker has just been admitted under the private principal. A status
// lookup or a refused request has no admission to link.
func (s *Server) linkTriggerChild(proof *TriggerProof, child Receipt) {
	if proof == nil || proof.AttemptID == "" || proof.Principal() != child.Principal {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.triggerAttempt(proof.AttemptID, child.Principal)
	if !ok {
		return
	}
	details := *r.Trigger
	details.ChildIDs = append(slices.Clone(details.ChildIDs), child.ID)
	r.Trigger = &details
	_ = s.persistExecution(r, false)
}
