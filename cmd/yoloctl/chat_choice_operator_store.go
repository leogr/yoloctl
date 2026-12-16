package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/pelletier/go-toml/v2"
)

// choiceOperatorScope selects active channel incarnations in the host's catalog.
type choiceOperatorScope struct {
	DiskID     string   `json:"disk_id"`
	RoomID     string   `json:"room_id"`
	ChannelIDs []string `json:"channel_ids"`
}

// choiceOperatorSnapshot is an interpretation aid for confirmed chat messages.
type choiceOperatorSnapshot struct {
	DiskID   string              `json:"disk_id"`
	RoomID   string              `json:"room_id"`
	Accounts map[string][]string `json:"accounts_by_channel"`
}

type choiceOperatorRecord struct {
	DiskID    string `json:"disk_id"`
	RoomID    string `json:"room_id"`
	ChannelID string `json:"channel_id"`
	Members   []byte `json:"members"`
}

// Each ledger slot costs one bit. This read bound includes the maximum
// base64-encoded set and the three fixed-size identities.
const choiceOperatorRecordBytes = 512

// choiceOperatorSlots encodes the verified IRC account list in ledger order.
func choiceOperatorSlots(operators []string, slots map[string]int, size int) []byte {
	set := make([]byte, (size+7)/8)
	last := -1
	for _, account := range operators {
		slot, ok := slots[account]
		if !ok {
			continue // the human's exception is independent of operator history
		}
		set[slot/8] |= 1 << (slot % 8)
		last = max(last, slot/8)
	}
	return set[:last+1]
}

// recordChoiceOperators persists the exact rendered ACL after the controller
// has confirmed it was applied. The caller holds the native mutation lock.
func recordChoiceOperators(s managedchat.Store, roomID string, want managedchat.Rendered) error {
	r, err := s.Load()
	if err != nil {
		return err
	}
	if r.ID != roomID || r.Generation != want.Generation || !r.Prepared || !r.RuntimeEnabled || r.ChannelLifecyclePending {
		return errors.New("managed chat scope changed before recording choice operators")
	}
	if r.Schema == managedchat.LiveAccessRoomSchema {
		return errors.New("live choice operator history requires verified channel access")
	}
	if !hasChoiceOperators(r) {
		return nil
	}
	// The privately published configuration is the same one the control
	// reply proved. Read its effective ACL without deriving authority again.
	base, _ := layout.ChatRoomRelative(r.ID)
	raw, err := privateChoiceOperatorFile(s.Disk, filepath.Join(base, "server/config", managedchat.ServerConfigFile), managedchat.MaxDocument, s.UID, s.GID)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(raw)
	if hex.EncodeToString(digest[:]) != want.ConfigSHA256 {
		return errors.New("managed chat publication changed before recording choice operators")
	}
	var doc struct {
		Channels []struct {
			Name      string   `toml:"name"`
			Operators []string `toml:"operators"`
		} `toml:"channels"`
	}
	if err := toml.Unmarshal(raw, &doc); err != nil {
		return errors.New("invalid published managed chat ACL")
	}
	catalog := r.ChannelCatalog()
	if len(doc.Channels) != len(catalog) {
		return errors.New("published managed chat ACL differs from the channel catalog")
	}
	for i, ch := range catalog {
		if ch.Name != doc.Channels[i].Name {
			return errors.New("published managed chat channel differs from the catalog")
		}
	}
	slots := map[string]int{}
	for i, member := range r.Members {
		account, _ := managedchat.AuthAccount(member.ID)
		slots[account] = i
	}
	var failures []error
	for i, channel := range catalog {
		set := choiceOperatorSlots(doc.Channels[i].Operators, slots, len(r.Members))
		if len(set) == 0 {
			continue
		}
		if err := unionChoiceOperators(s, r, channel.ID, set); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", channel.Name, err))
		}
	}
	return errors.Join(failures...)
}

func unionChoiceOperators(s managedchat.Store, r *managedchat.Room, channel string, applied []byte) error {
	rel, err := choiceOperatorRelative(r.ID, channel)
	if err != nil {
		return err
	}
	uid, gid := os.Geteuid(), os.Getegid()
	dir := filepath.Dir(rel)
	if err := safepath.VerifyPrivateDirectory(s.Disk, dir, uid, gid); errors.Is(err, os.ErrNotExist) {
		if err := safepath.PrivateDirectory(s.Disk, dir, uid, gid); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	old, err := choiceOperatorBits(s, r, channel, rel)
	if err != nil {
		return err
	}
	next := make([]byte, max(len(old), len(applied)))
	copy(next, old)
	for i, mask := range applied {
		next[i] |= mask
	}
	if bytes.Equal(old, next) {
		return nil
	}
	raw, err := json.Marshal(choiceOperatorRecord{r.DiskID, r.ID, channel, next})
	if err != nil {
		return err
	}
	return safepath.WriteFileOwned(s.Disk, rel, raw, 0600, uid, gid)
}

func choiceOperatorBits(s managedchat.Store, r *managedchat.Room, channel, rel string) ([]byte, error) {
	raw, err := privateChoiceOperatorFile(s.Disk, rel, choiceOperatorRecordBytes, os.Geteuid(), os.Getegid())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record choiceOperatorRecord
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&record); err != nil || decoder.Decode(new(any)) != io.EOF ||
		record.DiskID != r.DiskID || record.RoomID != r.ID || record.ChannelID != channel {
		return nil, errors.New("invalid managed chat choice-operator record")
	}
	for i, mask := range record.Members {
		if i >= (len(r.Members)+7)/8 || mask != 0 && i*8+bits.Len8(mask) > len(r.Members) {
			return nil, errors.New("managed chat choice-operator record names an unknown enrollment")
		}
	}
	return record.Members, nil
}

// readChoiceOperators reads scoped history without consulting the server or
// credentials. Atomic private writes allow this read beside a mutation.
func readChoiceOperators(s managedchat.Store, scope choiceOperatorScope) (choiceOperatorSnapshot, error) {
	var result choiceOperatorSnapshot
	r, err := s.ReadManifestSnapshot()
	if err != nil {
		return result, err
	}
	if r.ID != scope.RoomID || r.DiskID != scope.DiskID || !r.Prepared || !r.RuntimeEnabled {
		return result, errors.New("managed chat room or disk changed; reopen the chat")
	}
	channels := r.ChannelCatalog()
	if len(scope.ChannelIDs) > len(channels) {
		return result, errors.New("choice operator request exceeds the active channel catalog")
	}
	active := map[string]bool{}
	for _, ch := range channels {
		active[ch.ID] = true
	}
	for _, id := range scope.ChannelIDs {
		if !active[id] {
			return result, errors.New("choice operator channel is inactive or repeated; refresh the chat catalog")
		}
		delete(active, id)
	}
	accounts := make(map[string][]string, len(scope.ChannelIDs))
	for _, id := range scope.ChannelIDs {
		rel, err := choiceOperatorRelative(r.ID, id)
		if err != nil {
			return result, err
		}
		accounts[id] = nil
		if err := safepath.VerifyPrivateDirectory(s.Disk, filepath.Dir(rel), os.Geteuid(), os.Getegid()); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return result, err
		}
		set, err := choiceOperatorBits(s, r, id, rel)
		if err != nil {
			return result, err
		}
		for i, member := range r.Members {
			if i/8 < len(set) && set[i/8]&(1<<(i%8)) != 0 {
				account, _ := managedchat.AuthAccount(member.ID)
				accounts[id] = append(accounts[id], account)
			}
		}
	}
	return choiceOperatorSnapshot{DiskID: r.DiskID, RoomID: r.ID, Accounts: accounts}, nil
}

func choiceOperatorRelative(room, channel string) (string, error) {
	base, err := layout.ChatRoomRelative(room)
	if err != nil {
		return "", err
	}
	if err := layout.ValidateIdentity(channel); err != nil {
		return "", err
	}
	return filepath.Join(base, "operators-ever", channel+".json"), nil
}

func privateChoiceOperatorFile(root, rel string, limit int64, uid, gid int) ([]byte, error) {
	raw, info, err := safepath.ReadFileInfo(root, rel, limit)
	if err != nil {
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(uid) || st.Gid != uint32(gid) || info.Mode().Perm() != 0600 || st.Nlink != 1 {
		return nil, errors.New("managed chat file is not private to its expected owner")
	}
	return raw, nil
}

func hasChoiceOperators(room *managedchat.Room) bool {
	return slices.ContainsFunc(room.Members, func(member managedchat.Member) bool {
		return member.ChannelOperator && !member.Revoked
	})
}

func readableChoiceOperators(room *managedchat.Room, access managedchat.ChannelStatus) map[string]int {
	readable := make(map[string]int)
	if access.Mode == nil || access.State != "active" {
		return readable
	}
	for i, member := range room.Members {
		if member.Revoked || !member.ChannelOperator {
			continue
		}
		account, _ := managedchat.AuthAccount(member.ID)
		if *access.Mode == managedchat.ChannelOpen || slices.ContainsFunc(access.Grants, func(grant managedchat.ChannelGrant) bool {
			return grant.Account == account
		}) {
			readable[account] = i
		}
	}
	return readable
}

func recordObservedChoiceOperators(store managedchat.Store, room *managedchat.Room, channelID string, access managedchat.ChannelStatus) error {
	readable := readableChoiceOperators(room, access)
	accounts := make([]string, 0, len(readable))
	for account := range readable {
		accounts = append(accounts, account)
	}
	set := choiceOperatorSlots(accounts, readable, len(room.Members))
	if len(set) == 0 {
		return nil
	}
	return unionChoiceOperators(store, room, channelID, set)
}

// The live room must prove its applied distribution and first channel UUIDs
// even when the optional history has no accounts to record.
func proveLiveChannelPublication(ctx context.Context, store managedchat.Store, room *managedchat.Room, control managedchat.Control) (*managedchat.Room, managedchat.Applied, error) {
	applied, err := verifiedChannelAccess(ctx, store, room, control)
	if err != nil {
		return nil, applied, err
	}
	var observed []managedchat.ChannelStatus
	for _, channel := range room.ChannelCatalog() {
		if channel.AIRCID != "" {
			continue
		}
		access, err := control.ChannelStatus(ctx, channel.Name, applied)
		if err != nil {
			return nil, applied, err
		}
		if access.State != "active" {
			return nil, applied, fmt.Errorf("%s is not active in the applied catalog", channel.Name)
		}
		observed = append(observed, access)
	}
	if len(observed) != 0 {
		room, err = store.RecordChannelLifecycleIDs(room, observed)
	}
	return room, applied, err
}

func recordLiveChoiceOperators(ctx context.Context, store managedchat.Store, room *managedchat.Room, control managedchat.Control, applied managedchat.Applied) error {
	if !hasChoiceOperators(room) {
		return nil
	}
	var failures []error
	for _, channel := range room.ChannelCatalog() {
		access, err := observeChannelAccess(ctx, control, applied, channel)
		if err == nil {
			err = recordObservedChoiceOperators(store, room, channel.ID, access)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", channel.Name, err))
		}
	}
	return errors.Join(failures...)
}
