package managedchat

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"

	"github.com/leogr/yoloctl/internal/boxrole"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/safepath"
)

const ChannelRolesFile = "channel-roles.json"

// ChannelRole selects one exact enrolled declaration in one channel. It
// belongs to the private room manifest, outside the server ACL and bootstrap.
type ChannelRole struct {
	ChannelID string           `json:"channel_id"`
	MemberID  string           `json:"member_id"`
	BoxID     string           `json:"box_id"`
	Role      boxrole.Snapshot `json:"role"`
}

func (r *Room) channelRoleMember(channelID, memberID, boxID string) bool {
	index := slices.IndexFunc(r.Members, func(m Member) bool {
		return !m.Revoked && m.ID == memberID && m.BoxID == boxID
	})
	if index < 0 {
		return false
	}
	for _, c := range r.ChannelCatalog() {
		if c.ID == channelID {
			return slices.Contains(c.Members, memberID)
		}
	}
	return false
}

func (r *Room) ChannelRole(channelID, memberID, boxID string) *boxrole.Snapshot {
	if !r.channelRoleMember(channelID, memberID, boxID) {
		return nil
	}
	for _, a := range r.ChannelRoles {
		if a.ChannelID == channelID && a.MemberID == memberID && a.BoxID == boxID {
			return &a.Role
		}
	}
	return nil
}

func (r *Room) validateChannelRoles() error {
	if r.Schema == 1 && r.ChannelRoles != nil {
		return errors.New("managed chat schema 1 cannot contain channel roles")
	}
	seen := map[[2]string]bool{}
	for _, a := range r.ChannelRoles {
		for _, id := range []string{a.ChannelID, a.MemberID, a.BoxID} {
			if err := layout.ValidateIdentity(id); err != nil {
				return err
			}
		}
		key := [2]string{a.ChannelID, a.MemberID}
		if seen[key] {
			return errors.New("duplicate managed chat channel role")
		}
		seen[key] = true
		if err := a.Role.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func (r *Room) pruneChannelRoles() {
	if len(r.ChannelRoles) == 0 {
		return
	}
	active, gone := make(map[string][]string), make(map[string]bool)
	for _, c := range r.ChannelCatalog() {
		active[c.ID] = c.Members
	}
	for _, c := range r.DeletedChannels {
		gone[c.ID] = true
	}
	members := make(map[string]string)
	for _, m := range r.Members {
		if !m.Revoked {
			members[m.ID] = m.BoxID
		}
	}
	r.ChannelRoles = slices.DeleteFunc(slices.Clone(r.ChannelRoles), func(a ChannelRole) bool {
		roster, isActive := active[a.ChannelID]
		return gone[a.ChannelID] || members[a.MemberID] != a.BoxID || isActive && !slices.Contains(roster, a.MemberID)
	})
}

// SetChannelRole keeps the ACL generation unchanged. The caller holds the
// native space lock and has checked the exact server's applied ACL.
func (s Store) SetChannelRole(roomID string, generation uint64, channelID, memberID, boxID string, role *boxrole.Snapshot) (*Room, error) {
	r, err := s.Load()
	if err != nil {
		return nil, err
	}
	if r.ID != roomID || r.Generation != generation || !r.RuntimeEnabled || !r.Prepared ||
		!r.channelRoleMember(channelID, memberID, boxID) {
		return nil, errors.New("channel role requires the current applied channel, member and declaration")
	}
	if err := role.Validate(); err != nil {
		return nil, err
	}
	existing := r.ChannelRole(channelID, memberID, boxID)
	if existing == nil && role == nil || existing != nil && role != nil && *existing == *role {
		return r, nil
	}
	if r.Schema == 1 {
		r.Channels = r.ChannelCatalog()
		r.Schema = 2
	}
	r.ChannelRoles = slices.DeleteFunc(r.ChannelRoles, func(a ChannelRole) bool {
		return a.ChannelID == channelID && a.MemberID == memberID
	})
	if role != nil {
		r.ChannelRoles = append(r.ChannelRoles, ChannelRole{ChannelID: channelID, MemberID: memberID, BoxID: boxID, Role: *role})
	}
	return r, s.save(r)
}

func (r *Room) reidentifyChannelRoles(disk string) {
	r.ChannelRoles = slices.Clone(r.ChannelRoles)
	for i := range r.ChannelRoles {
		a := &r.ChannelRoles[i]
		a.ChannelID = ImportedID(disk, a.ChannelID)
		a.MemberID = ImportedID(disk, a.MemberID)
		a.BoxID = ImportedID(disk, a.BoxID)
	}
}

type projectedChannelRole struct {
	Channel string `json:"channel"`
	ChannelRole
}

type memberRoleProjection struct {
	RoomID   string                 `json:"room_id"`
	DiskID   string                 `json:"disk_id"`
	MemberID string                 `json:"member_id"`
	BoxID    string                 `json:"box_id"`
	Roles    []projectedChannelRole `json:"roles"`
}

// ChannelRoleDelivery compares the saved assignment with the exact member
// file. A missing file is pending only when this channel has a saved role.
func (s Store) ChannelRoleDelivery(room *Room, channelID, memberID, boxID string, role *boxrole.Snapshot) (string, error) {
	member, err := room.RevokeTarget(memberID)
	if err != nil {
		return "", err
	}
	if member.Revoked || member.BoxID != boxID {
		return "", nil
	}
	dir, err := s.memberRelative(room, member)
	if err != nil {
		return "", err
	}
	raw, err := privateFile(s.Disk, filepath.Join(dir, ChannelRolesFile), MaxDocument, s.UID, s.GID)
	if errors.Is(err, fs.ErrNotExist) {
		if role != nil {
			return "pending", nil
		}
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var projection memberRoleProjection
	if err := json.Unmarshal(raw, &projection); err != nil {
		return "", err
	}
	if projection.RoomID != room.ID || projection.DiskID != room.DiskID || projection.MemberID != memberID || projection.BoxID != boxID {
		return "pending", nil
	}
	for _, current := range projection.Roles {
		if current.ChannelID == channelID {
			if role != nil && current.MemberID == memberID && current.BoxID == boxID && current.Role == *role {
				return "applied", nil
			}
			return "pending", nil
		}
	}
	if role != nil {
		return "pending", nil
	}
	return "", nil
}

// PublishChannelRoles writes only each member's active roles to the directory
// already bound read-only in that member's box. Call only after the server
// has confirmed the current room configuration and ACL generation.
func (s Store) PublishChannelRoles(roomID string, appliedGeneration uint64) error {
	r, err := s.Load()
	if err != nil {
		return err
	}
	if r.ID != roomID || r.Generation != appliedGeneration || !r.RuntimeEnabled || !r.Prepared {
		return errors.New("channel role delivery requires the current applied room generation")
	}
	active := map[string]Channel{}
	for _, channel := range r.ChannelCatalog() {
		active[channel.ID] = channel
	}
	roles := make(map[string][]projectedChannelRole)
	for _, a := range r.ChannelRoles {
		channel, ok := active[a.ChannelID]
		if ok && slices.Contains(channel.Members, a.MemberID) {
			roles[a.MemberID] = append(roles[a.MemberID], projectedChannelRole{Channel: channel.Name, ChannelRole: a})
		}
	}
	for _, m := range r.Members {
		if m.Revoked {
			continue
		}
		rel, err := s.memberRelative(r, m)
		if err != nil {
			return err
		}
		file := filepath.Join(rel, ChannelRolesFile)
		have, err := privateFile(s.Disk, file, MaxDocument, s.UID, s.GID)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		own := slices.DeleteFunc(roles[m.ID], func(a projectedChannelRole) bool {
			return m.Revoked || a.BoxID != m.BoxID
		})
		if len(own) == 0 && have == nil {
			continue
		}
		if err := safepath.VerifyPrivateDirectory(s.Disk, rel, s.UID, s.GID); err != nil {
			return err
		}
		if own == nil {
			own = []projectedChannelRole{}
		}
		raw, err := json.Marshal(memberRoleProjection{RoomID: roomID, DiskID: r.DiskID, MemberID: m.ID, BoxID: m.BoxID, Roles: own})
		if err != nil {
			return err
		}
		if bytes.Equal(raw, have) {
			continue
		}
		if err := s.put(file, raw, s.UID, s.GID); err != nil {
			return err
		}
	}
	return nil
}
