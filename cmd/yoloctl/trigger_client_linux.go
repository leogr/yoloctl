package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"golang.org/x/sys/unix"
)

func runTriggerClient(ctx context.Context, args []string) int {
	if len(args) != 0 {
		return exitRuntime
	}
	// The route belongs to this process. Do not retain it across any unrelated
	// child exec or allow ordinary same-UID process inspection to acquire it.
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		return exitRuntime
	}
	for _, fd := range []int{3, 4, 5} {
		unix.CloseOnExec(fd)
	}
	boot := os.NewFile(4, "trigger startup")
	result := os.NewFile(5, "trigger result")
	defer func() { _ = result.Close() }()
	var input triggerClientInput
	decode := json.NewDecoder(boot)
	decode.DisallowUnknownFields()
	err := decode.Decode(&input)
	_ = boot.Close()
	identity, identityErr := controller.ExecutableIdentity()
	uid, gid := os.Geteuid(), os.Getegid()
	if err != nil || identityErr != nil || uid <= 0 || gid <= 0 || input.Hello.Bundle != identity ||
		input.Hello.Protocol != controller.ProtocolVersion || input.Hello.Generation == "" ||
		layout.ValidateName("space", input.Hello.Space) != nil || layout.ValidateIdentity(input.DiskID) != nil ||
		layout.ValidateName("box", input.Source) != nil || layout.ValidateName("trigger", input.Entry) != nil ||
		len(input.Argv) == 0 {
		return exitRuntime
	}
	route, err := controller.OpenTriggerRoute(os.NewFile(3, "trigger route"))
	if err != nil {
		return exitRuntime
	}
	defer func() { _ = route.Close() }()
	client := &triggerClient{startup: input, dial: func(ctx context.Context) (io.ReadWriteCloser, error) { return route.Dial(ctx) }}
	ctx = context.WithValue(ctx, triggerClientKey{}, client)
	root := newClientRootCmd()
	root.SetArgs(input.Argv)
	root.SetIn(strings.NewReader(""))
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SilenceErrors, root.SilenceUsage = true, true
	err = root.ExecuteContext(ctx)
	completion := client.completion(classifyError(err))
	if err := json.NewEncoder(result).Encode(completion); err != nil {
		return exitRuntime
	}
	return completion.Exit
}

func launchTriggerClient(ctx context.Context, native *spaceenv.Context, input triggerClientInput, handle func(context.Context, net.Conn)) (triggerClientResult, error) {
	if native == nil || native.UID <= 0 || native.GID <= 0 {
		return triggerClientResult{}, errors.New("trigger requires the space's non-root developer identity")
	}
	exe, err := os.Executable()
	if err != nil {
		return triggerClientResult{}, err
	}
	return runTriggerExecutable(ctx, exe, native.UID, native.GID, input, handle)
}

func runTriggerExecutable(ctx context.Context, exe string, uid, gid int, input triggerClientInput, handle func(context.Context, net.Conn)) (triggerClientResult, error) {
	private, err := os.MkdirTemp("", "yoloctl-trigger-")
	if err != nil {
		return triggerClientResult{}, err
	}
	defer func() { _ = os.RemoveAll(private) }()
	changeIdentity := os.Geteuid() != uid || os.Getegid() != gid
	if changeIdentity {
		if err := os.Chown(private, uid, gid); err != nil {
			return triggerClientResult{}, err
		}
	}
	route, peer, err := controller.TriggerRoutePair()
	if err != nil {
		return triggerClientResult{}, err
	}
	defer func() { _ = route.Close() }()
	defer func() { _ = peer.Close() }()
	bootRead, bootWrite, err := os.Pipe()
	if err != nil {
		return triggerClientResult{}, err
	}
	defer func() { _ = bootRead.Close() }()
	defer func() { _ = bootWrite.Close() }()
	resultRead, resultWrite, err := os.Pipe()
	if err != nil {
		return triggerClientResult{}, err
	}
	defer func() { _ = resultRead.Close() }()
	defer func() { _ = resultWrite.Close() }()
	pid := exec.CommandContext(ctx, exe, privateTriggerCommand)
	pid.Dir = private
	pid.Env = []string{"HOME=" + private, "XDG_CONFIG_HOME=" + filepath.Join(private, "config"), "PATH=/usr/bin:/bin", "YOLOCTL_TUI=1"}
	pid.ExtraFiles = []*os.File{peer, bootRead, resultWrite}
	if changeIdentity {
		pid.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: []uint32{}}}
	}
	if err := pid.Start(); err != nil {
		return triggerClientResult{}, err
	}
	_ = peer.Close()
	_ = bootRead.Close()
	_ = resultWrite.Close()
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { _ = route.Serve(workCtx, handle) }()
	go func() {
		defer func() { _ = bootWrite.Close() }()
		_ = json.NewEncoder(bootWrite).Encode(input)
	}()
	var result triggerClientResult
	readErr := json.NewDecoder(resultRead).Decode(&result)
	runErr := pid.Wait()
	if readErr != nil {
		return triggerClientResult{}, fmt.Errorf("trigger client returned no result: %w", errors.Join(runErr, readErr))
	}
	if result.Exit != pid.ProcessState.ExitCode() {
		return triggerClientResult{}, errors.New("trigger client result differs from process exit")
	}
	return result, nil
}
