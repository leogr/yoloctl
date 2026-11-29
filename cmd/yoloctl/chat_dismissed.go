package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/layout"
	"golang.org/x/sys/unix"
)

// The requests a person dismissed in Your call, remembered on this computer:
// one file per chat room (layout.ChatDismissedPath), each entry naming the
// account that dismissed it, the channel and the message. Nothing is ever
// removed from it.

const chatDismissedVersion = 1

// chatYourCall gives the view the session's remembered dismissals and a
// Dismiss that remembers, for the room and account the session is on when
// the person dismisses. The file is read and written off the view's loop.
func chatYourCall(s *chatSession, header chatstream.Header) chatui.YourCallOptions {
	o := chatui.YourCallOptions{Dismiss: func(channel, id string) tea.Cmd {
		s.mu.Lock()
		h := s.header
		s.mu.Unlock()
		return func() tea.Msg {
			list, err := addChatDismissed(h.RoomID, h.SelfAccount, channel, id)
			return chatui.DismissSavedMsg{Dismissed: list, Err: err}
		}
	}}
	list, err := loadChatDismissed(header.RoomID, header.SelfAccount)
	if err != nil {
		o.Unavailable = err.Error()
	}
	o.Dismissed = list
	return o
}

// reloadChatDismissed sends the list for a reconnect that named another
// room or account; the same room keeps the view's list.
func reloadChatDismissed(send func(tea.Msg), old, header chatstream.Header) {
	if old.RoomID == header.RoomID && old.SelfAccount == header.SelfAccount {
		return
	}
	list, err := loadChatDismissed(header.RoomID, header.SelfAccount)
	send(chatui.DismissedLoadedMsg{Dismissed: list, Err: err})
}

type chatDismissedFile struct {
	Version int                  `json:"version"`
	Room    string               `json:"room"`
	Entries []chatDismissedEntry `json:"entries"`
}

type chatDismissedEntry struct {
	Account string `json:"account"`
	Channel string `json:"channel"`
	ID      string `json:"id"`
}

// loadChatDismissed is account's remembered dismissals in room. A room with
// no file has none.
func loadChatDismissed(room, account string) ([]chatui.DismissedMessage, error) {
	path, err := layout.ChatDismissedPath(room)
	if err != nil {
		return nil, err
	}
	f, err := readChatDismissed(path, room)
	if err != nil {
		return nil, err
	}
	return f.of(account), nil
}

// addChatDismissed remembers one more dismissal and returns account's whole
// list in room, with what other windows added meanwhile. Each write reads the
// file, adds the entry and replaces the file atomically, under an exclusive
// lock on a sibling file, so two windows never lose each other's dismissals.
func addChatDismissed(room, account, channel, id string) ([]chatui.DismissedMessage, error) {
	if account == "" || channel == "" || id == "" {
		return nil, errors.New("no account, channel or message to remember")
	}
	path, err := layout.ChatDismissedPath(room)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	unlock, err := lockChatDismissed(path + ".lock")
	if err != nil {
		return nil, err
	}
	defer unlock()
	f, err := readChatDismissed(path, room)
	if err != nil {
		return nil, err
	}
	entry := chatDismissedEntry{Account: account, Channel: channel, ID: id}
	if !slices.Contains(f.Entries, entry) {
		f.Entries = append(f.Entries, entry)
		raw, err := json.Marshal(f)
		if err != nil {
			return nil, err
		}
		if err := atomicfile.Write(path, raw, 0o600); err != nil {
			return nil, err
		}
	}
	return f.of(account), nil
}

// readChatDismissed reads room's file without following a link. A missing
// file is an empty list; anything else that is not this room's list is an
// error, never an empty list.
func readChatDismissed(path, room string) (chatDismissedFile, error) {
	empty := chatDismissedFile{Version: chatDismissedVersion, Room: room}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return empty, nil
	}
	if err != nil {
		return empty, fmt.Errorf("%s: %w", path, err)
	}
	file := os.NewFile(uintptr(fd), path)
	defer func() { _ = file.Close() }()
	raw, err := io.ReadAll(file)
	if err != nil {
		return empty, err
	}
	var f chatDismissedFile
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&f); err != nil {
		return empty, fmt.Errorf("%s: %w", path, err)
	}
	if f.Version != chatDismissedVersion || f.Room != room {
		return empty, fmt.Errorf("%s: not a version %d list of this room", path, chatDismissedVersion)
	}
	return f, nil
}

// lockChatDismissed holds an exclusive lock on path, a file of its own, until
// the returned function runs.
func lockChatDismissed(path string) (func(), error) {
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err = unix.Flock(fd, unix.LOCK_EX)
		if !errors.Is(err, unix.EINTR) {
			break
		}
	}
	if err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	return func() { _ = unix.Close(fd) }, nil
}

func (f chatDismissedFile) of(account string) []chatui.DismissedMessage {
	var out []chatui.DismissedMessage
	for _, e := range f.Entries {
		if e.Account == account {
			out = append(out, chatui.DismissedMessage{Channel: e.Channel, ID: e.ID})
		}
	}
	return out
}
