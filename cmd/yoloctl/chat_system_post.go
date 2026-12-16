package main

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/chatpublish"
	"github.com/leogr/yoloctl/internal/managedchat"
)

type chatSystemPoster struct {
	space          string
	log            *slog.Logger
	missingFeature sync.Map // daemon incarnations already reported
}

func (p *chatSystemPoster) post(ctx context.Context, event chatpublish.SystemPost) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
	}
	control, err := chatSystemControl(ctx, p.space)
	if err != nil {
		p.log.WarnContext(ctx, "Chat SYSTEM post dropped", "error", err)
		return
	}
	applied, err := control.Call(ctx, "status")
	if err == nil {
		err = applied.Validate()
	}
	if err != nil {
		p.log.WarnContext(ctx, "Chat SYSTEM post dropped", "error", err)
		return
	}
	requiredFeature := chatpublish.SystemLocalFeature
	if event.To.JoinedAccount != "" && applied.Has(chatpublish.SystemLocalFeature) {
		requiredFeature = chatpublish.SystemLocalJoinedAccountFeature
	}
	if !applied.Has(requiredFeature) {
		if _, seen := p.missingFeature.LoadOrStore(applied.Incarnation, struct{}{}); !seen {
			p.log.WarnContext(ctx, "Chat SYSTEM post dropped: AIRC lacks "+requiredFeature, "incarnation", applied.Incarnation)
		}
		return
	}
	if _, err := chatpublish.SystemPublish(ctx, control, event); err != nil {
		if errors.Is(err, chatpublish.ErrNoJoinedChannels) {
			return
		}
		if errors.Is(err, chatpublish.ErrSystemPublishUncertain) {
			p.log.WarnContext(ctx, "Chat SYSTEM publish outcome is uncertain", "error", err)
		} else {
			p.log.WarnContext(ctx, "Chat SYSTEM post dropped", "error", err)
		}
	}
}

func chatSystemControl(ctx context.Context, space string) (managedchat.Control, error) {
	store, err := nativeChatStoreFn()
	if err != nil {
		return managedchat.Control{}, err
	}
	room, err := store.ReadManifestSnapshot()
	if err != nil {
		return managedchat.Control{}, err
	}
	if err := agentbox.CheckChatMigration(store, room); err != nil {
		return managedchat.Control{}, err
	}
	if !room.Prepared || !room.RuntimeEnabled {
		return managedchat.Control{}, errors.New("managed chat runtime is not prepared and enabled")
	}
	if room.Backend.IsService() {
		return statusServiceControlFn(ctx, space, room)
	}
	cfg, err := agentbox.Load(space, room.Server.Name)
	if err != nil {
		return managedchat.Control{}, err
	}
	control, _, err := statusServerControlFn(ctx, room, cfg)
	return control, err
}
