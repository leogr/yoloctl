package managedchat

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/layout"
)

const MaxChannels = 16

// MaxDeletedChannels bounds the deletion ledger. A full ledger refuses another
// deletion before any effect; records are never dropped to make room.
const MaxDeletedChannels = 256

// DeletedChannel is the identity of a channel removed by an explicit delete:
// Generation is the room generation that deleted it. It stores no content,
// grants nothing and never reserves the name.
type DeletedChannel struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Generation    uint64 `json:"generation"`
	PurgedArchive bool   `json:"purged_archive,omitempty"`
}

// Channel names the native catalog identity. AIRCID is the selected daemon's
// lifecycle identity. Members belongs to the legacy archive and upgrade input.
type Channel struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	AIRCID  string   `json:"airc_id,omitempty"`
	Members []string `json:"members,omitempty"`
}

// ChannelMember binds one selection to the current enrollment and box.
type ChannelMember struct {
	MemberID string `json:"member_id"`
	BoxID    string `json:"box_id"`
}

// ValidateChannelMembers checks the shape of an exact channel roster.
func ValidateChannelMembers(selected []ChannelMember) error {
	if len(selected) > MaxMembers {
		return errors.New("channel selection exceeds the managed room's member capacity")
	}
	seen := make(map[string]bool, len(selected))
	for _, binding := range selected {
		if layout.ValidateIdentity(binding.MemberID) != nil || layout.ValidateIdentity(binding.BoxID) != nil {
			return errors.New("each channel selection needs an enrollment and box identity")
		}
		if seen[binding.MemberID] {
			return errors.New("duplicate enrollment in channel selection")
		}
		seen[binding.MemberID] = true
	}
	return nil
}

func (r *Room) channelACL(selected []ChannelMember, inventory Inventory) ([]string, error) {
	if err := ValidateChannelMembers(selected); err != nil {
		return nil, err
	}
	active := make(map[string]Member, len(r.Members))
	for _, member := range r.Members {
		if !member.Revoked {
			active[member.ID] = member
		}
	}
	members := make([]string, 1, len(selected)+1)
	members[0] = r.Human.ID
	for _, binding := range selected {
		member, ok := active[binding.MemberID]
		if !ok || member.BoxID != binding.BoxID || inventory.Declarations[member.Name] != binding.BoxID {
			return nil, errors.New("selected channel enrollment or box declaration changed; inspect the room again")
		}
		members = append(members, member.ID)
	}
	slices.Sort(members)
	return members, nil
}

func ValidateChannelName(name string) error {
	if len(name) < 2 || len(name) > 48 || name[0] != '#' {
		return errors.New("managed channel must be # followed by 1–47 lowercase ASCII letters, digits, - or _")
	}
	for _, c := range []byte(name[1:]) {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return errors.New("managed channel must be canonical lowercase ASCII without lists or whitespace")
		}
	}
	return nil
}

// NormalizeChannelName is for the CLI only. Storage and RPC validation require
// the canonical form instead of silently interpreting an ambiguous selector.
func NormalizeChannelName(name string) (string, error) {
	for _, c := range []byte(name) {
		if c >= 128 {
			return "", errors.New("managed channel names must be ASCII")
		}
	}
	if !strings.HasPrefix(name, "#") {
		name = "#" + name
	}
	name = strings.ToLower(name)
	return name, ValidateChannelName(name)
}

// LegacyChannelID supplies stable public identity without a read-side migration.
// A schema-2 upgrade preserves it; independent import remaps it like other IDs.
func LegacyChannelID(roomID string) string {
	sum := sha256.Sum256([]byte("yoloctl-chat-channel-v1\x00" + roomID + "\x00" + DefaultChannel))
	return hex.EncodeToString(sum[:16])
}

func cloneChannels(channels []Channel) []Channel {
	next := slices.Clone(channels)
	for i := range next {
		next[i].Members = slices.Clone(channels[i].Members)
	}
	return next
}

// ChannelCatalog returns an independent desired snapshot of a validated room.
// It never writes or changes schema, and says nothing about applied server ACLs.
func (r *Room) ChannelCatalog() []Channel {
	if r.Schema >= 2 {
		return cloneChannels(r.Channels)
	}
	members := []string{r.Human.ID}
	for _, member := range r.Members {
		if !member.Revoked {
			members = append(members, member.ID)
		}
	}
	slices.Sort(members)
	return []Channel{{ID: LegacyChannelID(r.ID), Name: DefaultChannel, Members: members}}
}

func (r *Room) validateChannels() error {
	if r.Schema == 1 {
		if r.Channels != nil || r.DeletedChannels != nil || r.ArchivedChannels != nil || r.ChannelLifecycle != nil || r.ChannelLifecyclePending {
			return errors.New("managed chat schema 1 cannot contain a channel catalog")
		}
		return nil
	}
	if len(r.Channels) == 0 || len(r.Channels) > MaxChannels || r.Channels[0].Name != DefaultChannel {
		return errors.New("managed chat needs a bounded channel catalog with #space first")
	}
	active := map[string]bool{r.Human.ID: true}
	for _, m := range r.Members {
		if !m.Revoked {
			active[m.ID] = true
		}
	}
	ids, names := map[string]bool{}, map[string]bool{}
	aircIDs := make(map[string]bool, len(r.Channels)+len(r.ArchivedChannels))
	validate := func(channel Channel) error {
		if err := layout.ValidateIdentity(channel.ID); err != nil {
			return err
		}
		if err := ValidateChannelName(channel.Name); err != nil {
			return err
		}
		if ids[channel.ID] || names[channel.Name] {
			return errors.New("managed channel IDs and names must be unique")
		}
		ids[channel.ID], names[channel.Name] = true, true
		if r.Schema == LiveAccessRoomSchema {
			if channel.Members != nil {
				return errors.New("live managed channels cannot contain a membership roster")
			}
			if channel.AIRCID != "" {
				if ValidateAIRCChannelID(channel.AIRCID) != nil || aircIDs[channel.AIRCID] {
					return errors.New("live managed channel lifecycle IDs must be valid and unique")
				}
				aircIDs[channel.AIRCID] = true
			}
			return nil
		}
		if channel.AIRCID != "" {
			return errors.New("legacy managed channels cannot bind a live lifecycle ID")
		}
		if len(channel.Members) == 0 || len(channel.Members) > MaxMembers+1 || !slices.Contains(channel.Members, r.Human.ID) {
			return errors.New("managed channel must contain the human and a bounded active-member ACL")
		}
		for j, id := range channel.Members {
			if !active[id] || j > 0 && channel.Members[j-1] >= id {
				return errors.New("managed channel ACL must contain sorted unique active member IDs")
			}
		}
		return nil
	}
	for i, channel := range r.Channels {
		if i > 1 && r.Channels[i-1].Name >= channel.Name {
			return errors.New("managed channels must be in catalog order")
		}
		if err := validate(channel); err != nil {
			return err
		}
	}
	for i, channel := range r.ArchivedChannels {
		if channel.Name == DefaultChannel || aircIDs[channel.AIRCID] || i > 0 && r.ArchivedChannels[i-1].Name >= channel.Name {
			return errors.New("archived channels must be distinct, non-default and in catalog order")
		}
		if err := ValidateAIRCChannelID(channel.AIRCID); err != nil {
			return err
		}
		aircIDs[channel.AIRCID] = true
		if err := validate(channel.Channel); err != nil {
			return err
		}
	}
	if err := ValidateDeletedChannels(r.DeletedChannels, ids, r.Generation); err != nil {
		return err
	}
	return r.validateChannelLifecycle()
}

// ValidateDeletedChannels checks a deletion ledger against the active channel
// IDs and the room generation: bounded, never the default channel, IDs unique
// and disjoint from active ones, generations positive, ordered and not newer
// than the room. Names may recur, in active entries or later records.
func ValidateDeletedChannels(deleted []DeletedChannel, activeIDs map[string]bool, generation uint64) error {
	if len(deleted) > MaxDeletedChannels {
		return errors.New("managed channel deletion ledger is full")
	}
	seen := map[string]bool{}
	for i, channel := range deleted {
		if err := layout.ValidateIdentity(channel.ID); err != nil {
			return err
		}
		if err := ValidateChannelName(channel.Name); err != nil {
			return err
		}
		if channel.Name == DefaultChannel || activeIDs[channel.ID] || seen[channel.ID] {
			return errors.New("deleted managed channel must be a unique non-default identity outside the active catalog")
		}
		seen[channel.ID] = true
		if channel.Generation == 0 || channel.Generation > generation || i > 0 && deleted[i-1].Generation > channel.Generation {
			return errors.New("deleted managed channel generations must be positive, ordered and not newer than the room")
		}
	}
	return nil
}

// RemovedChannelNames is the server's explicit deletion intent: deleted names
// absent from the current active catalog, sorted and unique. A current active
// name is never listed, even if an older identity with that name was deleted.
func (r *Room) RemovedChannelNames() []string {
	active := map[string]bool{}
	for _, channel := range r.ChannelCatalog() {
		active[channel.Name] = true
	}
	for _, channel := range r.ArchivedChannels {
		active[channel.Name] = true
	}
	if r.ChannelLifecycle != nil && r.ChannelLifecycle.Action == ChannelPurge {
		active[r.ChannelLifecycle.Name] = true
	}
	var names []string
	for _, channel := range slices.Backward(r.DeletedChannels) {
		// Only the latest deletion of a name supplies the server's removal
		// intent. Archived purges have their own incarnation-bound route.
		if active[channel.Name] {
			continue
		}
		active[channel.Name] = true
		if !channel.PurgedArchive {
			names = append(names, channel.Name)
		}
	}
	slices.Sort(names)
	return names
}

func (r *Room) reidentifyChannels(disk string) {
	r.Channels = cloneChannels(r.Channels)
	for i := range r.Channels {
		r.Channels[i].ID = ImportedID(disk, r.Channels[i].ID)
		for j, id := range r.Channels[i].Members {
			r.Channels[i].Members[j] = ImportedID(disk, id)
		}
		slices.Sort(r.Channels[i].Members)
	}
	// Deletion identities transfer with fresh IDs. The restored room starts a
	// new generation sequence, so every record belongs to its first one.
	r.DeletedChannels = slices.Clone(r.DeletedChannels)
	for i := range r.DeletedChannels {
		r.DeletedChannels[i].ID = ImportedID(disk, r.DeletedChannels[i].ID)
		r.DeletedChannels[i].Generation = r.Generation
	}
}

func (r *Room) enrollDefaultChannel(memberID string) {
	if r.Schema == 2 {
		r.Channels[0].Members = append(r.Channels[0].Members, memberID)
		slices.Sort(r.Channels[0].Members)
	}
}

func (r *Room) revokeChannels(memberID string) {
	remove := func(id string) bool { return id == memberID }
	for i := range r.Channels {
		r.Channels[i].Members = slices.DeleteFunc(r.Channels[i].Members, remove)
	}
	for i := range r.ArchivedChannels {
		r.ArchivedChannels[i].Members = slices.DeleteFunc(r.ArchivedChannels[i].Members, remove)
	}
}

func (s Store) channelMutation(roomID string, generation uint64, inventory Inventory) (*Room, error) {
	if err := layout.ValidateIdentity(roomID); err != nil {
		return nil, err
	}
	r, err := s.mutation(generation, inventory)
	if err != nil {
		return nil, err
	}
	if r.ID != roomID {
		return nil, errors.New("managed channel belongs to a different room")
	}
	if r.ChannelLifecyclePending {
		return nil, errors.New("channel lifecycle application is pending; inspect the room and use explicit chat ensure to reconcile it")
	}
	id, declared := inventory.Declarations[r.Server.Name]
	if declared && id != r.Server.ID || !declared && inventory.Runtime[r.Server.Name] {
		return nil, errors.New("managed server incarnation conflicts with its room reservation")
	}
	return r, nil
}

// ErrDefaultChannelRoster reports an attempt to select #space's roster at creation.
var ErrDefaultChannelRoster = errors.New("the default channel #space is protected; create cannot select its roster")

// CreateChannel records access for exactly the selected members and the human.
// The caller owns runtime preflight/application, native locking and receipts.
// A repeated name is a no-op only after all identity/CAS/ownership checks.
func (s Store) CreateChannel(roomID, name string, generation uint64, inventory Inventory, selected ...ChannelMember) (*Room, error) {
	if err := ValidateChannelName(name); err != nil {
		return nil, err
	}
	if name == DefaultChannel && len(selected) != 0 {
		return nil, ErrDefaultChannelRoster
	}
	r, err := s.channelMutation(roomID, generation, inventory)
	if err != nil {
		return nil, err
	}
	members, err := r.channelACL(selected, inventory)
	if err != nil {
		return nil, err
	}
	catalog := r.ChannelCatalog()
	for _, channel := range catalog {
		if channel.Name == name {
			if r.Schema != LiveAccessRoomSchema && name != DefaultChannel && !slices.Equal(channel.Members, members) {
				return nil, errors.New("channel already exists with a different roster; inspect it before changing access")
			}
			return r, nil
		}
	}
	for _, channel := range r.ArchivedChannels {
		if channel.Name == name {
			return nil, errors.New("channel name is reserved by archived history; restore it or explicitly purge it")
		}
	}
	if len(catalog) >= MaxChannels {
		return nil, errors.New("managed channel catalog is full")
	}
	r.clearChannelLifecycle(name)
	if r.Schema == LiveAccessRoomSchema {
		members = nil
	}
	catalog = append(catalog, Channel{ID: NewID(), Name: name, Members: members})
	slices.SortFunc(catalog[1:], func(a, b Channel) int { return strings.Compare(a.Name, b.Name) })
	r.Schema, r.Channels = max(r.Schema, 2), catalog
	r.Generation++
	if err := s.save(r); err != nil {
		return nil, err
	}
	return r, nil
}

// DeleteChannel removes one non-default channel from the desired catalog and
// records only its identity under the new generation. The caller owns the
// runtime capability/proof preflight, publication, the one reload and receipts.
func (s Store) DeleteChannel(roomID, channelID string, generation uint64, inventory Inventory) (*Room, error) {
	if err := layout.ValidateIdentity(channelID); err != nil {
		return nil, err
	}
	r, err := s.channelMutation(roomID, generation, inventory)
	if err != nil {
		return nil, err
	}
	catalog := r.ChannelCatalog()
	index := slices.IndexFunc(catalog, func(c Channel) bool { return c.ID == channelID })
	if index < 0 {
		return nil, errors.New("managed channel identity is not in this room")
	}
	if index == 0 || catalog[index].Name == DefaultChannel {
		return nil, errors.New("the default channel #space cannot be deleted")
	}
	if len(r.DeletedChannels) >= MaxDeletedChannels {
		return nil, errors.New("managed channel deletion ledger is full")
	}
	r.clearChannelLifecycle(catalog[index].Name)
	r.Generation++
	r.DeletedChannels = append(slices.Clone(r.DeletedChannels), DeletedChannel{ID: channelID, Name: catalog[index].Name, Generation: r.Generation})
	r.Schema, r.Channels = max(r.Schema, 2), slices.Delete(catalog, index, index+1)
	if err := s.save(r); err != nil {
		return nil, err
	}
	return r, nil
}

// SetChannelMember changes one desired ACL, never the room account or token.
// Every selector is immutable and scoped to the verified room/disk. Box names
// are resolved from this room's ledger. Grants require matching declarations;
// removal may reduce access after that declaration disappears or is replaced.
func (s Store) SetChannelMember(roomID, channelID, memberID, boxID string, allowed bool, generation uint64, inventory Inventory) (*Room, error) {
	for _, id := range []string{channelID, memberID, boxID} {
		if err := layout.ValidateIdentity(id); err != nil {
			return nil, err
		}
	}
	r, err := s.channelMutation(roomID, generation, inventory)
	if err != nil {
		return nil, err
	}
	if r.Schema == LiveAccessRoomSchema {
		return nil, errors.New("live channel access changes require the verified private AIRC controller")
	}
	current := false
	for _, member := range r.Members {
		if member.ID == memberID && !member.Revoked && member.BoxID == boxID && (!allowed || inventory.Declarations[member.Name] == boxID) {
			current = true
			break
		}
	}
	if !current {
		return nil, errors.New("channel ACL change requires the current enrolled member and box identity")
	}
	catalog := r.ChannelCatalog()
	index := slices.IndexFunc(catalog, func(c Channel) bool { return c.ID == channelID })
	if index < 0 {
		return nil, errors.New("managed channel identity is not in this room")
	}
	if slices.Contains(catalog[index].Members, memberID) == allowed {
		return r, nil
	}
	if allowed {
		catalog[index].Members = append(catalog[index].Members, memberID)
		slices.Sort(catalog[index].Members)
	} else {
		catalog[index].Members = slices.DeleteFunc(catalog[index].Members, func(id string) bool { return id == memberID })
	}
	r.Schema, r.Channels = 2, catalog
	r.Generation++
	if err := s.save(r); err != nil {
		return nil, err
	}
	return r, nil
}
