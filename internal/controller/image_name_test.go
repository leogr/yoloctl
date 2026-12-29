package controller

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/imagename"
)

// Records and private images written before the names changed stay readable
// and removable. A new attempt uses only the current name.
func TestPrivateImageNamesOfEarlierBuilds(t *testing.T) {
	s := storeServer(t)
	for digit, prepared := range map[string]func(string) string{
		"a": imagename.Prepared,
		"b": func(job string) string { return "yoloctl/prepared/" + job },
	} {
		id := strings.Repeat(digit, 64)
		ref := prepared(id)
		phase := ImagePhase{PrivateVersion: 1, JobID: id, StableInput: strings.Repeat("c", 64), Attempt: strings.Repeat("d", 64), SolveRef: id, Incarnation: "earlier", PreparedRef: ref, Stage: "build"}
		r := Receipt{ID: id, Method: "image.job", State: "running", ProofVersion: 2, DiskID: s.DiskID, EffectPhase: EffectStarted, Image: &phase, Scope: writes(Resource{Kind: ResourceImages, Name: ref})}
		if err := phase.validate(r); err != nil {
			t.Errorf("%s: %v", ref, err)
		}
		phase.PreparedRef = prepared(strings.Repeat("e", 64))
		if err := phase.validate(r); err == nil {
			t.Errorf("%s accepted for another job", phase.PreparedRef)
		}
		name, err := canonicalImage(ref)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{name, strings.TrimSuffix(name, ":latest") + "-input-3:latest"} {
			if got, owned := ownedAttemptName(name); !owned || got != id {
				t.Errorf("ownedAttemptName(%q) = %q, %t", name, got, owned)
			}
			if ValidatePublicImageReference(name) == nil {
				t.Errorf("%s accepted as a public image", name)
			}
		}
	}
	if _, owned := ownedAttemptName("ghcr.io/yoloctl/prepared/" + strings.Repeat("a", 64) + ":latest"); owned {
		t.Error("an image of another registry counts as ours")
	}
}
