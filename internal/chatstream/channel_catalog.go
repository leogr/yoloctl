package chatstream

import (
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
)

func headerHuman(h Header) (managedchat.BootstrapIdentity, error) {
	var human managedchat.BootstrapIdentity
	for _, identity := range h.Identities {
		if identity.Role == "human" && !identity.Revoked {
			if human.ID != "" || identity.Account != h.HumanAccount {
				return human, errors.New("ambiguous managed human identity")
			}
			human = identity
		} else if identity.Role != "member" {
			return human, errors.New("invalid managed identity role")
		}
	}
	if human.ID == "" {
		return human, errors.New("missing managed human identity")
	}
	return human, nil
}

func validateHeaderChannels(h Header) error {
	human, err := headerHuman(h)
	if err != nil {
		return err
	}
	if !validReference(h.Nick, 24) {
		return errors.New("invalid managed human nickname")
	}
	if h.Schema == 1 {
		if h.Channels != nil || h.DefaultChannel != "" || h.DeletedChannels != nil || h.ArchivedChannels != nil {
			return errors.New("legacy managed header cannot contain a new catalog")
		}
		return nil
	}
	if h.DefaultChannel != h.Channel || len(h.Channels) == 0 || len(h.Channels) > managedchat.MaxChannels || h.Channels[0].Name != h.Channel {
		return errors.New("invalid managed channel catalog header")
	}
	active := make(map[string]bool, len(h.Identities))
	for _, identity := range h.Identities {
		active[identity.ID] = !identity.Revoked
	}
	seenIDs, seenNames := map[string]bool{}, map[string]bool{}
	lifecycleIDs := make(map[string]bool)
	validate := func(channel managedchat.Channel) error {
		if layout.ValidateIdentity(channel.ID) != nil || managedchat.ValidateChannelName(channel.Name) != nil || seenIDs[channel.ID] || seenNames[channel.Name] {
			return errors.New("invalid managed channel identity or order")
		}
		seenIDs[channel.ID], seenNames[channel.Name] = true, true
		if h.Schema == managedchat.LiveAccessRoomSchema {
			if channel.Members != nil || managedchat.ValidateAIRCChannelID(channel.AIRCID) != nil || lifecycleIDs[channel.AIRCID] {
				return errors.New("invalid live managed channel catalog identity")
			}
			lifecycleIDs[channel.AIRCID] = true
			return nil
		}
		if len(channel.Members) == 0 || len(channel.Members) > managedchat.MaxMembers+1 || !slices.Contains(channel.Members, human.ID) {
			return errors.New("managed channel lacks bounded human access")
		}
		for n, id := range channel.Members {
			if !active[id] || n > 0 && channel.Members[n-1] >= id {
				return errors.New("invalid managed channel member references or order")
			}
		}
		return nil
	}
	for i, channel := range h.Channels {
		if i > 1 && h.Channels[i-1].Name >= channel.Name {
			return errors.New("invalid managed channel order")
		}
		if err := validate(channel); err != nil {
			return err
		}
	}
	for i, channel := range h.ArchivedChannels {
		if i > 0 && h.ArchivedChannels[i-1].Name >= channel.Name {
			return errors.New("invalid archived channel order")
		}
		if err := validate(channel); err != nil {
			return err
		}
	}
	return managedchat.ValidateDeletedChannels(h.DeletedChannels, seenIDs, h.Generation)
}

// normalizedHeader projects legacy metadata to the same channel catalog shape
// as a read-only refresh and copies the slices the driver retains.
func normalizedHeader(h Header) Header {
	h.Identities = slices.Clone(h.Identities)
	if h.Schema == 1 {
		members := []string{}
		for _, identity := range h.Identities {
			if !identity.Revoked {
				members = append(members, identity.ID)
			}
		}
		slices.Sort(members)
		h.Schema, h.DefaultChannel = 2, h.Channel
		h.Channels = []managedchat.Channel{{ID: managedchat.LegacyChannelID(h.RoomID), Name: h.Channel, Members: members}}
	} else {
		h.Channels = slices.Clone(h.Channels)
		for i := range h.Channels {
			h.Channels[i].Members = slices.Clone(h.Channels[i].Members)
		}
	}
	h.ArchivedChannels = slices.Clone(h.ArchivedChannels)
	for i := range h.ArchivedChannels {
		h.ArchivedChannels[i].Members = slices.Clone(h.ArchivedChannels[i].Members)
	}
	h.DeletedChannels = slices.Clone(h.DeletedChannels)
	return h
}

// receiveCatalog preserves local read identity on both accepted and refused
// asynchronous snapshots. Validation remains in refreshCatalog.
func (d *channelDriver) receiveCatalog(c Catalog) {
	if err := d.refreshCatalog(c); err != nil {
		d.emit(Event{Kind: "catalog", State: "refused", Err: err, CatalogRead: c.Read})
	}
}

func (d *channelDriver) refreshCatalog(c Catalog) error {
	if c.RuntimeUnobserved {
		c.RuntimeApplied, c.Pending = false, nil
	}
	if err := validateHeader(c.Header); err != nil {
		return err
	}
	if raw, err := json.Marshal(c); err != nil || len(raw) > ResponseLimit {
		return errors.New("managed catalog exceeds its response bound")
	}
	next := normalizedHeader(c.Header)
	previous := normalizedHeader(d.catalog)
	// Both capabilities come from the confined client at connection time.
	// Catalog reads cannot change either live capability.
	next.Attachments = d.wire.header.Attachments
	next.SystemLocal = d.wire.header.SystemLocal
	// The room supplies its upload limit when the stream opens.
	next.ArtifactMaxBytes = d.wire.header.ArtifactMaxBytes
	if next.RoomID != previous.RoomID || next.DiskID != previous.DiskID || next.SelfAccount != previous.SelfAccount || next.HumanAccount != previous.HumanAccount {
		return errors.New("catalog identity changed; reconnect explicitly")
	}
	if next.Generation < previous.Generation {
		return errors.New("catalog generation is stale")
	}
	// Active and archived entries can exchange state under the same identity.
	// An identity may disappear only with its own deletion record.
	for _, old := range slices.Concat(previous.Channels, previous.ArchivedChannels) {
		same := func(channel managedchat.Channel) bool {
			return channel.ID == old.ID && channel.Name == old.Name && (old.AIRCID == "" || channel.AIRCID == old.AIRCID)
		}
		if !slices.ContainsFunc(next.Channels, same) && !slices.ContainsFunc(next.ArchivedChannels, same) &&
			!slices.ContainsFunc(next.DeletedChannels, func(deleted managedchat.DeletedChannel) bool { return deleted.ID == old.ID && deleted.Name == old.Name }) {
			return errors.New("catalog replaced or removed an existing channel identity")
		}
	}
	for _, old := range previous.DeletedChannels {
		if !slices.Contains(next.DeletedChannels, old) {
			return errors.New("catalog dropped a channel deletion record")
		}
	}
	// A saved nickname is a next-connection preference. Keep the current
	// protocol recipient/echo identity until reconnect, while comparing future
	// generations against the complete desired snapshot (including its nick).
	d.catalog = normalizedHeader(next)
	liveNick := d.wire.header.Nick
	d.wire.header = normalizedHeader(next)
	d.wire.header.Nick = liveNick
	for _, channel := range next.Channels {
		if d.channels[channel.Name] == nil {
			d.addChannel(channel.Name, "left")
		}
	}
	c.Header, c.Pending = normalizedHeader(next), slices.Clone(c.Pending)
	d.emit(Event{Kind: "catalog", Catalog: &c})
	d.markArchived(next)
	d.markDeleted(next.DeletedChannels)
	return nil
}

var errChannelArchived = errors.New("channel is archived; restore it before joining")

func (d *channelDriver) markArchived(next Header) {
	for _, entry := range next.Channels {
		ch := d.channels[entry.Name]
		if ch != nil && ch.archived {
			ch.archived = false
			ch.membership = "left"
			d.emit(Event{Kind: "membership", Channel: entry.Name, State: "left"})
		}
	}
	for _, entry := range next.ArchivedChannels {
		ch := d.channels[entry.Name]
		if ch == nil || ch.archived || ch.deleted {
			continue
		}
		ch.archived = true
		ch.membership, ch.bootstrap = "left", "unknown"
		ch.setup, ch.whoPending, ch.until = false, false, time.Time{}
		ch.adapter.resetRoster()
		d.cancelChannelHistory(entry.Name)
		d.cancelPins(entry.Name, errChannelArchived)
		d.emit(Event{Kind: "membership", Channel: entry.Name, State: "archived"})
	}
}

// errChannelDeleted refuses, before Write, any request for a name deleted
// after this connection opened, even if a new channel now has that name.
var errChannelDeleted = errors.New("channel was deleted/recreated; open a new chat connection to use it")

// markDeleted makes each name deleted after this connection's original
// generation unusable here. Its pending send or control keeps its genuine
// server outcome; queued setup and history for it are dropped; other
// channels and the connection continue.
func (d *channelDriver) markDeleted(deleted []managedchat.DeletedChannel) {
	for _, record := range deleted {
		channel := d.channels[record.Name]
		if record.Generation <= d.origin || channel == nil || channel.deleted {
			continue
		}
		channel.deleted = true
		channel.setup, channel.whoPending, channel.until = false, false, time.Time{}
		channel.adapter.resetRoster()
		d.cancelChannelHistory(record.Name)
		d.emit(Event{Kind: "membership", Channel: record.Name, State: "deleted", Err: errChannelDeleted})
		d.cancelPins(record.Name, errChannelDeleted)
	}
}
