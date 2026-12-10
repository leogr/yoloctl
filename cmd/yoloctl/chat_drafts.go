package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/chatdrafts"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/managedchat"
	"golang.org/x/sys/unix"
)

// Unsent chat drafts remembered on this computer: one private (0600) file per
// chat room under <config root>/chat/drafts/<room>.json, scoped by account and
// channel identity. Draft text is never written to logs or stderr.

const chatDraftsVersion = 1

const draftWriteFailSafe = 2 * time.Minute

// chatCloseRequests receives the hosting terminal's normal pane-close request
// without cancelling the command context needed to finish accepted writes.
func chatCloseRequests() (<-chan os.Signal, func()) {
	requests := make(chan os.Signal, 1)
	signal.Notify(requests, syscall.SIGUSR1)
	return requests, func() { signal.Stop(requests) }
}

type chatDraftKey struct {
	room      string
	account   string
	channel   string
	channelID string
}

// chatDraftWriter saves drafts and ordered membership edits off the view and
// stream loops. Rapid draft edits coalesce to the latest text for each channel.
type chatDraftWriter struct {
	mu                  sync.Mutex
	pending             map[chatDraftKey]chatui.Draft
	uncommitted         map[chatDraftKey]chatui.Draft // latest accepted edit or clear until saved
	joined              []chatJoinedEdit              // FIFO, including the edit being saved
	failedJoined        []chatJoinedFailure
	reportJoinedFailure func(error)
	wake                chan struct{}
	running             bool
	closing             bool
	done                chan struct{}
	failures            []error
}

func (w *chatDraftWriter) enqueue(room, account, channel string, draft chatui.Draft) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.uncommitted == nil {
		w.uncommitted = map[chatDraftKey]chatui.Draft{}
	}
	if w.pending == nil {
		w.pending = map[chatDraftKey]chatui.Draft{}
	}
	key := chatDraftKey{room: room, account: account, channel: strings.ToLower(channel), channelID: draft.ChannelID}
	w.pending[key] = draft
	w.uncommitted[key] = draft
	w.wakeLocked()
}

func (w *chatDraftWriter) wakeLocked() {
	if w.wake == nil {
		w.wake = make(chan struct{}, 1)
	}
	if !w.running {
		w.running = true
		w.done = make(chan struct{})
		go w.loop()
	}
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *chatDraftWriter) loop() {
	defer close(w.done)
	for {
		w.mu.Lock()
		batch := w.pending
		w.pending = nil
		joined := w.joined
		closing := w.closing
		w.mu.Unlock()

		for k, draft := range batch {
			err := setChatDraft(k.room, k.account, k.channel, draft)
			w.mu.Lock()
			if err != nil {
				w.failures = append(w.failures, fmt.Errorf("an unsent chat draft was not saved: %w", err))
			} else if _, newer := w.pending[k]; !newer {
				delete(w.uncommitted, k)
			}
			w.mu.Unlock()
		}

		if len(joined) != 0 {
			w.finishJoinedWrite(joined[0], joined[0].save())
		}

		w.mu.Lock()
		more := len(w.pending) != 0 || len(w.joined) != 0
		if !more && (closing || w.closing) {
			w.running = false
			w.mu.Unlock()
			return
		}
		w.mu.Unlock()
		if more {
			continue
		}
		<-w.wake
	}
}

func (w *chatDraftWriter) load(room, account string, channels map[string]string, reused map[string]bool) map[string]chatui.Draft {
	// Snapshot first so a write finishing during the file read cannot leave
	// the reader with stale disk data and no pending edit to cover it.
	edits := make(map[chatDraftKey]chatui.Draft)
	w.mu.Lock()
	for key, draft := range w.uncommitted {
		if key.room == room && key.account == account {
			edits[key] = draft
		}
	}
	w.mu.Unlock()

	saved := make(map[chatDraftKey]chatui.Draft)
	if path, err := chatdrafts.Path(room); err == nil {
		if file, err := readChatDrafts(path, room); err == nil {
			for _, entry := range file.Entries {
				if entry.Account == account {
					key := chatDraftKey{room: room, account: account, channel: strings.ToLower(entry.Channel), channelID: entry.ChannelID}
					saved[key] = entry.Draft
				}
			}
		}
	}
	for key, draft := range edits {
		saved[key] = draft
	}
	selected := make(map[string]chatui.Draft)
	for channel, id := range channels {
		key := chatDraftKey{room: room, account: account, channel: channel, channelID: id}
		draft, found := saved[key]
		if !found && !reused[channel] {
			// A name-only draft predates identity binding. A recorded
			// deletion makes its original identity ambiguous.
			key.channelID = ""
			draft = saved[key]
		}
		if draft.Text != "" {
			draft.ChannelID = id
			selected[channel] = draft
		}
	}
	return selected
}

func (w *chatDraftWriter) finish(ctx context.Context, errw io.Writer) {
	w.mu.Lock()
	w.closing = true
	done := w.done
	running := w.running
	wake := w.wake
	w.mu.Unlock()

	if running && wake != nil {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	if running && done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return
		case <-time.After(draftWriteFailSafe):
			_, _ = fmt.Fprintln(errw, "yoloctl: chat changes were not saved: the draft file stayed locked by another window")
			return
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, err := range w.failures {
		_, _ = fmt.Fprintln(errw, "yoloctl: "+err.Error())
	}
	for _, failure := range w.failedJoined {
		_, _ = fmt.Fprintln(errw, "yoloctl: "+failure.err.Error())
	}
}

// chatDrafts gives the view the remembered unsent drafts of the room and
// account in header, and a Save callback bound to that same room and account.
func chatDrafts(s *chatSession, header chatstream.Header) chatui.DraftOptions {
	room, account := header.RoomID, header.SelfAccount
	scope := room + "\x00" + account
	o := chatui.DraftOptions{
		Scope:        scope,
		BindChannels: true,
		Save: func(channel string, draft chatui.Draft) tea.Cmd {
			if room == "" || account == "" || channel == "" {
				return nil
			}
			s.draftWrites.enqueue(room, account, channel, draft)
			return nil
		},
	}
	if room == "" || account == "" {
		return o
	}
	channels := make(map[string]string, len(header.Channels)+len(header.ArchivedChannels))
	for _, channel := range header.Channels {
		channels[channel.Name] = channel.ID
	}
	for _, channel := range header.ArchivedChannels {
		channels[channel.Name] = channel.ID
	}
	// The protected default is already unique under the room identity.
	// Keep its existing key so another chat window can see its edits.
	channels[managedchat.DefaultChannel] = ""
	reused := make(map[string]bool, len(header.DeletedChannels))
	for _, channel := range header.DeletedChannels {
		reused[channel.Name] = true
	}
	o.Drafts = s.draftWrites.load(room, account, channels, reused)
	return o
}

func (s *chatSession) finishDraftWrites(ctx context.Context, errw io.Writer) {
	s.draftWrites.finish(ctx, errw)
}

type chatDraftsFile struct {
	Version int                  `json:"version"`
	Room    string               `json:"room"`
	Entries []chatDraftEntry     `json:"entries"`
	Joined  []chatJoinedChannels `json:"joined,omitempty"`
}

type chatDraftEntry struct {
	Account string `json:"account"`
	Channel string `json:"channel"`
	chatui.Draft
}

func (f chatDraftsFile) of(account string) map[string]chatui.Draft {
	out := map[string]chatui.Draft{}
	for _, e := range f.Entries {
		if e.Account == account && e.Channel != "" && e.Text != "" {
			out[strings.ToLower(e.Channel)] = e.Draft
		}
	}
	return out
}

// loadChatDrafts returns account's remembered unsent drafts in room. A room
// with no file has none.
func loadChatDrafts(room, account string) (map[string]chatui.Draft, error) {
	path, err := chatdrafts.Path(room)
	if err != nil {
		return nil, err
	}
	f, err := readChatDrafts(path, room)
	if err != nil {
		return nil, err
	}
	return f.of(account), nil
}

// setChatDraft saves or clears (when draft.Text is empty) one channel's unsent draft
// for account in room, under an exclusive sibling lock with atomic 0600 write.
func setChatDraft(room, account, channel string, draft chatui.Draft) error {
	channel = strings.ToLower(strings.TrimSpace(channel))
	if account == "" || channel == "" {
		return errors.New("no account or channel for draft")
	}
	return updateChatDrafts(room, func(f *chatDraftsFile) bool {
		kept := make([]chatDraftEntry, 0, len(f.Entries)+1)
		for _, e := range f.Entries {
			if e.Account == account && strings.EqualFold(e.Channel, channel) && (e.ChannelID == draft.ChannelID || e.ChannelID == "") {
				continue
			}
			kept = append(kept, e)
		}
		if draft.Text != "" {
			kept = append(kept, chatDraftEntry{Account: account, Channel: channel, Draft: draft})
		}
		f.Entries = kept
		return true
	})
}

func updateChatDrafts(room string, edit func(*chatDraftsFile) bool) error {
	path, err := chatdrafts.Path(room)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	unlock, err := lockChatFile(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	f, err := readChatDrafts(path, room)
	if err != nil {
		return err
	}
	if !edit(&f) {
		return nil
	}
	if len(f.Entries) == 0 && len(f.Joined) == 0 {
		if err := os.Remove(path); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		return atomicfile.SyncDir(filepath.Dir(path))
	}
	raw, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return atomicfile.Write(path, raw, 0o600)
}

// readChatDrafts reads room's draft file without following a link. A missing
// file is empty; any corrupt file, symlink, or other room's file is refused.
func readChatDrafts(path, room string) (chatDraftsFile, error) {
	empty := chatDraftsFile{Version: chatDraftsVersion, Room: room}
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return empty, nil
		}
		return chatDraftsFile{}, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return chatDraftsFile{}, err
	}
	if !info.Mode().IsRegular() {
		return chatDraftsFile{}, errors.New("saved chat drafts file is not a regular file")
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return chatDraftsFile{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var parsed chatDraftsFile
	if err := dec.Decode(&parsed); err != nil {
		return chatDraftsFile{}, err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return chatDraftsFile{}, errors.New("trailing data after saved chat drafts")
	}
	if parsed.Version != chatDraftsVersion || parsed.Room != room {
		return chatDraftsFile{}, errors.New("saved chat drafts file does not match this room")
	}
	return parsed, nil
}

// lockChatFile takes an exclusive lock on path, a sibling lock file opened
// without following a link (one there refuses the write). The returned func
// releases it.
func lockChatFile(path string) (func(), error) {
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
