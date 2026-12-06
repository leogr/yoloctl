package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/chatexport"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
)

func exportChannelIdentity(plan chatExportPlan, result chatstream.ExportResult) (managedchat.Channel, error) {
	if result.Catalog == nil {
		return managedchat.Channel{}, errors.New("chat stream did not supply the channel catalog")
	}
	header := result.Catalog.Header
	account, err := managedchat.AuthAccount(plan.room.Human.ID)
	if err != nil {
		return managedchat.Channel{}, err
	}
	if header.RoomID != plan.room.ID || header.DiskID != plan.room.DiskID || header.HumanAccount != account || header.SelfAccount != account {
		return managedchat.Channel{}, errors.New("chat room, disk or human identity changed before export")
	}
	known := func(channel managedchat.Channel) bool { return channel.Name == result.Channel }
	planned := plan.room.ChannelCatalog()
	want, have := slices.IndexFunc(planned, known), slices.IndexFunc(header.Channels, known)
	if want < 0 || have < 0 || planned[want].ID != header.Channels[have].ID {
		return managedchat.Channel{}, errors.New("chat channel identity changed before export")
	}
	return header.Channels[have], nil
}

func writeChatExportZIP(ctx context.Context, plan chatExportPlan, result chatstream.ExportResult, report io.Writer) error {
	channel, err := exportChannelIdentity(plan, result)
	if err != nil {
		return err
	}
	target := plan.targets[result.Channel]
	result.Messages = chatExportMessages(result.Messages)
	selected := chatexport.Select(result.Messages, plan.since, plan.until)
	meta := chatexport.Meta{Space: plan.space, Channel: result.Channel, Exported: plan.exported, Received: result.Messages, Since: plan.since, Until: plan.until}
	saved, err := chatexport.WriteZIP(ctx, target, plan.force, plan.format, meta, selected, func(ctx context.Context, message chatstream.Message, artifact chatstream.Artifact) ([]byte, error) {
		if result.PartErr != nil {
			return nil, errors.New("leaving the temporary channel was not confirmed")
		}
		request := chatArtifactReadRequest{
			RoomID: plan.room.ID, DiskID: plan.room.DiskID, HumanID: plan.room.Human.ID,
			Channel: channel.Name, ChannelID: channel.ID, MessageID: message.ID,
			Artifact: artifact.ID, Bytes: artifact.Bytes, SHA256: artifact.SHA256, Export: true,
		}
		return plan.fetchArtifact(ctx, request)
	})
	if err != nil {
		return err
	}
	cliReportTo(report, slog.LevelInfo, logging.Chat, "%s: %d messages and %d files written to %s",
		result.Channel, len(selected), saved, target)
	return nil
}

func fetchChatExportArtifact(ctx context.Context, target controllerTarget, request chatArtifactReadRequest) ([]byte, error) {
	if err := request.validate(); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	tail := &stderrTail{}
	err := target.Call(ctx, controller.Request{ID: rand.Text(), Method: "chat.artifact.read", Space: target.Space, Dash: -1,
		Payload: chatArtifactReadPayload(request)}, controller.ClientIO{
		In:  strings.NewReader(""),
		Out: &boundedChatWriter{Out: &out, Remaining: 4 + int(request.Bytes)},
		Err: tail,
	})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, tail.annotate(err)
	}
	return verifyChatArtifactFrame(out.Bytes(), request)
}
