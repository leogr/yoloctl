//go:build amd64 || arm64

package vmguest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/vmwire"
	"golang.org/x/sys/unix"
)

const (
	chatImportChild = "chat-import-child"
	chatImportMap   = "grants.toml"
)

func chatImportProjections() []chatSandboxMount {
	// remap-status opens SQLite read-only. SQLite may still need to create
	// WAL sidecars in the stopped destination directory.
	return []chatSandboxMount{
		{chatSandboxProgram, unix.MS_RDONLY, true},
		{managedchat.ServerConfigMount, unix.MS_RDONLY | unix.MS_NOEXEC, false},
		{managedchat.ServerDataMount, unix.MS_NOEXEC, false},
	}
}

// RunOfflineChatImport selects the installed guest distribution and hands only
// its executable, staged invocation files and the verified database leaf to
// the existing private chat sandbox. The controller owns writer exclusion.
func RunOfflineChatImport(ctx context.Context, store managedchat.Store, room *managedchat.Room, systemd bool, mapping []byte) ([]byte, error) {
	var mediaErr error
	if systemd {
		mediaErr = limaChatServiceAvailable()
	} else {
		mediaErr = chatServiceAvailable()
	}
	if mediaErr != nil {
		return nil, mediaErr
	}
	config, err := store.OfflineImportConfig(room)
	if err != nil {
		return nil, err
	}
	base, err := layout.ChatRoomRelative(room.ID)
	if err != nil {
		return nil, err
	}
	data := filepath.Join(store.Disk, base, "server/data")
	present, err := safepath.RegularFileExists(data, managedchat.ServerDatabaseFile)
	if err != nil {
		return nil, err
	}
	if !present {
		return nil, errors.New("the verified chat import database is missing; restore the archive into a fresh space")
	}
	stage, err := os.MkdirTemp(filepath.Join(store.Disk, ".controller"), ".chat-remap-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	root := filepath.Join(stage, "root")
	if err := os.Mkdir(root, 0700); err != nil {
		return nil, err
	}
	if err := safepath.PrivateDirectory(stage, "config", store.UID, store.GID); err != nil {
		return nil, err
	}
	files := filepath.Join(stage, "config")
	if err := safepath.WriteFileOwned(files, managedchat.ServerConfigFile, config, 0600, store.UID, store.GID); err != nil {
		return nil, err
	}
	write := len(mapping) != 0
	if write {
		if err := safepath.WriteFileOwned(files, chatImportMap, mapping, 0600, store.UID, store.GID); err != nil {
			return nil, err
		}
	}
	paths := []string{vmwire.GuestAIRCServer, files, data}
	var sources []*os.File
	defer func() { closeChatFiles(sources) }()
	for i, path := range paths {
		source, err := openChatProjection(path, i != 0)
		if err != nil {
			return nil, err
		}
		sources = append(sources, source)
	}
	mounts, err := cloneChatProjections(sources, chatImportProjections())
	if err != nil {
		return nil, err
	}
	defer closeChatFiles(mounts)
	cmd := chatSandboxCommand(ctx, root, "/proc/self/exe", []string{
		vmwire.LimaChatCommand, "child", chatImportChild, strconv.Itoa(store.UID), strconv.Itoa(store.GID), strconv.FormatBool(write),
	}, mounts)
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("offline AIRC chat import %s: %w", chatImportOperation(write), err)
	}
	return output, nil
}

func chatImportOperation(write bool) string {
	if write {
		return "remap-grants"
	}
	return "remap-status"
}

func runChatImportChild(args []string) error {
	if len(args) != 3 || os.Getppid() != 0 {
		return errors.New("invalid confined chat import invocation")
	}
	uid, uidErr := strconv.Atoi(args[0])
	gid, gidErr := strconv.Atoi(args[1])
	write, writeErr := strconv.ParseBool(args[2])
	if uidErr != nil || gidErr != nil || writeErr != nil || uid <= 0 || gid <= 0 {
		return errors.New("invalid confined chat import credentials or action")
	}
	argv := []string{chatSandboxProgram, chatImportOperation(write), "--config", filepath.Join(managedchat.ServerConfigMount, managedchat.ServerConfigFile)}
	if write {
		argv = append(argv, "--mapping", filepath.Join(managedchat.ServerConfigMount, chatImportMap))
	}
	if err := enterChatSandbox(uid, gid, chatImportProjections()); err != nil {
		return err
	}
	return unix.Exec(chatSandboxProgram, argv, os.Environ())
}
