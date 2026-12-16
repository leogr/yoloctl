//go:build linux && (amd64 || arm64)

package vmguest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"slices"
	"syscall"
	"time"

	"github.com/leogr/yoloctl/internal/vmwire"
	"golang.org/x/sys/unix"
)

const chatClientPacket = 4096
const chatClientChild = "chat-client-child"

func parseChatClient(raw []byte) (vmwire.ChatClientRequest, error) {
	var req vmwire.ChatClientRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		return req, errors.New("invalid chat client request")
	}
	if err := d.Decode(new(json.RawMessage)); err != io.EOF {
		return req, errors.New("unexpected data after chat client request")
	}
	return req, req.Validate()
}

func relayChatClient(args []string) error {
	if len(args) != 1 || len(args[0]) > chatClientPacket {
		return errors.New("expected one chat client request")
	}
	if _, err := parseChatClient([]byte(args[0])); err != nil {
		return err
	}
	conn, err := net.DialUnix("unixpacket", nil, &net.UnixAddr{Name: vmwire.GuestChatClientControl, Net: "unixpacket"})
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	rights := unix.UnixRights(int(os.Stdin.Fd()), int(os.Stdout.Fd()), int(os.Stderr.Fd()))
	if _, _, err := conn.WriteMsgUnix([]byte(args[0]), rights, nil); err != nil {
		return err
	}
	var reply vmwire.ControlReply
	if err := json.NewDecoder(io.LimitReader(conn, chatClientPacket)).Decode(&reply); err != nil {
		return errors.New("chat client supervisor disconnected")
	}
	if reply.ExitStatus != 0 {
		return vmwire.ChatClientExit{Status: reply.ExitStatus}
	}
	if reply.Error != "" {
		return errors.New(reply.Error)
	}
	return nil
}

// chatClientExitStatus is the client's own exit status after it ran and
// exited, or 0 for any other outcome.
func chatClientExitStatus(err error) int {
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.Exited() {
		return exit.ExitCode()
	}
	return 0
}

func listenChatClients() error {
	ln, err := net.ListenUnix("unixpacket", &net.UnixAddr{Name: vmwire.GuestChatClientControl, Net: "unixpacket"})
	if err != nil {
		return err
	}
	if err := os.Chmod(vmwire.GuestChatClientControl, 0o600); err != nil {
		_ = ln.Close()
		return err
	}
	go func() {
		for {
			conn, err := ln.AcceptUnix()
			if err != nil {
				return
			}
			go unitManager.serveChatClient(conn)
		}
	}()
	return nil
}

func rootChatClientPeer(conn *net.UnixConn) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	ok := false
	if err := raw.Control(func(fd uintptr) {
		peer, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		ok = err == nil && peer.Uid == 0
	}); err != nil {
		return false
	}
	return ok
}

func takeChatClientFiles(raw []byte) ([]*os.File, error) {
	messages, err := unix.ParseSocketControlMessage(raw)
	if err != nil {
		return nil, err
	}
	var files []*os.File
	for _, message := range messages {
		fds, err := unix.ParseUnixRights(&message)
		if err != nil {
			closeChatFiles(files)
			return nil, err
		}
		for _, fd := range fds {
			files = append(files, os.NewFile(uintptr(fd), "chat relay pipe"))
		}
	}
	return files, nil
}

func verifyChatClientFiles(files []*os.File) error {
	if len(files) != 3 {
		return errors.New("chat client requires exactly three stream descriptors")
	}
	for i, f := range files {
		fd := int(f.Fd())
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			return err
		}
		flags, err := unix.FcntlInt(f.Fd(), unix.F_GETFL, 0)
		if err != nil {
			return err
		}
		// Features use /dev/null for input. Only pipes may carry output.
		mode := st.Mode & unix.S_IFMT
		if i == 0 && flags&unix.O_ACCMODE == unix.O_RDONLY &&
			(mode == unix.S_IFIFO || mode == unix.S_IFCHR && unix.Major(st.Rdev) == 1 && unix.Minor(st.Rdev) == 3) {
			continue
		}
		if i > 0 && mode == unix.S_IFIFO && flags&unix.O_ACCMODE == unix.O_WRONLY {
			continue
		}
		return errors.New("unexpected chat client stream descriptor")
	}
	return nil
}

func (m *unitRegistry) serveChatClient(conn *net.UnixConn) {
	defer func() { _ = conn.Close() }()
	if !rootChatClientPeer(conn) {
		return
	}
	_ = conn.SetReadDeadline(time.Now().Add(guestWaitTimeout))
	var raw [chatClientPacket]byte
	oob := make([]byte, unix.CmsgSpace(3*4))
	n, oobLen, flags, _, err := conn.ReadMsgUnix(raw[:], oob)
	if err != nil {
		return
	}
	files, err := takeChatClientFiles(oob[:oobLen])
	if err != nil {
		return
	}
	defer closeChatFiles(files)
	var reply vmwire.ControlReply
	req, err := parseChatClient(raw[:n])
	if flags&(unix.MSG_TRUNC|unix.MSG_CTRUNC) != 0 {
		err = errors.New("truncated chat client request")
	}
	if err == nil {
		err = verifyChatClientFiles(files)
	}
	if err == nil {
		_ = conn.SetReadDeadline(time.Time{})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			// No further client-control data is accepted. EOF cancels the
			// one process if its controller worker has gone away.
			var b [1]byte
			_, _ = conn.Read(b[:])
			cancel()
		}()
		err = m.runChatClient(ctx, req, files)
	}
	if err != nil {
		reply.Error = err.Error()
		reply.ExitStatus = chatClientExitStatus(err)
	}
	_ = conn.SetWriteDeadline(time.Now().Add(guestWaitTimeout))
	_ = json.NewEncoder(conn).Encode(reply)
}

func (m *unitRegistry) runChatClient(ctx context.Context, req vmwire.ChatClientRequest, streams []*os.File) error {
	spec, err := vmwire.ChatServiceUnit(req.DiskID, req.RoomID)
	if err != nil {
		return err
	}
	unit := m.lookup(spec.Name)
	if unit == nil || req.DiskID != m.boot.DiskID || !slices.Equal(unit.spec.Args, spec.Args) {
		return errors.New("chat service launch is unavailable")
	}
	unit.mu.Lock()
	if unit.launchID != req.LaunchID || unit.stopping || unit.retiring || unit.cmd == nil ||
		unit.cmd.Process.Signal(syscall.Signal(0)) != nil {
		unit.mu.Unlock()
		return errors.New("chat service launch changed before client admission")
	}
	// Start in the original daemon cgroup before watch may retire it. A
	// replacement must wait for this cgroup to become empty before binding
	// the same pathname endpoints.
	cmd, closeMounts, closeRoot, err := prepareChatClient(ctx, unit.boot, req)
	if err != nil {
		unit.mu.Unlock()
		return err
	}
	defer closeRoot()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = streams[0], streams[1], streams[2]
	fd, err := unix.Open(unitGroup(spec.Name), unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err == nil {
		cmd.SysProcAttr.UseCgroupFD, cmd.SysProcAttr.CgroupFD = true, fd
		err = startOwned(cmd)
		_ = unix.Close(fd)
	}
	unit.mu.Unlock()
	closeMounts()
	// Keep exactly the child's copy of the pipes. Clients can see EOF even
	// while the manager sends its separate exit status.
	closeChatFiles(streams)
	if err != nil {
		return err
	}
	err = cmd.Wait()
	ownedChildren.Delete(cmd.Process.Pid)
	return err
}
