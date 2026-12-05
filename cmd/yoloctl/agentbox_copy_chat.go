package main

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// copySourceDocument is what the source controller returns for a
// cross-space copy and the destination receives: the source manifest and,
// for the copy notice only, the source's chat enrollment. It grants nothing.
type copySourceDocument struct {
	Manifest []byte          `json:"manifest"`
	Chat     *copySourceChat `json:"chat,omitempty"`
}

// copySourceChat is an active enrollment of the source box, by its
// declaration ID, in its own space's room: the channels it can use beyond
// the room's default channel.
type copySourceChat struct {
	Channels []string `json:"channels,omitempty"`
}

type copySourceChatKey struct{}

// decodeCopySource reads the cross-space source document. The request frame
// bounds it, as it bounded the encoded manifest before; the base64 manifest
// field must not lower the size of declaration a copy accepts.
func decodeCopySource(payload []byte) (*agentbox.Config, *copySourceChat, error) {
	var doc copySourceDocument
	if err := decodeBoundedJSON(bytes.NewReader(payload), &doc, controller.MaxFrame); err != nil {
		return nil, nil, err
	}
	source, err := agentbox.ParseManifest(doc.Manifest)
	if err != nil {
		return nil, nil, err
	}
	return source, doc.Chat, nil
}

// sourceChatEnrollment reads the source space's room snapshot, read-only.
// Any failure means no notice: the lookup is optional and never undoes or
// blocks a copy.
func sourceChatEnrollment(space string, src *agentbox.Config) *copySourceChat {
	if src == nil || !spaceenv.Native() || spaceenv.Current().Space != space {
		return nil
	}
	store, err := controller.NativeChatStore()
	if err != nil {
		return nil
	}
	r, err := store.ReadManifestSnapshot()
	if err != nil {
		return nil
	}
	return chatEnrollmentOf(r, src)
}

func chatEnrollmentOf(r *managedchat.Room, src *agentbox.Config) *copySourceChat {
	if r == nil || src.ID == "" {
		return nil
	}
	i := slices.IndexFunc(r.Members, func(m managedchat.Member) bool {
		return !m.Revoked && m.Name == src.Name && m.BoxID == src.ID
	})
	if i < 0 {
		return nil
	}
	chat := &copySourceChat{}
	for _, ch := range r.Channels {
		if ch.Name != r.Channel && slices.Contains(ch.Members, r.Members[i].ID) {
			chat.Channels = append(chat.Channels, ch.Name)
		}
	}
	return chat
}

// copySourceChatFor is the source enrollment of this copy: the one the
// source controller sent for a cross-space copy, otherwise this space's.
func copySourceChatFor(ctx context.Context, space string, src *agentbox.Config) *copySourceChat {
	if _, crossSpace := ctx.Value(copySourceKey{}).(*agentbox.Config); crossSpace {
		chat, _ := ctx.Value(copySourceChatKey{}).(*copySourceChat)
		return chat
	}
	return sourceChatEnrollment(space, src)
}

// copyChatNotice explains, for an enrolled source only, that chat enrollment
// and channel access belong to the source and were not copied, and how to
// grant a channel to the copy once it is enrolled.
func copyChatNotice(source, sourceSpace, dest, destSpace string, chat *copySourceChat) string {
	if chat == nil {
		return ""
	}
	var text strings.Builder
	fmt.Fprintf(&text, "box %s is enrolled in the chat room of space %s; its enrollment and channel access belong to it and were not copied", source, sourceSpace)
	example := "CHANNEL"
	if len(chat.Channels) > 0 {
		fmt.Fprintf(&text, " (beyond the default channel it can use %s)", strings.Join(chat.Channels, ", "))
		example = strings.TrimPrefix(chat.Channels[0], "#")
	}
	fmt.Fprintf(&text, ". To use chat from %s, enroll it: yoloctl chat enroll %s --space %s. If it should use a channel, grant it after enrollment: yoloctl chat channel add %s %s --space %s",
		dest, dest, destSpace, dest, example, destSpace)
	return text.String()
}
