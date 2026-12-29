package vm

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/leogr/yoloctl/internal/spaceconfig"
)

func TestChatReplacementVerifiesDataAfterMedia(t *testing.T) {
	refusal := errors.New("data changed")
	for _, backend := range []string{"", "lima", "firecracker"} {
		var boot spaceconfig.Bootstrap
		boot.VM.Backend = backend
		calls := ""
		r := ChatReplacement{
			PrepareMedia: func(context.Context) error { calls += "media"; return nil },
			Verify: func(context.Context, *spaceconfig.Bootstrap, io.Writer) error {
				calls += " verify"
				return refusal
			},
		}
		resume, err := r.BeforeRemoval(t.Context(), &boot, io.Discard)
		wantCalls, wantErr := "media verify", refusal
		if backend == "firecracker" {
			wantCalls, wantErr = "", nil
		}
		if calls != wantCalls || !errors.Is(err, wantErr) || resume != nil {
			t.Fatalf("backend %q: calls %q, err %v, resume %t", backend, calls, err, resume != nil)
		}
	}
}
