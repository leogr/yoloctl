package main

import (
	"errors"
	"fmt"
	"slices"

	"github.com/leogr/yoloctl/internal/chatdrafts"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/layout"
)

type chatJoinedChannels struct {
	DiskID     string   `json:"disk_id"`
	Account    string   `json:"account"`
	ChannelIDs []string `json:"channel_ids"`
}

type chatJoinedScope struct {
	room, disk, account string
}

func joinedScope(header chatstream.Header) chatJoinedScope {
	return chatJoinedScope{room: header.RoomID, disk: header.DiskID, account: header.SelfAccount}
}

func (f chatDraftsFile) joinedIndex(scope chatJoinedScope) int {
	return slices.IndexFunc(f.Joined, func(entry chatJoinedChannels) bool {
		return entry.DiskID == scope.disk && entry.Account == scope.account
	})
}

type chatJoinedEdit struct {
	scope  chatJoinedScope
	change chatstream.MembershipChange
}

type chatJoinedFailure struct {
	edit chatJoinedEdit
	err  error
}

func (w *chatDraftWriter) finishJoinedWrite(edit chatJoinedEdit, err error) {
	if err != nil {
		err = fmt.Errorf("joined chat channels were not saved: %w", err)
	}
	w.mu.Lock()
	w.failedJoined = slices.DeleteFunc(w.failedJoined, func(failure chatJoinedFailure) bool {
		// A first-use seed cannot replace an explicit choice, even if
		// another writer saved a preference before this seed ran.
		return failure.edit.scope == edit.scope && failure.edit.change.ChannelID == edit.change.ChannelID &&
			(!edit.change.Seed || failure.edit.change.Seed)
	})
	if err != nil {
		w.failedJoined = append(w.failedJoined, chatJoinedFailure{edit: edit, err: err})
	}
	w.joined[0] = chatJoinedEdit{}
	w.joined = w.joined[1:]
	w.mu.Unlock()
	if err != nil && w.reportJoinedFailure != nil {
		w.reportJoinedFailure(err)
	}
}

func (w *chatDraftWriter) enqueueJoined(header chatstream.Header, change chatstream.MembershipChange) error {
	scope := joinedScope(header)
	if scope.account == "" || layout.ValidateIdentity(scope.disk) != nil || layout.ValidateIdentity(change.ChannelID) != nil {
		return errors.New("could not save chat membership without the verified disk, account and channel")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.joined = append(w.joined, chatJoinedEdit{scope: scope, change: change})
	w.wakeLocked()
	return nil
}

// A missing choice is nil. A person who left every channel has an empty set.
func (w *chatDraftWriter) loadJoined(header chatstream.Header) ([]string, error) {
	scope := joinedScope(header)
	// Snapshot before the file read so an in-flight write cannot disappear
	// from the queue while this reconnect is still reading the older choice.
	// Completed failures precede the pending edits, which are always newer.
	w.mu.Lock()
	edits := make([]chatJoinedEdit, 0, len(w.failedJoined)+len(w.joined))
	for _, failure := range w.failedJoined {
		edits = append(edits, failure.edit)
	}
	edits = append(edits, w.joined...)
	w.mu.Unlock()
	path, err := chatdrafts.Path(scope.room)
	if err != nil {
		return nil, err
	}
	f, err := readChatDrafts(path, scope.room)
	if err != nil {
		return nil, err
	}
	for _, edit := range edits {
		if edit.scope == scope {
			edit.apply(&f)
		}
	}
	if i := f.joinedIndex(scope); i >= 0 {
		return append([]string{}, f.Joined[i].ChannelIDs...), nil
	}
	return nil, nil
}

func (edit chatJoinedEdit) save() error {
	return updateChatDrafts(edit.scope.room, edit.apply)
}

func (edit chatJoinedEdit) apply(f *chatDraftsFile) bool {
	i := f.joinedIndex(edit.scope)
	if i >= 0 && edit.change.Seed {
		return false // another view already recorded a choice
	}
	if i < 0 {
		f.Joined = append(f.Joined, chatJoinedChannels{DiskID: edit.scope.disk, Account: edit.scope.account, ChannelIDs: []string{}})
		i = len(f.Joined) - 1
	}
	entry := &f.Joined[i]
	id := edit.change.ChannelID
	if edit.change.Joined {
		if !slices.Contains(entry.ChannelIDs, id) {
			entry.ChannelIDs = append(entry.ChannelIDs, id)
		}
	} else {
		entry.ChannelIDs = slices.DeleteFunc(entry.ChannelIDs, func(channelID string) bool { return channelID == id })
	}
	return true
}
