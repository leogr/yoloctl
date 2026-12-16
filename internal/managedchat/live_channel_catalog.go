package managedchat

import (
	"errors"
	"slices"
)

func (r *Room) ActiveChannel(id string) (Channel, error) {
	for _, channel := range r.ChannelCatalog() {
		if channel.ID == id {
			return channel, nil
		}
	}
	return Channel{}, errors.New("managed channel identity is no longer active")
}

// RecordChannelLifecycleIDs records verified observations for the active
// catalog. The caller holds native admission and has proved this generation
// against the selected daemon. The IDs do not change its rendered config.
func (s Store) RecordChannelLifecycleIDs(expected *Room, observed []ChannelStatus) (*Room, error) {
	room, err := s.Load()
	if err != nil {
		return nil, err
	}
	if room.ID != expected.ID || room.DiskID != expected.DiskID || room.Generation != expected.Generation ||
		room.Schema != LiveAccessRoomSchema || !room.Prepared || !room.RuntimeEnabled || room.ChannelLifecyclePending {
		return nil, errors.New("room changed before recording channel lifecycle identities")
	}
	next := cloneChannels(room.Channels)
	for _, status := range observed {
		if status.State != "active" || status.Generation != room.Generation || ValidateAIRCChannelID(status.ID) != nil {
			return nil, errors.New("unverified active channel lifecycle identity")
		}
		i := slices.IndexFunc(next, func(ch Channel) bool { return ch.Name == status.Channel })
		if i < 0 || next[i].AIRCID != "" && next[i].AIRCID != status.ID {
			return nil, errors.New("server reported a replacement channel lifecycle; review the room")
		}
		next[i].AIRCID = status.ID
	}
	if slices.EqualFunc(room.Channels, next, func(a, b Channel) bool { return a.AIRCID == b.AIRCID }) {
		return room, nil
	}
	room.Channels = next
	if err := s.save(room); err != nil {
		return nil, err
	}
	return room, nil
}
