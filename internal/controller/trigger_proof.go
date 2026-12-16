package controller

import (
	"context"
	"crypto/sha256"
	"net"
	"strings"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/trigger"
)

// TriggerProof is created from a private lifecycle observation. It is
// inherited by the worker through WorkerInput, never taken from Request.
type TriggerProof struct {
	Invocation  string
	AttemptID   string
	DiskID      string
	Space       string
	Generation  string
	Source      string
	Declaration string
	Entry       string
	Event       trigger.Event
	Digest      [sha256.Size]byte
	Run         container.Run
	Holder      string
	LaunchToken string
	State       string
	Listener    *TriggerListenerProof
}

// TriggerListenerProof qualifies the saved action or controller-created default
// with the enrollment and generation of this holder.
type TriggerListenerProof struct {
	ListenerEnrollment
	Generation uint64
	Default    bool
}

type triggerProofKey struct{}

const triggerPrincipalPrefix = "trigger:"

func (p TriggerProof) Principal() Principal {
	return Principal{Box: p.Source, Incarnation: triggerPrincipalPrefix + p.Invocation}
}

func (p Principal) Trigger() bool {
	return !p.Admin() && strings.HasPrefix(p.Incarnation, triggerPrincipalPrefix)
}

func WithTriggerProof(ctx context.Context, proof *TriggerProof) context.Context {
	if proof == nil {
		return ctx
	}
	return context.WithValue(ctx, triggerProofKey{}, proof)
}

func TriggerProofFrom(ctx context.Context) *TriggerProof {
	proof, _ := ctx.Value(triggerProofKey{}).(*TriggerProof)
	return proof
}

// ServeTriggerConn obtains the principal from the controller that owns the
// invocation. The private peer only supplies ordinary controller frames.
func (s *Server) ServeTriggerConn(ctx context.Context, conn net.Conn, proof TriggerProof) {
	s.ServeConn(WithTriggerProof(ctx, &proof), conn, proof.Principal())
}
