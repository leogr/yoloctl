package chatui

import tea "charm.land/bubbletea/v2"

const actSave actionKind = 20

// SaveRequest names a file from a verified message in the chat stream.
type SaveRequest struct {
	Channel, ChannelID, RoomID, MessageID, Poster string
	Artifact                                      ArtifactRef
}

type DownloadResultMsg struct {
	Text string
	Err  error
}

func (m *Model) canSave(msg *Message) bool {
	return m.opts.SaveArtifact != nil && (m.opts.StandaloneSave || m.previewCap.Downloads) &&
		m.connected && m.canSend() && msg.RoomID != "" && msg.ChannelID != "" && msg.Nick != "" && len(previewArtifacts(msg)) != 0
}

func (m *Model) saveChip(msg *Message, k int) tea.Cmd {
	refs := chipRefs(msg)
	if !m.canSave(msg) || k < 0 || k >= len(refs) {
		return nil
	}
	channel := msg.Channel
	if channel == "" {
		channel = m.opts.Channel
	}
	return m.opts.SaveArtifact(SaveRequest{
		Channel: channel, ChannelID: msg.ChannelID, RoomID: msg.RoomID,
		MessageID: msg.ID, Poster: msg.Nick, Artifact: refs[k],
	})
}
