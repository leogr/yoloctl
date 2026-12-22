package managedchat

import (
	"errors"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/layout"
)

// ArchivedChannel reserves the native identity and saves the previous roster
// for review. AIRCID identifies the retained data in the paired server.
type ArchivedChannel struct {
	Channel
	AIRCID string `json:"airc_id"`
}

// ArchivedChannelCatalog reports native identities and saved rosters for review.
func (r *Room) ArchivedChannelCatalog() []Channel {
	var channels []Channel
	for _, entry := range r.ArchivedChannels {
		channel := entry.Channel
		if r.Schema == LiveAccessRoomSchema {
			channel.AIRCID = entry.AIRCID
		}
		channels = append(channels, channel)
	}
	return cloneChannels(channels)
}

type ChannelLifecycleAction string

const (
	ChannelArchive ChannelLifecycleAction = "archive"
	ChannelRestore ChannelLifecycleAction = "restore"
	ChannelPurge   ChannelLifecycleAction = "purge"
)

// ChannelLifecycle identifies an archive awaiting settlement or the last
// restore or purge directive in the rendered configuration. A later channel
// transition replaces a directive only after the prior generation is proven.
type ChannelLifecycle struct {
	Action    ChannelLifecycleAction `json:"action"`
	ChannelID string                 `json:"channel_id"`
	Name      string                 `json:"name"`
	AIRCID    string                 `json:"airc_id"`
}

// ValidateAIRCChannelID checks the daemon lifecycle UUID vocabulary.
func ValidateAIRCChannelID(id string) error {
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' ||
		layout.ValidateIdentity(strings.ReplaceAll(id, "-", "")) != nil {
		return errors.New("invalid AIRC channel incarnation")
	}
	return nil
}

func (r *Room) validateChannelLifecycle() error {
	change := r.ChannelLifecycle
	if r.ChannelLifecyclePending && change == nil {
		return errors.New("pending channel lifecycle has no saved intent")
	}
	if change == nil {
		return nil
	}
	if err := ValidateAIRCChannelID(change.AIRCID); err != nil {
		return err
	}
	if change.Name == DefaultChannel {
		return errors.New("the default channel #space cannot have a lifecycle transition")
	}
	for _, c := range r.ArchivedChannels {
		if change.Action == ChannelArchive && r.ChannelLifecyclePending &&
			c.Name == change.Name && c.ID == change.ChannelID && c.AIRCID == change.AIRCID {
			return nil
		}
		if c.Name == change.Name || c.AIRCID == change.AIRCID {
			return errors.New("channel lifecycle directive overlaps an archive")
		}
	}
	switch change.Action {
	case ChannelRestore:
		for _, channel := range r.Channels {
			if channel.Name == change.Name && channel.ID == change.ChannelID {
				return nil
			}
		}
	case ChannelPurge:
		for _, c := range r.Channels {
			if c.Name == change.Name {
				return errors.New("a pending purge must reserve its channel name")
			}
		}
		for _, c := range r.DeletedChannels {
			if c.Name == change.Name && c.ID == change.ChannelID && c.PurgedArchive {
				return nil
			}
		}
	}
	return errors.New("channel lifecycle directive has no matching channel identity")
}

func (r *Room) clearChannelLifecycle(name string) {
	if r.ChannelLifecycle != nil && r.ChannelLifecycle.Name == name {
		r.ChannelLifecycle = nil
	}
}

// ArchiveChannel records the exact active channel and the incarnation observed
// through the private server control path. The caller owns proof and locking.
func (s Store) ArchiveChannel(roomID, channelID, aircID string, generation uint64, inventory Inventory) (*Room, error) {
	if err := ValidateAIRCChannelID(aircID); err != nil {
		return nil, err
	}
	r, err := s.channelMutation(roomID, generation, inventory)
	if err != nil {
		return nil, err
	}
	catalog := r.ChannelCatalog()
	index := slices.IndexFunc(catalog, func(c Channel) bool { return c.ID == channelID })
	if index <= 0 {
		return nil, errors.New("archiving requires an active non-default channel identity")
	}
	channel := catalog[index]
	if r.Schema == LiveAccessRoomSchema && channel.AIRCID != aircID {
		return nil, errors.New("server channel lifecycle changed; inspect it again")
	}
	channel.AIRCID = ""
	r.ChannelLifecycle = &ChannelLifecycle{Action: ChannelArchive, ChannelID: channel.ID, Name: channel.Name, AIRCID: aircID}
	r.ArchivedChannels = append(r.ArchivedChannels, ArchivedChannel{Channel: channel, AIRCID: aircID})
	slices.SortFunc(r.ArchivedChannels, func(a, b ArchivedChannel) int { return strings.Compare(a.Name, b.Name) })
	r.Channels = slices.Delete(catalog, index, index+1)
	return s.saveChannelLifecycle(r)
}

// RestoreChannel keeps the archived native identity and replaces its ACL in
// one desired write. The caller must prove this exact AIRC incarnation.
func (s Store) RestoreChannel(roomID, channelID, aircID string, generation uint64, inventory Inventory, selected ...ChannelMember) (*Room, error) {
	r, index, err := s.archivedChannel(roomID, channelID, aircID, generation, inventory)
	if err != nil {
		return nil, err
	}
	channel := r.ArchivedChannels[index]
	members, err := r.channelACL(selected, inventory)
	if err != nil {
		return nil, err
	}
	if r.Schema == LiveAccessRoomSchema {
		channel.Channel.AIRCID = channel.AIRCID
	} else {
		channel.Members = members
	}
	r.Channels = append(r.Channels, channel.Channel)
	slices.SortFunc(r.Channels[1:], func(a, b Channel) int { return strings.Compare(a.Name, b.Name) })
	r.ArchivedChannels = slices.Delete(r.ArchivedChannels, index, index+1)
	r.ChannelLifecycle = &ChannelLifecycle{Action: ChannelRestore, ChannelID: channel.ID, Name: channel.Name, AIRCID: channel.AIRCID}
	return s.saveChannelLifecycle(r)
}

// PurgeChannel records explicit removal of an archived incarnation. The
// active runtime must prove the purge before admitting name reuse.
func (s Store) PurgeChannel(roomID, channelID, aircID string, generation uint64, inventory Inventory) (*Room, error) {
	r, index, err := s.archivedChannel(roomID, channelID, aircID, generation, inventory)
	if err != nil {
		return nil, err
	}
	if len(r.DeletedChannels) >= MaxDeletedChannels {
		return nil, errors.New("managed channel deletion ledger is full")
	}
	channel := r.ArchivedChannels[index]
	r.ArchivedChannels = slices.Delete(r.ArchivedChannels, index, index+1)
	r.ChannelLifecycle = &ChannelLifecycle{Action: ChannelPurge, ChannelID: channel.ID, Name: channel.Name, AIRCID: channel.AIRCID}
	r.DeletedChannels = append(r.DeletedChannels, DeletedChannel{ID: channel.ID, Name: channel.Name, Generation: r.Generation + 1, PurgedArchive: true})
	return s.saveChannelLifecycle(r)
}

func (s Store) saveChannelLifecycle(r *Room) (*Room, error) {
	r.ChannelLifecyclePending = true
	r.Generation++
	if err := s.save(r); err != nil {
		return nil, err
	}
	return r, nil
}

// SettleChannelLifecycle records successful verification of the committed
// server state at this desired generation. The caller holds the native lock.
func (s Store) SettleChannelLifecycle(want *Room) error {
	if !want.ChannelLifecyclePending {
		return nil
	}
	current, err := s.Load()
	if err != nil {
		return err
	}
	if current.ID != want.ID || current.DiskID != want.DiskID || current.Generation != want.Generation {
		return errors.New("channel lifecycle generation changed before settlement")
	}
	current.ChannelLifecyclePending = false
	if current.ChannelLifecycle != nil && current.ChannelLifecycle.Action == ChannelArchive {
		current.ChannelLifecycle = nil
	}
	if err := s.save(current); err != nil {
		return err
	}
	*want = *current // the caller goes on with the room as saved
	return nil
}

func (s Store) archivedChannel(roomID, channelID, aircID string, generation uint64, inventory Inventory) (*Room, int, error) {
	r, err := s.channelMutation(roomID, generation, inventory)
	if err != nil {
		return nil, 0, err
	}
	for i, channel := range r.ArchivedChannels {
		if channel.ID == channelID && channel.AIRCID == aircID {
			return r, i, nil
		}
	}
	return nil, 0, errors.New("archived channel identity or AIRC incarnation changed; inspect the room again")
}

func (r *Room) reidentifyArchivedChannels(disk string) {
	r.ArchivedChannels = slices.Clone(r.ArchivedChannels)
	for i, channel := range r.ArchivedChannels {
		r.ArchivedChannels[i].ID = ImportedID(disk, channel.ID)
		if channel.Members != nil {
			ids := make([]string, len(channel.Members))
			for j, id := range channel.Members {
				ids[j] = ImportedID(disk, id)
			}
			slices.Sort(ids)
			r.ArchivedChannels[i].Members = ids
		}
	}
	if r.ChannelLifecycle != nil {
		change := *r.ChannelLifecycle
		change.ChannelID = ImportedID(disk, change.ChannelID)
		r.ChannelLifecycle = &change
	}
}
