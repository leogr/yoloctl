package vm

import (
	"context"
	"errors"
	"testing"
)

func TestSpaceOpenShellCheckCancellationKeepsContextError(t *testing.T) {
	capture := spaceOpenShellInitError{data: []byte("guest diagnostic")}
	err := (OpenShellProbe{}).contextError("check guest", context.Canceled, []string{"sudo", "probe"}, capture)
	if !errors.Is(err, context.Canceled) || err.Error() != "check guest: context canceled" {
		t.Fatal(err)
	}
}
