package managedchat

import "errors"

// UpgradeInviteAccess retires the native roster only after the caller has
// authenticated the matched AIRC writer and its completed schema migration.
// The database owns access after the switch. Previously saved listeners can
// adopt the empty channel seed for these continuing identities.
func (s Store) UpgradeInviteAccess(previous *Room, observed []ChannelStatus, continuing bool) (*Room, error) {
	room, err := s.Load()
	if err != nil {
		return nil, err
	}
	if room.ID != previous.ID || room.DiskID != previous.DiskID || room.Generation != previous.Generation ||
		room.Schema == LiveAccessRoomSchema || !room.Prepared || !room.RuntimeEnabled || room.ChannelLifecyclePending {
		return nil, errors.New("room changed before publishing the verified channel access upgrade")
	}
	channels := room.ChannelCatalog()
	if len(channels) != len(observed) {
		return nil, errors.New("AIRC did not verify every active channel for the upgrade")
	}
	for i, channel := range channels {
		status := observed[i]
		if status.Channel != channel.Name || status.State != "active" || status.Generation != room.Generation ||
			status.Mode == nil || ValidateAIRCChannelID(status.ID) != nil {
			return nil, errors.New("AIRC reported a different channel lifecycle during the upgrade")
		}
		channels[i].AIRCID, channels[i].Members = status.ID, nil
	}
	for i := range room.ArchivedChannels {
		room.ArchivedChannels[i].Members = nil
	}
	for i := range room.Members {
		room.Members[i].PreviousSpaceSeed = continuing && !room.Members[i].Revoked
	}
	room.Schema, room.Channels = LiveAccessRoomSchema, channels
	if continuing {
		room.AccessSourceGeneration = room.Generation
	}
	room.Generation++
	if err := s.save(room); err != nil {
		return nil, err
	}
	return room, nil
}

// StartRoomWithInvites selects the roster-free revision for a new, empty room
// before its first writer opens the database. Existing rooms use the verified
// upgrade above, retaining their channel IDs and access.
func (s Store) StartRoomWithInvites(room *Room) (*Room, error) {
	current, err := s.Load()
	if err != nil {
		return nil, err
	}
	if current.ID != room.ID || current.DiskID != room.DiskID || current.Generation != room.Generation ||
		current.RuntimeEnabled || !current.Prepared || len(current.Members) != 0 || current.Generation != 1 {
		return nil, errors.New("managed room is no longer a new invitation room")
	}
	if current.Schema == LiveAccessRoomSchema {
		return current, nil
	}
	current.Channels = current.ChannelCatalog()
	current.Channels[0].Members = nil
	current.Schema = LiveAccessRoomSchema
	if err := s.save(current); err != nil {
		return nil, err
	}
	return current, nil
}
