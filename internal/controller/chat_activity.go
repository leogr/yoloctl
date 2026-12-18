package controller

import (
	"context"
	"slices"
	"time"

	"github.com/leogr/yoloctl/internal/chatpublish"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
)

type ChatActivityScope uint8

const (
	ChatActivityBox ChatActivityScope = iota + 1
	ChatActivitySpace
)

// ChatActivityMethod explicitly selects the controller commands whose recorded
// failures can appear in chat. Internal receipts and new methods are silent.
// chat.stream is the person's own chat view (and chat export): its nick-held
// refusal and failures are shown there, so no channel gets a line for them.
func ChatActivityMethod(method string) ChatActivityScope {
	switch method {
	case "box.create", "box.copy", "box.start", "box.stop", "box.restart", "box.cache.clear",
		"box.destroy", "box.recreate", "box.reconcile", "box.edit.apply", "box.set",
		"box.exec", "box.attach", "chat.connect", "chat.disconnect":
		return ChatActivityBox
	case "audit.rules.import", "audit.rules.remove", "audit.rules.edit", "audit.enable", "audit.disable",
		"account.create", "account.edit.apply", "account.destroy", "account.secret.set", "account.secret.unset", "account.auth.import",
		"port.forward", "port.unforward", "image.build", "image.pull", "image.refresh", "image.prune", "agent.update", "space.storage.set",
		"chat.channel.create", "chat.channel.add", "chat.channel.remove", "chat.channel.delete", "chat.channel.archive",
		"chat.channel.open", "chat.channel.close",
		"chat.channel.restore", "chat.channel.purge", "chat.migrate.upgrade", "chat.data-mount.upgrade", "chat.ensure",
		"chat.enroll", "chat.revoke", "chat.nickname", "chat.state.ensure", "chat.state.enroll", "chat.state.revoke",
		"chat.artifact.upload", "account.observe", "box.declarations.upgrade", "box.upgrade.stop":
		return ChatActivitySpace
	default:
		return 0
	}
}

// ChatActivityFailure is the projection of a live command receipt allowed to
// reach the publisher. It carries no worker output, proof or request payload.
type ChatActivityFailure struct {
	ID, Method, Target string
	Asker              string
	Trigger, Recovered bool
	Exit               int
	Duration           time.Duration
}

type chatActivityNames struct {
	global bool
	boxes  []string
}

func (n chatActivityNames) overlaps(names []string) bool {
	for _, name := range names {
		if n.global || slices.Contains(n.boxes, name) {
			return true
		}
	}
	return false
}

func activityTarget(r Receipt) string {
	if layout.ValidateName("agentbox", r.Target) == nil {
		return r.Target
	}
	if r.Scope == nil || r.Scope.Global {
		return ""
	}
	var target string
	for _, w := range r.Scope.Writes {
		if w.Kind != ResourceBox {
			continue
		}
		if w.validate() != nil || target != "" && target != w.Name {
			return ""
		}
		target = w.Name
	}
	return target
}

func activityIdentityChange(r Receipt) chatActivityNames {
	switch r.Method {
	case "box.create", "box.copy", "box.destroy", "chat.enroll", "chat.revoke", "chat.state.enroll":
	default:
		return chatActivityNames{}
	}
	if r.EffectPhase == EffectWaiting {
		return chatActivityNames{}
	}
	if r.Scope == nil || r.Scope.Global {
		return chatActivityNames{global: true}
	}
	var names []string
	if layout.ValidateName("agentbox", r.Target) == nil {
		names = append(names, r.Target)
	}
	for _, w := range r.Scope.Writes {
		if w.Kind != ResourceBox {
			continue
		}
		if w.validate() != nil {
			return chatActivityNames{global: true}
		}
		names = append(names, w.Name)
	}
	return chatActivityNames{global: len(names) == 0, boxes: names}
}

func activityFailure(r Receipt, interrupted bool) ChatActivityFailure {
	exit := r.ExitStatus()
	recovered := r.State == "recovered" && r.Recovery != nil && r.Recovery.Disposition == DispositionRecordedCompletion
	if exit == 0 || !recovered && (r.State != "complete" || interrupted) {
		return ChatActivityFailure{}
	}
	var target string
	switch ChatActivityMethod(r.Method) {
	case ChatActivityBox:
		target = activityTarget(r)
		if target == "" {
			return ChatActivityFailure{}
		}
	case ChatActivitySpace:
	default:
		return ChatActivityFailure{}
	}
	return ChatActivityFailure{ID: r.ID, Method: r.Method, Target: target, Asker: r.Principal.Box,
		Exit: exit, Trigger: r.Principal.Trigger(), Recovered: recovered, Duration: r.Finished.Sub(r.Started)}
}

type chatActivityFinish struct {
	admitted uint64
	failure  ChatActivityFailure
	changed  chatActivityNames
}

// Finishes and the cursor share Server.mu. Only the single publisher reads
// the cursor; the ring also retains identity changes after they leave memory.
type chatActivityQueue struct {
	finishes [receiptLimit]chatActivityFinish
	finished uint64
	wake     chan struct{}
}

func (q *chatActivityQueue) oldest() uint64 {
	return q.finished - min(q.finished, receiptLimit) + 1
}

func (q *chatActivityQueue) at(sequence uint64) *chatActivityFinish {
	return &q.finishes[(sequence-1)%receiptLimit]
}

// StartChatActivity is called once before the controller accepts operations.
// resolve may return a zero post if there is no eligible room or audience.
func (s *Server) StartChatActivity(ctx context.Context, resolve func(ChatActivityFailure) (chatpublish.SystemPost, error)) {
	if s.PostChatSystem == nil {
		return
	}
	s.chatActivity = &chatActivityQueue{wake: make(chan struct{}, 1)}
	go s.publishChatActivity(ctx, resolve)
}

// finishChatActivity runs under Server.mu once, at live command finalization.
func (s *Server) finishChatActivity(r Receipt, admitted uint64, interrupted, recorded bool) {
	q := s.chatActivity
	if q == nil {
		return
	}
	finish := chatActivityFinish{admitted: admitted, changed: activityIdentityChange(r)}
	if _, collision := s.collisions[r.ID]; recorded && !collision {
		finish.failure = activityFailure(r, interrupted)
	}
	q.finished++
	*q.at(q.finished) = finish
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (s *Server) publishChatActivity(ctx context.Context, resolve func(ChatActivityFailure) (chatpublish.SystemPost, error)) {
	q := s.chatActivity
	next := uint64(1)
	for ctx.Err() == nil {
		s.mu.Lock()
		oldest := q.oldest()
		skipped := max(next, oldest) - next
		next += skipped
		sequence := next
		ready := sequence <= q.finished
		var candidate chatActivityFinish
		if ready {
			candidate = *q.at(next)
			next++
		}
		s.mu.Unlock()

		if skipped != 0 {
			logging.L().Warn("Chat Activity skipped overwritten command finishes", "actor", logging.Controller, "count", skipped)
		}
		if !ready {
			select {
			case <-ctx.Done():
				return
			case <-q.wake:
				continue
			}
		}
		failure := candidate.failure
		if failure.ID == "" {
			continue
		}
		post, err := resolve(failure)
		if err != nil {
			logging.L().Warn("Chat Activity could not resolve the room or declarations", "actor", logging.Controller, "request", failure.ID)
			continue
		}
		if post.To.Empty() {
			continue
		}
		if !s.chatActivityStillBound(sequence, candidate) {
			logging.L().Warn("Chat Activity dropped after receipt or box identity changed", "actor", logging.Controller, "request", failure.ID)
			continue
		}
		if ctx.Err() == nil {
			s.PostChatSystem(ctx, post)
		}
	}
}

// Recheck after resolving the room and declarations. A change that finished
// before admission cannot affect this command. A change granted after this
// check cannot redirect the immutable AIRC accounts already selected.
func (s *Server) chatActivityStillBound(sequence uint64, candidate chatActivityFinish) bool {
	failure := candidate.failure
	var names []string
	if failure.Target != "" {
		names = append(names, failure.Target)
	}
	if failure.Asker != "" && !failure.Trigger {
		names = append(names, failure.Asker)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	q := s.chatActivity
	_, collision := s.collisions[failure.ID]
	if sequence < q.oldest() || collision {
		return false
	}
	if len(names) == 0 {
		return true
	}
	if candidate.admitted+1 < q.oldest() {
		return false
	}
	for n := candidate.admitted + 1; n <= q.finished; n++ {
		if n != sequence && q.at(n).changed.overlaps(names) {
			return false
		}
	}
	for id, live := range s.executions {
		if id != failure.ID && !live.settled && activityIdentityChange(*live.receipt).overlaps(names) {
			return false
		}
	}
	return true
}
