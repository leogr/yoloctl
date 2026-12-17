package main

import (
	"context"
	"errors"
	"reflect"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/vmservice"
)

func openChatServiceConnection(ctx context.Context, space string, store managedchat.Store, room *managedchat.Room) (*managedChatConnection, error) {
	native := spaceenv.Current()
	if native == nil || native.DiskID != room.DiskID || native.Space != space {
		return nil, errors.New("chat service requires the selected native controller")
	}
	observed, err := observeChatServiceUnit(ctx, container.New(space), room)
	if err != nil {
		return nil, err
	}
	c := &managedChatConnection{Room: room, store: store, service: &observed, space: space}
	if err := c.Verify(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *managedChatConnection) verifyChatServiceConnection(ctx context.Context, room *managedchat.Room) error {
	native := spaceenv.Current()
	if native == nil || native.DiskID != room.DiskID || native.Space != c.space {
		return errors.New("chat service requires the selected native controller")
	}
	observed, err := vmservice.Process(ctx, container.New(c.space), c.service.Name)
	if err != nil {
		return err
	}
	if observed != *c.service {
		return errors.New("managed chat service changed during verification")
	}
	control, err := chatServiceControlForProcess(native, room, observed)
	if err != nil {
		return err
	}
	if err := layout.ValidateIdentity(observed.LaunchID); err != nil {
		return errors.New("guest supervisor cannot pin the chat client to a service launch")
	}
	proof, err := c.store.Expected(room)
	if err != nil {
		return err
	}
	applied, err := control.Call(ctx, "status")
	if err != nil {
		return err
	}
	if c.applied.Incarnation == "" {
		err = applied.Matches(proof)
	} else {
		err = applied.MatchesIncarnation(proof, c.applied)
	}
	if err != nil {
		return err
	}
	latest, err := c.store.ReadManifestSnapshot()
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(room, latest) {
		return errors.New("managed chat changed during service verification")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c.applied, c.live = applied, applied.Accounts
	return nil
}
