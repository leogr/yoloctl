//go:build linux && (amd64 || arm64)

package vmguest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmwire"
	"golang.org/x/sys/unix"
)

func chatServiceAvailable() error {
	for _, path := range []string{vmwire.GuestAIRCServer, vmwire.GuestAIRCClient} {
		binary, err := openChatProjection(path, false)
		if err != nil {
			return err
		}
		var st unix.Stat_t
		err = unix.Fstat(int(binary.Fd()), &st)
		_ = binary.Close()
		if err != nil {
			return err
		}
		if st.Uid != 0 || st.Gid != 0 || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&0o7777 != 0o755 || st.Size == 0 {
			return fmt.Errorf("chat service image has an invalid executable: %s", path)
		}
	}
	return nil
}

func runChatServiceChild(args []string) error {
	if len(args) != 2 || os.Getppid() != 0 {
		return errors.New("invalid chat service child invocation")
	}
	uid, uidErr := strconv.Atoi(args[0])
	gid, gidErr := strconv.Atoi(args[1])
	if uidErr != nil || gidErr != nil || uid <= 0 || gid <= 0 {
		return errors.New("invalid chat service credentials")
	}
	return execChatSandbox(uid, gid, []string{"serve", "--config", filepath.Join(managedchat.ServerConfigMount, managedchat.ServerConfigFile)})
}

func openChatProjection(path string, directory bool) (*os.File, error) {
	flags := unix.O_CLOEXEC | unix.O_PATH
	if directory {
		flags |= unix.O_DIRECTORY
	}
	fd, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{
		Flags: uint64(flags), Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return nil, &os.PathError{Op: "open chat projection", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

func closeChatFiles(files []*os.File) {
	for _, file := range files {
		_ = file.Close()
	}
}

func prepareChatService(boot vmwire.Boot, spec vmwire.Unit) (*exec.Cmd, func(), func(), error) {
	diskID, roomID, err := vmwire.ChatServiceBinding(spec)
	if err != nil {
		return nil, nil, nil, err
	}
	if diskID != boot.DiskID || boot.UID <= 0 || boot.GID <= 0 {
		return nil, nil, nil, errors.New("chat service does not match this guest's native disk and user")
	}
	if err := chatServiceAvailable(); err != nil {
		return nil, nil, nil, err
	}
	store := managedchat.Store{Disk: layout.AccountDiskMount(diskID), DiskID: diskID, UID: boot.UID, GID: boot.GID}
	room, err := store.ReadManifestSnapshot()
	if err != nil {
		return nil, nil, nil, err
	}
	if room.ID != roomID || !room.Backend.IsService() || !room.Prepared || !room.RuntimeEnabled {
		return nil, nil, nil, errors.New("chat service does not own the prepared room")
	}
	if err := store.Verify(room); err != nil {
		return nil, nil, nil, err
	}
	if err := store.VerifyPublished(room); err != nil {
		return nil, nil, nil, err
	}
	base, err := layout.ChatRoomRelative(roomID)
	if err != nil {
		return nil, nil, nil, err
	}
	endpoints, err := layout.ChatEndpointDir(roomID)
	if err != nil {
		return nil, nil, nil, err
	}
	control, err := layout.ChatControlDir(roomID)
	if err != nil {
		return nil, nil, nil, err
	}
	paths := []string{vmwire.GuestAIRCServer, filepath.Join(store.Disk, base, "server/config"), filepath.Join(store.Disk, base, "server/data"), endpoints, control}
	sources := make([]*os.File, 0, len(paths))
	for i, path := range paths {
		source, err := openChatProjection(path, i != 0)
		if err != nil {
			closeChatFiles(sources)
			return nil, nil, nil, err
		}
		sources = append(sources, source)
	}
	mounts, err := cloneChatSandboxMounts(sources)
	closeChatFiles(sources)
	if err != nil {
		return nil, nil, nil, err
	}
	root, err := os.MkdirTemp(filepath.Dir(vmwire.GuestControl), "chat-root-")
	if err != nil {
		closeChatFiles(mounts)
		return nil, nil, nil, err
	}
	args := []string{chatServiceChild, strconv.Itoa(boot.UID), strconv.Itoa(boot.GID)}
	cmd := chatSandboxCommand(context.Background(), root, "/proc/self/exe", args, mounts)
	return cmd, func() { closeChatFiles(mounts) }, func() { _ = os.Remove(root) }, nil
}
