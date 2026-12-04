package agentbox

import (
	"context"
	"testing"
)

// A restart's completed stop reaches exactly one start of its operation.
func TestNativeRetirementIsTakenOnce(t *testing.T) {
	if takeNativeRetirement(t.Context()) != nil {
		t.Fatal("a context without a restart carries a retirement")
	}
	for _, zero := range []*NativeRetirement{nil, {}} {
		if ctx := WithNativeRetirement(t.Context(), zero); ctx != t.Context() || takeNativeRetirement(ctx) != nil {
			t.Fatal("a zero retirement was carried")
		}
	}
	retired := &NativeRetirement{run: &nativeRetiredRun{}}
	ctx := WithNativeRetirement(t.Context(), retired)
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	if takeNativeRetirement(child) != retired {
		t.Fatal("the start lost its restart's retirement")
	}
	if takeNativeRetirement(child) != nil || takeNativeRetirement(ctx) != nil {
		t.Fatal("a second start of the operation could use the retirement")
	}
}
