package main

import (
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentsession"
)

// Finding 1, control (pi-cop1). The same lost holder on a first launch, but
// the person recreates the box without attaching first. The recreate proof
// closes the still "launched" launch and the conversation resumes. Only the
// attach, which records the loss as uncertain, makes the later recreate
// refuse.
func TestBughuntSessionsPiRecreateWithoutAttachResumes(t *testing.T) {
	f := newReplacementFixture(t)
	rec, err := f.launchOnce(f.cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	id := rec.Assigned.ID
	f.observeLast(f.cfg, id, time.Unix(150, 0), time.Unix(160, 0), "high", "claude-opus-5-5")
	f.unit["coder"] = false // the holder dies; its marker stays
	if got := f.record().Launch.State; got != agentsession.StateLaunched {
		t.Fatalf("before recreate: %s", got)
	}
	if err := f.reconcileReplacement(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.launchOnce(f.cfg, sessionStartOptions{}); err != nil {
		t.Fatalf("recreate without attach: %v", err)
	}
	bughuntResumes(t, f.identityFixture, id)
}
