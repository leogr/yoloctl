//go:build libkrun && (linux || darwin)

package libkrun

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/sshtransport"
	"golang.org/x/crypto/ssh"
)

// SSH uses only the selected VM's pinned host key and private client identity.
// It is invoked by the CLI's private exec transport, never by an installed daemon.
func SSH(ctx context.Context, name, workdir string, args []string, pty bool) error {
	dir, err := (Driver{}).InstanceDir(name)
	if err != nil {
		return err
	}
	state, err := readState(dir)
	if err != nil {
		return err
	}
	live, err := state.Helper.alive()
	if err != nil {
		return err
	}
	if !live {
		return errors.New("VM helper is stopped")
	}
	live, err = state.VM.alive()
	if err != nil {
		return err
	}
	if !live || state.LaunchPending {
		return errors.New("VM is not ready")
	}
	if err = checkHostStoragePause(ctx, state); err != nil {
		return err
	}
	config, err := guestClientConfig(dir)
	if err != nil {
		return err
	}
	conn, err := dialPrivate(ctx, state.Dir, "ssh")
	if err != nil {
		return err
	}
	return sshtransport.RunWithContextDeadline(ctx, conn, config, remoteCommand(workdir, args), pty, os.Stdin, os.Stdout, os.Stderr)
}

// dialGuestSSH is the helper's in-process connection to the VM it owns. It
// uses the same pinned identity and caller context as SSH.
func dialGuestSSH(ctx context.Context, dir, runtime string) (*ssh.Client, error) {
	config, err := guestClientConfig(dir)
	if err != nil {
		return nil, err
	}
	conn, err := dialPrivate(ctx, runtime, "ssh")
	if err != nil {
		return nil, err
	}
	return sshtransport.ConnectWithContextDeadline(ctx, conn, config)
}

func guestClientConfig(dir string) (*ssh.ClientConfig, error) {
	raw, err := safepath.ReadFile(dir, "id_ed25519", 16384)
	if err != nil {
		return nil, fmt.Errorf("restore access to the VM's original id_ed25519 file (%w)", err)
	}
	signer, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		return nil, fmt.Errorf("restore the original %s (invalid VM client identity)", filepath.Join(dir, "id_ed25519"))
	}
	raw, err = safepath.ReadFile(dir, "known_hosts", 16384)
	if err != nil {
		return nil, fmt.Errorf("restore access to the VM's original known_hosts file (%w)", err)
	}
	marker, hosts, key, _, rest, err := ssh.ParseKnownHosts(raw)
	if err != nil || marker != "" || len(hosts) != 1 || hosts[0] != "microvm" || len(strings.TrimSpace(string(rest))) != 0 {
		return nil, fmt.Errorf("restore the original %s (invalid VM host identity)", filepath.Join(dir, "known_hosts"))
	}
	return &ssh.ClientConfig{User: "yolo", Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: ssh.FixedHostKey(key)}, nil
}

func remoteCommand(workdir string, args []string) string {
	tail := make([]string, len(args))
	for i, a := range args {
		tail[i] = quote(a)
	}
	command := strings.Join(tail, " ")
	if workdir != "" {
		if command == "" {
			command = "exec ${SHELL:-/bin/sh} -l"
		}
		command = "cd -- " + quote(workdir) + " && " + command
	}
	return command
}

func dialPrivate(ctx context.Context, dir, name string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(dir, name))
}

func fail(_ context.Context, e error) *exec.Cmd {
	return &exec.Cmd{Path: "yoloctl-vm-error", Err: e}
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

func (d Driver) Shell(ctx context.Context, name, workdir string, args []string) *exec.Cmd {
	return d.shell(ctx, name, workdir, args, len(args) == 0)
}

func (d Driver) shell(ctx context.Context, name, workdir string, args []string, pty bool) *exec.Cmd {
	exe, err := os.Executable()
	if err != nil {
		return fail(ctx, err)
	}
	mode := "pipe"
	if pty {
		mode = "tty"
	}
	tail := []string{"vm-internal", "libkrun-ssh", name, workdir, mode}
	tail = append(tail, args...)
	return exec.CommandContext(ctx, exe, tail...)
}

func (d Driver) CopyTo(ctx context.Context, name, src, dst string) error {
	f, e := os.Open(src)
	if e != nil {
		return e
	}
	defer func() { _ = f.Close() }()
	cmd := d.Shell(ctx, name, "", []string{"sh", "-c", "umask 077; cat > " + quote(dst)})
	cmd.Stdin = f
	out, e := cmd.CombinedOutput()
	if e != nil {
		return fmt.Errorf("copy VM file: %w: %s", e, out)
	}
	return nil
}

func (d Driver) ControllerService(ctx context.Context, name, action string) *exec.Cmd {
	switch action {
	case "state", "stop", "start", "install":
		return d.Shell(ctx, name, "", []string{"sudo", "/sbin/yoloctl-init", "controller", action})
	default:
		return fail(ctx, errors.New("invalid controller service action"))
	}
}

func (d Driver) InteractiveShell(ctx context.Context, name string, args []string) *exec.Cmd {
	return d.shell(ctx, name, "", args, true)
}
