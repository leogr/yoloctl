//go:build linux && (amd64 || arm64)

package vmguest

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
	"strconv"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/vmwire"
	"golang.org/x/sys/unix"
)

const limaChatGatedChild = "client-child"

// LimaChatChild runs before controller initialization in a new PID namespace.
func LimaChatChild(args []string) error {
	if len(args) == 0 {
		return errors.New("missing confined chat child action")
	}
	switch args[0] {
	case chatServiceChild:
		return runChatServiceChild(args[1:])
	case chatImportChild:
		return runChatImportChild(args[1:])
	case limaChatGatedChild:
		gate := os.NewFile(uintptr(3+len(chatClientProjection)), "chat client admission")
		var ready [1]byte
		_, err := io.ReadFull(gate, ready[:])
		_ = gate.Close()
		if err != nil || ready[0] != 1 {
			return errors.New("chat client admission was withdrawn")
		}
		return runChatClientChild(args[1:])
	default:
		return errors.New("unknown confined chat child action")
	}
}

// LimaChatUnit is the root-only systemd adapter. The peer must use the
// exact fixed chat descriptor, with no executable or options from callers.
func LimaChatUnit(ctx context.Context, boot vmwire.Boot, req vmwire.UnitRequest) (string, error) {
	return dispatchLimaChatUnit(ctx, boot, req, verifyLimaChatProfile, quiesceLimaChat)
}

func dispatchLimaChatUnit(ctx context.Context, boot vmwire.Boot, req vmwire.UnitRequest, profile func(bool) error, quiesce func(context.Context, string, bool) error) (string, error) {
	if req.Action == vmwire.ChatServiceCapabilityAction {
		if err := profile(true); err != nil {
			if errors.Is(err, errLimaChatUnavailable) {
				return vmwire.ChatServiceUnavailable, nil
			}
			return "", err
		}
		return vmwire.ChatServiceCapability, nil
	}
	if !vmwire.ChatServiceUnitName(req.Unit.Name) {
		return "", errors.New("invalid Lima chat unit name")
	}
	retire := req.Action == vmwire.ChatArchiveCheckAction || req.Action == vmwire.ChatArchiveStopAction || req.Action == "stop"
	if err := profile(!retire); err != nil {
		return "", err
	}
	switch req.Action {
	case "start", vmwire.ChatArchiveCheckAction, vmwire.ChatArchiveStopAction:
		diskID, roomID, err := vmwire.ChatServiceBinding(req.Unit)
		if err != nil || diskID != boot.DiskID {
			return "", errors.New("the Lima chat unit does not identify this guest's native disk")
		}
		if req.Action != "start" {
			return "", quiesce(ctx, req.Unit.Name, req.Action == vmwire.ChatArchiveStopAction)
		}
		return "", startLimaChat(ctx, req.Unit.Name, diskID, roomID)
	case "process":
		unit, err := observeLimaChat(ctx, req.Unit.Name)
		if err != nil {
			return "", err
		}
		raw, err := json.Marshal(unit.process)
		return string(raw), err
	case "stop":
		return "", quiesce(ctx, req.Unit.Name, true)
	default:
		return "", errors.New("unknown Lima chat service action")
	}
}

func runLimaSystemd(ctx context.Context, cmd string, args ...string) error {
	out, err := exec.CommandContext(ctx, cmd, args...).CombinedOutput()
	if err == nil {
		return nil
	}
	err = fmt.Errorf("%s: %w", cmd, err)
	if said := strings.TrimSpace(string(out)); said != "" {
		err = fmt.Errorf("%w: %s", err, said)
	}
	return err
}

// startLimaChat starts the supervisor's unit. systemd-run --quiet doesn't say why
// a service ended before it was ready, so the supervisor leaves its own reason in
// a private file of this start. The chat program's output stays in the journal: it
// can quote the room's configuration.
func startLimaChat(ctx context.Context, unit, diskID, roomID string) error {
	var reason string
	if file, err := os.CreateTemp("", "yoloctl-chat-start-"); err == nil {
		reason = file.Name()
		defer func() { _ = os.Remove(reason) }()
		_ = file.Close()
	}
	err := runLimaSystemd(ctx, "systemd-run", "--quiet", "--collect", "--unit", unit,
		"--property=Type=notify", "--property=NotifyAccess=main", "--property=KillMode=control-group",
		"--", vmwire.GuestBinary, vmwire.LimaChatCommand, "server", diskID, roomID, reason)
	if err != nil {
		if raw, readErr := os.ReadFile(reason); readErr == nil && len(raw) != 0 {
			return fmt.Errorf("%w: %s", err, raw)
		}
	}
	return err
}

// leaveLimaChatReason never creates the file: without it nobody reads the reason.
func leaveLimaChatReason(path string, err error) {
	if file, openErr := os.OpenFile(path, os.O_WRONLY|unix.O_NOFOLLOW, 0); openErr == nil {
		_, _ = file.WriteString(err.Error())
		_ = file.Close()
	}
}

type limaChatUnit struct {
	process vmwire.UnitProcess
	group   string
}

// LimaChatProcess reads the service's state from systemd and changes nothing.
func LimaChatProcess(ctx context.Context, name string) (vmwire.UnitProcess, error) {
	unit, err := observeLimaChat(ctx, name)
	return unit.process, err
}

func observeLimaChat(ctx context.Context, name string) (limaChatUnit, error) {
	cmd := exec.CommandContext(ctx, "systemctl", "show", "--no-pager", "--all",
		"--property=Id,LoadState,ActiveState,MainPID,InvocationID,ControlGroup", "--", name)
	raw, err := cmd.Output()
	if cause := ctx.Err(); cause != nil {
		return limaChatUnit{}, cause
	}
	unit, absent, parseErr := parseLimaChatUnit(name, string(raw))
	if parseErr != nil {
		return limaChatUnit{}, errors.Join(parseErr, err)
	}
	if err != nil {
		var exit *exec.ExitError
		if !absent || !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return limaChatUnit{}, err
		}
	}
	return unit, nil
}

func parseLimaChatUnit(name, raw string) (limaChatUnit, bool, error) {
	var unit limaChatUnit
	properties := make(map[string]string, 6)
	for line := range strings.SplitSeq(strings.TrimSuffix(raw, "\n"), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if _, seen := properties[key]; seen || !ok {
			return unit, false, errors.New("invalid Lima chat unit properties")
		}
		properties[key] = value
	}
	pid, err := strconv.Atoi(properties["MainPID"])
	if len(properties) != 6 || properties["Id"] != name || !vmwire.ChatServiceUnitName(name) || err != nil || pid < 0 || pid == 1 {
		return unit, false, errors.New("cannot establish the Lima chat unit identity")
	}
	unit.group = properties["ControlGroup"]
	if unit.group != "" && unit.group != "/system.slice/"+name {
		return unit, false, errors.New("unexpected Lima chat unit control group")
	}
	unit.process = vmwire.UnitProcess{Name: name, State: properties["ActiveState"], PID: pid, LaunchID: properties["InvocationID"]}
	if unit.process.LaunchID == strings.Repeat("0", 32) {
		unit.process.LaunchID = ""
	}
	switch unit.process.State {
	case "active":
		if properties["LoadState"] != "loaded" || pid <= 1 || unit.group == "" || layout.ValidateIdentity(unit.process.LaunchID) != nil {
			return unit, false, errors.New("active Lima chat unit is missing its invocation identity")
		}
	case "inactive", "failed":
		if pid != 0 {
			return unit, false, errors.New("inactive Lima chat unit has a main process")
		}
	case "activating", "deactivating":
	default:
		return unit, false, errors.New("unknown Lima chat unit state")
	}
	switch properties["LoadState"] {
	case "loaded":
		return unit, false, nil
	case "not-found":
		if unit.process.State == "inactive" && unit.group == "" && unit.process.LaunchID == "" {
			return unit, true, nil
		}
	}
	return unit, false, errors.New("cannot establish Lima chat unit load state")
}

func quiesceLimaChat(ctx context.Context, name string, stop bool) error {
	unit, err := observeLimaChat(ctx, name)
	if err != nil {
		return err
	}
	group := filepath.Join("/sys/fs/cgroup/system.slice", name)
	switch unit.process.State {
	case "inactive", "failed":
		return chatArchiveGroupEmpty(group)
	}
	if !stop {
		return errors.New("managed chat service has not stopped; use space export --stop")
	}
	if unit.process.State == "active" {
		if verified, err := limaChatDaemon(unit.process.PID, unit.group); err != nil || !verified {
			return errors.Join(errors.New("cannot establish the installed Lima chat writer's identity"), err)
		}
	}
	oldGroup, err := openChatProjection(group, true)
	if err != nil {
		return fmt.Errorf("cannot pin the running Lima chat writer's cgroup: %w", err)
	}
	defer func() { _ = oldGroup.Close() }()
	if err := runLimaSystemd(ctx, "systemctl", "stop", "--", name); err != nil {
		return err
	}
	unit, err = observeLimaChat(ctx, name)
	if err != nil {
		return err
	}
	if unit.process.State != "inactive" && unit.process.State != "failed" {
		return errors.New("managed chat writer is still running after stop")
	}
	raw, err := readStoppedLimaChatGroup(oldGroup)
	if err != nil {
		return err
	}
	if len(raw) != 0 && !strings.Contains("\n"+string(raw), "\npopulated 0\n") {
		return errors.New("the retired Lima chat cgroup still has processes")
	}
	return chatArchiveGroupEmpty(group)
}

func readStoppedLimaChatGroup(group *os.File) ([]byte, error) {
	fd, err := unix.Openat(int(group.Fd()), "cgroup.events", unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ENODEV) {
		return nil, nil // systemd removed the captured cgroup
	}
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), "captured Lima chat cgroup")
	defer func() { _ = file.Close() }()
	raw, err := io.ReadAll(file)
	if errors.Is(err, unix.ENODEV) {
		return nil, nil
	}
	return raw, err
}

// LimaChatServer supervises the chat program. A failure before the service is
// ready leaves its reason in the file that startLimaChat made for it.
func LimaChatServer(ctx context.Context, boot vmwire.Boot, diskID, roomID, reason string) (err error) {
	started := false
	defer func() {
		if err != nil && !started {
			leaveLimaChatReason(reason, err)
		}
	}()
	spec, err := vmwire.ChatServiceUnit(diskID, roomID)
	if err != nil {
		return err
	}
	if err := limaChatServiceAvailable(); err != nil {
		return err
	}
	stage := filepath.Dir(vmwire.GuestControl)
	if err := os.MkdirAll(stage, 0o700); err != nil {
		return err
	}
	if err := protectedLimaChatPath(stage, unix.S_IFDIR|0o700); err != nil {
		return err
	}
	cmd, release, cleanup, err := prepareChatService(boot, spec)
	if err != nil {
		return err
	}
	defer cleanup()
	defer release()
	cmd.Args = append([]string{cmd.Args[0], vmwire.LimaChatCommand, "child"}, cmd.Args[1:]...)
	// Keep the journal socket in the supervisor, never in the sandbox.
	cmd.Stdout, cmd.Stderr = io.MultiWriter(os.Stdout), io.MultiWriter(os.Stderr)
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	release()
	pid := cmd.Process.Pid
	group := "/system.slice/" + spec.Name
	ready, cancel := context.WithTimeout(ctx, guestWaitTimeout)
	defer cancel()
	if err := waitLimaChatDaemon(ready, cmd, func() (bool, error) { return limaChatDaemon(pid, group) }); err != nil {
		return err
	}
	socket := os.Getenv("NOTIFY_SOCKET")
	if socket == "" {
		return errors.New("the Lima chat service requires systemd notification")
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(conn, "MAINPID=%d\nREADY=1", pid)
	_ = conn.Close()
	if err != nil {
		return err
	}
	started = true
	return cmd.Wait()
}

func limaChatMember(pid int, group string) error {
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cgroup"))
	if err != nil {
		return err
	}
	if string(raw) != "0::"+group+"\n" {
		return errors.New("process is outside the verified Lima chat unit")
	}
	return nil
}

func limaChatDaemon(pid int, group string) (bool, error) {
	if err := limaChatMember(pid, group); err != nil {
		return false, err
	}
	want, err := os.Stat(vmwire.GuestAIRCServer)
	if err != nil {
		return false, err
	}
	got, err := os.Stat(filepath.Join("/proc", strconv.Itoa(pid), "exe"))
	if err != nil {
		return false, err
	}
	return os.SameFile(want, got), nil
}

// waitLimaChatDaemon waits until the started child runs the chat program.
func waitLimaChatDaemon(ctx context.Context, cmd *exec.Cmd, running func() (bool, error)) error {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		ready, err := running()
		if errors.Is(err, os.ErrNotExist) {
			// An exec from any thread but the first leaves a live process without
			// /proc/PID/exe for a moment. Only an ended child is a failure.
			var ended unix.Siginfo
			if waitErr := unix.Waitid(unix.P_PID, cmd.Process.Pid, &ended, unix.WEXITED|unix.WNOHANG|unix.WNOWAIT, nil); waitErr != nil {
				return errors.Join(err, waitErr)
			}
			if ended.Signo == 0 {
				err = nil
			} else if childErr := cmd.Wait(); childErr != nil {
				return childErr
			}
		}
		if err != nil || ready {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func LimaChatClient(ctx context.Context, boot vmwire.Boot, raw string) error {
	if err := limaChatServiceAvailable(); err != nil {
		return err
	}
	req, err := parseChatClient([]byte(raw))
	if err != nil {
		return err
	}
	spec, err := vmwire.ChatServiceUnit(req.DiskID, req.RoomID)
	if err != nil || req.DiskID != boot.DiskID {
		return errors.New("chat client does not identify this guest's native disk")
	}
	unit, err := observeLimaChat(ctx, spec.Name)
	if err != nil {
		return err
	}
	if unit.process.State != "active" || unit.process.LaunchID != req.LaunchID {
		return errors.New("the Lima chat launch changed before client admission")
	}
	if ok, err := limaChatDaemon(unit.process.PID, unit.group); err != nil || !ok {
		return errors.Join(errors.New("cannot establish the Lima chat daemon identity"), err)
	}
	group, err := openChatProjection("/sys/fs/cgroup"+unit.group, true)
	if err != nil {
		return err
	}
	defer func() { _ = group.Close() }()
	cmd, release, cleanup, err := prepareChatClient(ctx, boot, req)
	if err != nil {
		return err
	}
	defer cleanup()
	defer release()
	gate, allow, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = gate.Close(); _ = allow.Close() }()
	cmd.ExtraFiles = append(cmd.ExtraFiles, gate)
	cmd.SysProcAttr.UseCgroupFD = true
	cmd.SysProcAttr.CgroupFD = int(group.Fd())
	cmd.Args = append([]string{cmd.Args[0], vmwire.LimaChatCommand, "child", limaChatGatedChild}, cmd.Args[2:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout, cmd.Stderr = io.MultiWriter(os.Stdout), io.MultiWriter(os.Stderr)
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	release()
	_ = gate.Close()
	current, err := observeLimaChat(ctx, spec.Name)
	if err != nil {
		return err
	}
	if current != unit {
		return errors.New("the Lima chat launch changed during client admission")
	}
	if ok, err := limaChatDaemon(current.process.PID, current.group); err != nil || !ok {
		return errors.Join(errors.New("the Lima chat daemon changed during client admission"), err)
	}
	if err := limaChatMember(cmd.Process.Pid, unit.group); err != nil {
		return err
	}
	if _, err := allow.Write([]byte{1}); err != nil {
		return err
	}
	_ = allow.Close()
	if err := cmd.Wait(); err != nil {
		if status := chatClientExitStatus(err); status != 0 {
			return vmwire.ChatClientExit{Status: status}
		}
		return err
	}
	return nil
}

func limaChatKernel() error {
	var st unix.Statfs_t
	if err := unix.Statfs("/sys/fs/cgroup", &st); err != nil {
		return err
	}
	if st.Type != unix.CGROUP2_SUPER_MAGIC {
		return errLimaChatUnavailable
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(pair[0]); _ = unix.Close(pair[1]) }()
	pidFD, err := unix.GetsockoptInt(pair[0], unix.SOL_SOCKET, unix.SO_PEERPIDFD)
	if errors.Is(err, unix.ENOPROTOOPT) || errors.Is(err, unix.EINVAL) {
		return errLimaChatUnavailable
	}
	if err != nil {
		return err
	}
	return unix.Close(pidFD)
}
