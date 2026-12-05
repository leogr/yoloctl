package agentbox

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// The removal's own error carries no stage text: a chat migration gives its
// own guidance. Destroy and recreate add the box's stage only after a
// removal that failed.
func TestRemovalStageTextIsAddedOnlyByTheBoxCallers(t *testing.T) {
	failure := errors.New("native removal leftover check")
	described := 0
	newRemoval := func(result error) *NativeContainerRemoval {
		return &NativeContainerRemoval{
			cid:    strings.Repeat("c", 64),
			remove: func(context.Context) error { return result },
			describe: func(_ context.Context, err error) error {
				described++
				return errors.Join(err, errors.New("Box web is stopped and was not removed"))
			},
		}
	}
	before := errors.New("native destroy session holder withdrawal")
	r := newRemoval(failure)
	if got := r.DescribeBoxFailure(t.Context(), before); got != before || described != 0 {
		t.Fatal("an error from before the removal was described", got)
	}
	err := r.Remove(t.Context())
	if err != failure || strings.Contains(err.Error(), "Box web") {
		t.Fatal("the removal's own error carries stage text", err)
	}
	if got := r.DescribeBoxFailure(t.Context(), err); !errors.Is(got, failure) || !strings.Contains(got.Error(), "Box web is stopped") || described != 1 {
		t.Fatal("a failed removal was not described for the box", got)
	}
	ok := newRemoval(nil)
	if err := ok.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	create := errors.New("create the replacement")
	if got := ok.DescribeBoxFailure(t.Context(), create); got != create || described != 1 {
		t.Fatal("a failure after a successful removal was described", got)
	}
}

func TestBoxRemovalAdmissionTextIsOnlyForAdmissionRefusals(t *testing.T) {
	other := errors.New("native operator projection differs from original CID/box")
	if got := DescribeBoxRemovalAdmission(other); got != other {
		t.Fatal("a non-admission error was described", got)
	}
	refusal := &RemovalAdmissionRefusal{Box: "web", Err: errors.New("runtime folder entry refused")}
	if refusal.Error() != "runtime folder entry refused" {
		t.Fatal("the refusal itself carries the box text", refusal.Error())
	}
	got := DescribeBoxRemovalAdmission(refusal)
	if !errors.Is(got, refusal.Err) || !strings.HasSuffix(got.Error(), "Box web was not removed; its container, session and port forwards were not touched") {
		t.Fatal("admission text", got)
	}
}
