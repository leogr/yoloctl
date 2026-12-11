package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/trigger"
)

func triggerDigest(entry trigger.Entry) ([sha256.Size]byte, error) {
	data, err := json.Marshal(entry)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	return sha256.Sum256(data), nil
}

func checkTriggerGrant(ctx context.Context, principal controller.Principal) (*controller.TriggerProof, error) {
	proof, native := controller.TriggerProofFrom(ctx), spaceenv.Current()
	if proof == nil || native == nil || proof.Invocation == "" || principal != proof.Principal() ||
		native.DiskID != proof.DiskID || native.Space != proof.Space || native.Generation != proof.Generation || proof.Declaration == "" {
		return nil, errors.New("saved trigger no longer matches this controller and declaration")
	}
	cfg, err := agentbox.Load(proof.Space, proof.Source)
	if err != nil || cfg.ID != proof.Declaration {
		return nil, errors.New("saved trigger source declaration has changed")
	}
	for _, entry := range cfg.Triggers {
		if entry.Name == proof.Entry && entry.On == proof.Event {
			digest, err := triggerDigest(entry)
			if err == nil && digest == proof.Digest {
				return proof, nil
			}
			break
		}
	}
	return nil, errors.New("saved trigger entry was changed or removed before this request")
}

func checkTriggerEffect(ctx context.Context, principal controller.Principal, req controller.Request) error {
	proof, err := checkTriggerGrant(ctx, principal)
	if err != nil {
		return err
	}
	source, err := triggerEffectsOnSource(req, *proof)
	if err != nil || !source {
		return err
	}
	client := container.New(proof.Space)
	inspected, err := client.Inspect(ctx, proof.Source)
	target := boxTarget{Absent: containerAbsenceProven(ctx, proof.Source, err)}
	if err == nil && inspected != nil {
		target = inspectedBoxTarget(inspected)
	}
	if err := checkTriggerSourceRun(proof, target); err != nil {
		return err
	}
	if proof.State == "stopped" {
		return nil
	}
	if proof.Holder != "" {
		live, err := holderUnitStateFn(ctx, client, proof.Source)
		if err != nil {
			return errors.New("saved trigger's observed source session could not be verified")
		}
		if !live {
			return errors.New("saved trigger's observed source session has changed")
		}
		marker, present, err := probeVMMarkerFn(ctx, client, proof.Source)
		if err != nil {
			return errors.New("saved trigger's observed source session could not be verified")
		}
		if !present || marker.Identity() != proof.Holder || marker.LaunchToken != proof.LaunchToken {
			return errors.New("saved trigger's observed source session has changed")
		}
	}
	if expected := container.ExpectedRunsFrom(ctx); expected != nil {
		expected.ExpectIfUnset(proof.Source, target.Run)
	}
	return nil
}

func inspectedBoxTarget(d *container.Details) boxTarget {
	return boxTarget{ID: d.ID, Present: true, Running: d.Running, Run: container.RunOf(d),
		RunUncertain: d.AmbiguousTaskStateObserved || d.Running && d.Status != "running",
		RunStopped:   d.InactiveTaskFieldsObserved}
}

func checkTriggerSourceRun(proof *controller.TriggerProof, target boxTarget) error {
	if proof.State == "stopped" {
		if provenStoppedRun(proof.Run, target) {
			return nil
		}
		return errors.New("saved trigger's source could not be verified as the stopped run")
	}
	if !target.Present || target.RunUncertain {
		return errors.New("saved trigger's observed source run could not be verified")
	}
	if !container.SameRun(proof.Run, target.Run) {
		return errors.New("saved trigger's observed source run has changed")
	}
	if !target.Running {
		return errors.New("saved trigger's observed source run has stopped")
	}
	return nil
}

// The worker has already decoded and validated these typed requests. The
// native lock still protects the target selectors used at the effect gate.
func triggerEffectsOnSource(req controller.Request, proof controller.TriggerProof) (bool, error) {
	switch req.Method {
	case "box.copy":
		return len(req.Args) == 2 && req.Args[1] == proof.Source, nil
	case "chat.enroll", "chat.connect", "chat.disconnect":
		var input struct{ Box string }
		if err := json.Unmarshal(req.Payload, &input); err != nil {
			return false, err
		}
		return input.Box == proof.Source, nil
	case "chat.revoke":
		var input chatRuntimeRequest
		if err := json.Unmarshal(req.Payload, &input); err != nil {
			return false, err
		}
		if input.MemberID == proof.Source {
			return true, nil
		}
		if input.MemberID == "" {
			return false, nil
		}
		store, err := nativeChatStoreFn()
		if err != nil {
			return false, err
		}
		room, err := store.Load()
		if err != nil {
			return false, err
		}
		member, err := room.RevokeTarget(input.MemberID)
		if err != nil {
			return false, fmt.Errorf("verify target of saved trigger: %w", err)
		}
		return member.BoxID == proof.Declaration && member.Name == proof.Source, nil
	}
	if strings.HasPrefix(req.Method, "chat.channel.") && len(req.Payload) > 0 {
		var input chatChannelRequest
		if err := json.Unmarshal(req.Payload, &input); err != nil {
			return false, err
		}
		if input.BoxID == proof.Declaration || input.Coordinator != nil && input.Coordinator.BoxID == proof.Declaration {
			return true, nil
		}
		for _, member := range input.Members {
			if member.BoxID == proof.Declaration {
				return true, nil
			}
		}
		return false, nil
	}
	return strings.HasPrefix(req.Method, "box.") && len(req.Args) > 0 && req.Args[0] == proof.Source, nil
}
