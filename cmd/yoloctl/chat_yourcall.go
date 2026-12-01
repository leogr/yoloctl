package main

import (
	"context"
	"io"

	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
)

// chatYourCall binds Your call to the room and person in header, so a
// request shown before a reconnect belongs to the room and person it was
// shown for. Nothing about Your call is kept on this computer: the person
// closes a question with a status reply in the room, like anyone.
func chatYourCall(header chatstream.Header) chatui.YourCallOptions {
	room, account := header.RoomID, header.SelfAccount
	return chatui.YourCallOptions{Scope: room + "\x00" + account, Room: room}
}

// run runs the view until it closes, then lets the drafts it accepted reach
// their file.
func (s *chatSession) run(ctx context.Context, errw io.Writer) error {
	_, err := s.program.Run()
	s.finishDraftWrites(ctx, errw)
	return err
}
