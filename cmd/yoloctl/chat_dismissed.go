package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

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

// chatYourCall gives the view the remembered dismissals of the room and
// account in header, and a Dismiss bound to that same room and account, so a
// click on a request shown before a reconnect is never written for the next
// person or room. The write starts at once, off the view's loop, and the
// session waits for it when the chat closes (finishDismissWrites).
func chatYourCall(s *chatSession, header chatstream.Header) chatui.YourCallOptions {
	room, account := header.RoomID, header.SelfAccount
	scope := room + "\x00" + account
	o := chatui.YourCallOptions{Scope: scope, Room: room, Dismiss: func(channel, id string) tea.Cmd {
		result := make(chan chatui.DismissSavedMsg, 1)
		s.dismissWrites.Add(1)
		go func() {
			defer s.dismissWrites.Done()
			list, err := addChatDismissed(room, account, channel, id)
			if err != nil {
				s.dismissWrites.failed(err)
			}
			result <- chatui.DismissSavedMsg{Scope: scope, Dismissed: list, Err: err}
		}()
		return func() tea.Msg { return <-result }
	}}
	list, err := loadChatDismissed(room, account)
	if err != nil {
		o.Unavailable = err.Error()
	}
	o.Dismissed = list
	return o
}

// dismissWrites are the session's Your call writes: the chat waits for them
// when it closes and then names each one that failed, since a failure that
// ends after the view closed reaches no view.
type dismissWrites struct {
	sync.WaitGroup
	mu       sync.Mutex
	failures []error
}

func (d *dismissWrites) failed(err error) {
	d.mu.Lock()
	d.failures = append(d.failures, err)
	d.mu.Unlock()
}

// dismissWriteFailSafe ends the wait for a dismissal still being written
// when the chat closes, where nothing else can end it (another window holds
// the file's lock and never lets go).
const dismissWriteFailSafe = 2 * time.Minute

// run runs the view until it closes, then lets the dismissals it accepted
// reach their file.
func (s *chatSession) run(ctx context.Context, errw io.Writer) error {
	_, err := s.program.Run()
	s.finishDraftWrites(ctx, errw)
	s.finishDismissWrites(ctx, errw)
	return err
}

// finishDismissWrites lets a dismissal accepted before the chat closed
// reach its file. Ctrl+C ends the wait, and so does the fail-safe, which
// says the dismissal was not saved.
func (s *chatSession) finishDismissWrites(ctx context.Context, errw io.Writer) {
	done := make(chan struct{})
	go func() {
		s.dismissWrites.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		return
	case <-time.After(dismissWriteFailSafe):
		_, _ = fmt.Fprintln(errw, "yoloctl: a Your call dismissal was not saved: its file stayed locked by another window")
		return
	}
	s.dismissWrites.mu.Lock()
	defer s.dismissWrites.mu.Unlock()
	for _, err := range s.dismissWrites.failures {
		_, _ = fmt.Fprintln(errw, "yoloctl: a Your call dismissal was not saved: "+err.Error())
	}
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
	if d.Decode(new(any)) != io.EOF {
		// One document only: anything after it, valid or damaged, is not
		// read, and the file is left as it is.
		return empty, fmt.Errorf("%s: text after the list", path)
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
