package controller

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/trigger"
)

func TestTriggerActivityNeverReservesAndRetainsLateRecording(t *testing.T) {
	h := hello()
	dir := filepath.Join(t.TempDir(), "receipts")
	if err := os.WriteFile(dir, []byte("receipt storage unavailable"), 0600); err != nil {
		t.Fatal(err)
	}
	s := &Server{Hello: h, DiskID: "11111111111111111111111111111111", Receipts: Receipts{Dir: dir}}
	proof := TriggerProof{Invocation: "private-invocation", AttemptID: "public-attempt-01", Space: h.Space,
		Generation: h.Generation, DiskID: s.DiskID, Source: "source", Entry: "restore", Event: trigger.BoxStopped}
	s.BeginTriggerAttempt(proof, "origin-request-01")
	s.mu.Lock()
	_, blockers, _ := s.loadHolds("").conflict(nil)
	pending, pendingErr := s.operationView(proof.AttemptID, Principal{})
	_, privateErr := s.operationView(proof.AttemptID, proof.Principal())
	s.mu.Unlock()
	if len(blockers) != 0 || pendingErr != nil || pending.State != "pending" || privateErr == nil {
		t.Fatalf("pending attempt: blockers=%v record=%+v error=%v private=%v", blockers, pending, pendingErr, privateErr)
	}
	outcome := TriggerOutcome{Refusal: TriggerRecreateConfirmation}
	s.FinishTriggerAttempt(proof, 1, outcome)
	s.mu.Lock()
	memory, err := s.operationView(proof.AttemptID, Principal{})
	s.mu.Unlock()
	if err != nil || memory.Status != 1 || memory.State != "complete" || memory.Trigger.Outcome != outcome {
		t.Fatalf("fallback receipt = %+v, %v", memory, err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	err = s.flushExecutions()
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	stored, err := s.Receipts.Read(proof.AttemptID)
	if err != nil || stored.Status != 1 || !stored.RecordedLate || stored.Trigger.Outcome != outcome {
		t.Fatalf("stored receipt = %+v, %v", stored, err)
	}

	proof.Invocation, proof.AttemptID = "later-invocation", "public-attempt-02"
	s.BeginTriggerAttempt(proof, "")
	s.InterruptTriggerAttempt(proof)
	canceled, err := s.Receipts.Read(proof.AttemptID)
	if err != nil || canceled.State != "interrupted" || canceled.Trigger.Outcome != (TriggerOutcome{}) {
		t.Fatalf("canceled receipt = %+v, %v", canceled, err)
	}

	proof.Invocation, proof.AttemptID = "last-invocation", "public-attempt-03"
	s.BeginTriggerAttempt(proof, "")
	if _, err := s.Receipts.Recover(); err != nil {
		t.Fatal(err)
	}
	interrupted, err := s.Receipts.Read(proof.AttemptID)
	if err != nil || interrupted.State != "interrupted" || interrupted.Trigger.Entry != "restore" {
		t.Fatalf("interrupted receipt = %+v, %v", interrupted, err)
	}
}
