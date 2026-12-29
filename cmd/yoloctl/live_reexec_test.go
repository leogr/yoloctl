package main

import (
	"context"
	"os"
	"testing"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/testhome"
	"github.com/leogr/yoloctl/internal/vmapi"
)

// liveReexecEnv marks the children of an opt-in live test. Its real VM
// transport re-executes os.Executable() as `vm-internal …` (the Firecracker
// driver's helper and SSH bridge), which is this test binary; with the marker
// that invocation runs the CLI's own main instead of the tests. Only a live
// test sets it. Without it the invocation fails: an ordinary test has no VM.
const liveReexecEnv = "YOLOCTL_TEST_LIVE_REEXEC"

// The opt-in live test alone restores its explicitly supplied fixture homes.
var liveChatConfigHome, liveChatCacheHome string

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "controller-internal" && os.Args[2] == "worker" {
		runBughuntLB1Worker()
		os.Exit(2)
	}
	if len(os.Args) == 2 && os.Args[1] == importCatalogArgument {
		main() // the private host-import catalog worker
		os.Exit(2)
	}
	if len(os.Args) > 1 && os.Args[1] == "vm-internal" {
		if os.Getenv(liveReexecEnv) == "1" {
			main() // exits with the private command's status
		}
		os.Exit(2) // else this child would run all tests, and start itself again
	}
	if scenario := os.Getenv(standaloneSetupEnv); scenario != "" && len(os.Args) > 1 {
		os.Exit(standaloneSetup(scenario, os.Args[1] == "box"))
	}
	if os.Getenv(quitViewEnv) != "" && len(os.Args) > 1 && (os.Args[1] == "pane" || os.Args[1] == "box") {
		quitViewProgram(os.Args[1])
		os.Exit(0)
	}
	// Keep the caller's space pin out of the private test home. The terminal
	// fixture passes its own pin to the re-executed view.
	if os.Getenv(quitViewEnv) == "" {
		if err := os.Unsetenv("YOLOCTL_SPACE"); err != nil {
			panic(err)
		}
	}
	// Ordinary tests and their re-exec children use host routing by default.
	// Tests that exercise operator routing install their own client.
	loadOperatorClient = func() (*controller.OperatorClient, error) { return nil, nil }
	// A share is a mount of the space's VM. Here every folder stands for one, at
	// its own path, except where a test puts it elsewhere.
	vmapi.SharePlace = func(share string) string { return share }
	container.CheckFolderFn = func(context.Context, *spaceconfig.Config, string, bool) error { return nil }
	container.ReadFileFn = func(_ context.Context, shares *spaceconfig.Config, name string) ([]byte, error) {
		return os.ReadFile(shares.GuestPath(name))
	}
	container.MakeFolderFn = func(_ context.Context, _ *spaceconfig.Config, folder string) error { return os.MkdirAll(folder, 0o755) }
	liveChatConfigHome = os.Getenv("XDG_CONFIG_HOME")
	liveChatCacheHome = os.Getenv("XDG_CACHE_HOME")
	testhome.Run(m)
	if dir := boxUseCheckerBuild.dir; dir != "" {
		_ = os.RemoveAll(dir)
	}
}
