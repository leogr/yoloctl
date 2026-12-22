package main

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	vmhost "github.com/leogr/yoloctl/internal/vm"
)

// canceledVM is the deployment's VM when Ctrl+C arrives as it starts.
type canceledVM struct {
	controllerDeploymentVM // all other effects are unexpected
}

func (canceledVM) AccountDisk(ctx context.Context, _ string) (*vmhost.DiskInfo, error) {
	return nil, ctx.Err()
}

func TestCanceledSpaceCreateNamesTheCommandThatFinishesIt(t *testing.T) {
	shortYoloctlHome(t)
	stubOperatorClient(t, nil)
	calls := simulatedLima(t, limaDisks)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	deployment := newDeploymentVM
	t.Cleanup(func() { newDeploymentVM = deployment })
	newDeploymentVM = func() controllerDeploymentVM { cancel(); return canceledVM{} }

	root := newClientRootCmd()
	root.SetArgs([]string{"space", "create", "work", "--backend", "lima", "--account", "me", "--workdir", t.TempDir(), "--cpus", "2", "--memory", "2GiB", "--disk", "30GiB"})
	root.SetIn(strings.NewReader(""))
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	err := root.ExecuteContext(ctx)
	const want = "context canceled. Space work is saved. To finish creating it, run yoloctl space start work"
	if !errors.Is(err, context.Canceled) || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}

	// The command it names goes on to create the VM.
	newDeploymentVM = deployment
	err = runHostSpace(t, "start", "work")
	if raw, _ := os.ReadFile(calls); !strings.Contains(string(raw), "\ncreate ") {
		t.Fatalf("start never reached the VM creation: %v\n%s", err, raw)
	}
}
