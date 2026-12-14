package main

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/leogr/yoloctl/internal/activityui"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/chatpublish"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
)

func resolveChatActivity(space string, failure controller.ChatActivityFailure) (chatpublish.SystemPost, error) {
	store, err := nativeChatStoreFn()
	if err != nil {
		return chatpublish.SystemPost{}, err
	}
	room, err := store.ReadManifestSnapshot()
	if errors.Is(err, fs.ErrNotExist) {
		return chatpublish.SystemPost{}, nil
	}
	if err != nil {
		return chatpublish.SystemPost{}, err
	}
	if !room.Prepared || !room.RuntimeEnabled {
		return chatpublish.SystemPost{}, nil
	}
	return buildChatActivity(room, failure, func(name string) (*agentbox.Config, error) {
		return agentbox.Load(space, name)
	})
}

func chatActivityMember(room *managedchat.Room, name string, load func(string) (*agentbox.Config, error)) (managedchat.Member, error) {
	if name == room.Server.Name {
		return managedchat.Member{}, nil
	}
	cfg, err := load(name)
	if errors.Is(err, fs.ErrNotExist) {
		return managedchat.Member{}, nil
	}
	if err != nil {
		return managedchat.Member{}, err
	}
	for _, m := range room.Members {
		if !m.Revoked && m.Name == name && m.BoxID == cfg.ID {
			return m, nil
		}
	}
	return managedchat.Member{}, nil
}

func buildChatActivity(room *managedchat.Room, failure controller.ChatActivityFailure, load func(string) (*agentbox.Config, error)) (chatpublish.SystemPost, error) {
	nicks, err := managedchat.RoomNicknames(room)
	if err != nil {
		return chatpublish.SystemPost{}, err
	}
	asker := failure.Asker
	var actor, requesterAccount string
	var requester managedchat.Member
	switch {
	case asker == "":
		actor = nicks[room.Human.ID]
	case layout.ValidateName("agentbox", asker) != nil:
		return chatpublish.SystemPost{}, nil
	case failure.Trigger:
		actor = "trigger on " + asker
	default:
		requester, err = chatActivityMember(room, asker, load)
		if err != nil {
			return chatpublish.SystemPost{}, err
		}
		actor = asker
		if requester.ID != "" {
			requesterAccount, err = managedchat.AuthAccount(requester.ID)
			if err != nil {
				return chatpublish.SystemPost{}, err
			}
			nick := nicks[requester.ID]
			if strings.EqualFold(nick, "all") || strings.EqualFold(nick, "here") {
				nick = requesterAccount
			}
			actor = "@" + nick
		}
	}

	to := chatpublish.SystemTarget{All: failure.Target == ""}
	method := strings.ReplaceAll(failure.Method, ".", " ")
	data := map[string]any{"operation": failure.ID, "method": failure.Method, "outcome": "failed", "exit": failure.Exit}
	if failure.Target != "" {
		member := requester
		if failure.Target != asker || failure.Trigger {
			member, err = chatActivityMember(room, failure.Target, load)
			if err != nil {
				return chatpublish.SystemPost{}, err
			}
		}
		recipient := requesterAccount
		if member.ID != "" {
			recipient, err = managedchat.AuthAccount(member.ID)
			if err != nil {
				return chatpublish.SystemPost{}, err
			}
		}
		if recipient == "" {
			return chatpublish.SystemPost{}, nil
		}
		to.Accounts = []string{recipient}
		method += " " + failure.Target
		data["target"] = failure.Target
	}
	text := fmt.Sprintf("%s failed (exit %d)", method, failure.Exit)
	if failure.Recovered {
		text += " · recovered"
	}
	text += " · by " + actor + " · " + activityui.Duration(failure.Duration)
	return chatpublish.SystemPost{Kind: chatstream.ActivityKind, Severity: "error", Text: text, Data: data, To: to}, nil
}
