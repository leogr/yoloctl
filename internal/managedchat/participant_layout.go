package managedchat

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/safepath"
)

const (
	LayoutLabel      = "yoloctl.chat.layout"
	FixedLayout      = "1"
	DiskLabel        = "yoloctl.chat.disk"
	MemberInodeLabel = "yoloctl.chat.member-dir"
	ClientInodeLabel = "yoloctl.chat.client-dir"
)

// ParticipantFolders identifies both leaves independently of membership.
type ParticipantFolders struct {
	Member uint64
	Client uint64
}

type participantLayout struct {
	Disk      string
	Box       string
	Preparing bool `json:",omitempty"`
	ParticipantFolders
}

// AllocationMember reports which existing credential leaf an allocation may
// retain. It inspects only the exact room/declaration and writes nothing.
func (s Store) AllocationMember(box Box) (struct{ Server, Member, Legacy bool }, error) {
	var owner struct{ Server, Member, Legacy bool }
	r, err := s.Load()
	if errors.Is(err, os.ErrNotExist) {
		_, err = s.EndpointRoom(false)
		return owner, err
	}
	if err != nil {
		return owner, err
	}
	if r.Server.Name == box.Name {
		if r.Server.ID != box.ID || r.Backend.IsService() {
			return owner, errors.New("managed chat server declaration differs from its reservation")
		}
		owner.Server = true
		return owner, nil
	}
	m, err := s.verifiedParticipant(r, box)
	if err != nil || m.ID == "" {
		return owner, err
	}
	owner.Member, err = s.UsesBoxData(r, m)
	owner.Legacy = err == nil && !owner.Member
	if owner.Member {
		if _, err := s.participantClientStore(r, m, true, false); err != nil {
			return owner, &MemberStorageError{Member: m, Space: s.Space, Err: err}
		}
	}
	return owner, err
}

// ParticipantProjection derives the fixed bind and the current active member
// independently. The public endpoint is available even before room creation.
func (s Store) ParticipantProjection(box Box, reserve bool) (*Projection, error) {
	if err := box.Validate(); err != nil {
		return nil, err
	}
	id, err := s.EndpointRoom(reserve)
	if err != nil {
		return nil, err
	}
	endpoint, err := layout.ChatEndpointDir(id)
	if err != nil {
		return nil, err
	}
	p := &Projection{RoomID: id, DiskID: s.DiskID, BoxID: box.ID, Fixed: true,
		MemberMount: MemberDataMount, Binds: []Bind{{Source: endpoint, Target: EndpointMount, ReadOnly: true}}}
	r, err := s.Load()
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	if r.ID != id {
		return nil, errors.New("managed chat room changed while selecting participant projection")
	}
	member, err := s.activeParticipant(r, box)
	if err != nil {
		return nil, err
	}
	p.MemberID = member.ID
	if member.ID != "" {
		p.ClientStore, err = s.participantClientStore(r, member, reserve, reserve)
		if err != nil {
			return nil, &MemberStorageError{Member: member, Space: s.Space, Err: err}
		}
	}
	return p, nil
}

func (s Store) activeParticipant(r *Room, box Box) (Member, error) {
	m, err := s.verifiedParticipant(r, box)
	if err != nil || m.ID == "" {
		return m, err
	}
	native, err := s.UsesBoxData(r, m)
	if err != nil {
		return Member{}, err
	}
	if !native {
		return Member{}, fmt.Errorf("box %s has a legacy chat projection; run yoloctl space upgrade %s on the host", box.Name, s.Space)
	}
	return m, nil
}

func (s Store) verifiedParticipant(r *Room, box Box) (Member, error) {
	if r.Server.Name == box.Name {
		return Member{}, errors.New("managed chat server cannot use the personal box layout")
	}
	for _, m := range r.Members {
		if m.Revoked || m.Name != box.Name {
			continue
		}
		if m.BoxID != box.ID {
			return Member{}, fmt.Errorf("box name was reused; run yoloctl chat revoke %s --space %s before enrolling", m.ID, s.Space)
		}
		if !r.Prepared {
			return Member{}, errors.New("managed chat storage is not prepared; run chat ensure first")
		}
		if err := s.verifyRoom(r); err != nil {
			return Member{}, err
		}
		if err := s.verifyMember(r, m); err != nil {
			return Member{}, &MemberStorageError{Member: m, Space: s.Space, Err: err}
		}
		return m, nil
	}
	return Member{}, nil
}

// ReadParticipantFolders verifies the saved claim against both native leaves.
// Losing or replacing either leaf cannot be repaired behind an existing bind.
func (s Store) ReadParticipantFolders(box Box) (ParticipantFolders, error) {
	claim, err := s.readParticipantLayout(box)
	if err != nil {
		return ParticipantFolders{}, err
	}
	if claim.Preparing {
		return ParticipantFolders{}, errors.New("managed chat folders were not fully prepared")
	}
	return s.verifyParticipantFolders(box.Name, claim.ParticipantFolders)
}

func (s Store) verifyParticipantFolders(box string, want ParticipantFolders) (ParticipantFolders, error) {
	member, err := s.boxData().LeafIdentity(box, MemberDataFolder)
	if err != nil {
		return ParticipantFolders{}, fmt.Errorf("cannot verify managed chat member folder: %v", err)
	}
	client, err := s.boxData().LeafIdentity(box, ClientDataFolder)
	if err != nil && !errors.Is(err, boxdata.ErrLeafMode) {
		// Once the claim exists, a missing leaf is distinct from a missing claim.
		return ParticipantFolders{}, fmt.Errorf("cannot verify managed chat client folder: %v", err)
	}
	if folders := (ParticipantFolders{Member: member, Client: client}); folders != want {
		return ParticipantFolders{}, errors.New("managed chat folder identity changed on the native disk")
	}
	return want, err
}

func (s Store) readParticipantLayout(box Box) (participantLayout, error) {
	var claim participantLayout
	rel, err := layout.ChatBoxLayoutRelative(box.Name)
	if err != nil {
		return claim, err
	}
	if err := safepath.VerifyPrivateDirectory(s.Disk, filepath.Dir(rel), os.Geteuid(), os.Getegid()); err != nil {
		return claim, err
	}
	raw, err := privateFile(s.Disk, rel, 4096, os.Geteuid(), os.Getegid())
	if err != nil {
		return claim, err
	}
	if err := json.Unmarshal(raw, &claim); err != nil {
		return claim, err
	}
	canonical, err := json.Marshal(claim)
	if err != nil || !bytes.Equal(raw, canonical) || claim.Disk != s.DiskID || claim.Box != box.ID ||
		layout.ValidateIdentity(box.ID) != nil || !claim.Preparing && (claim.Member == 0 || claim.Client == 0 || claim.Member == claim.Client) {
		return claim, errors.New("managed chat folder ownership does not match the box declaration and disk")
	}
	return claim, nil
}

func (s Store) participantFolderIdentities(box string) (ParticipantFolders, error) {
	member, err := s.boxData().LeafIdentity(box, MemberDataFolder)
	if err != nil {
		return ParticipantFolders{}, err
	}
	client, err := s.boxData().LeafIdentity(box, ClientDataFolder)
	if err != nil {
		return ParticipantFolders{}, err
	}
	return ParticipantFolders{Member: member, Client: client}, nil
}

// CheckParticipantFolders checks allocation destinations before replacing a
// container. A previously projected active membership proves the native
// credential leaf. A declared chat feature also owns its existing client
// leaf. Every other occupied path needs the approved preservation step.
func (s Store) CheckParticipantFolders(box Box, activeMember, declaredChat bool) error {
	return s.checkParticipantFolders(box, activeMember, declaredChat, false)
}

// CheckParticipantAllocation permits mode repair for the claimed writable
// client folder only. Live reads and enrollment keep the strict check.
func (s Store) CheckParticipantAllocation(box Box, activeMember, declaredChat bool) error {
	return s.checkParticipantFolders(box, activeMember, declaredChat, true)
}

func (s Store) checkParticipantFolders(box Box, activeMember, declaredChat, repairMode bool) error {
	claim, err := s.readParticipantLayout(box)
	if err == nil && !claim.Preparing {
		if _, err := s.verifyParticipantFolders(box.Name, claim.ParticipantFolders); err != nil &&
			(!repairMode || !errors.Is(err, boxdata.ErrLeafMode)) {
			return err
		}
		return s.checkCredentialLeaf(box.Name, activeMember)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for i, folder := range []string{MemberDataFolder, ClientDataFolder} {
		previous := [2]uint64{claim.Member, claim.Client}[i]
		inode, err := s.boxData().LeafIdentity(box.Name, folder)
		if errors.Is(err, os.ErrNotExist) {
			if previous != 0 {
				return fmt.Errorf("managed chat folder %s disappeared while preparing", folder)
			}
			continue
		}
		if err != nil {
			return err
		}
		if claim.Preparing {
			if previous != 0 {
				if previous != inode {
					return fmt.Errorf("managed chat folder %s changed while preparing", folder)
				}
			} else if err := s.checkEmptyParticipantFolder(box.Name, folder); err != nil {
				return err
			}
			continue
		}
		if !declaredChat && (!activeMember || folder != MemberDataFolder) {
			return fmt.Errorf("box %s has an existing %s folder; review preservation with yoloctl space upgrade %s on the host", box.Name, folder, s.Space)
		}
	}
	return s.checkCredentialLeaf(box.Name, activeMember)
}

func (s Store) checkCredentialLeaf(box string, activeMember bool) error {
	if activeMember {
		return nil
	}
	return s.checkEmptyParticipantFolder(box, MemberDataFolder)
}

func (s Store) checkEmptyParticipantFolder(box, folder string) error {
	rel, err := layout.BoxDataLeafRelative(box, folder)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(filepath.Join(s.Disk, rel))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(entries) != 0 && folder == MemberDataFolder {
		return fmt.Errorf("box %s has files in its private chat folder; run yoloctl chat ensure --space %s to settle any pending withdrawal before reuse", box, s.Space)
	}
	if len(entries) != 0 {
		return fmt.Errorf("box %s has files in %s that appeared during preparation; review the folder before retrying", box, folder)
	}
	return nil
}

// PrepareParticipantFolders operates only on an allocation or a proved absent
// box. Existing runtimes use ReadParticipantFolders before membership effects.
func (s Store) PrepareParticipantFolders(box Box, activeMember, declaredChat bool) (ParticipantFolders, error) {
	return s.prepareParticipantFolders(box, activeMember, declaredChat, false)
}

// PrepareParticipantAllocation repairs the mode of the exact claimed client
// folder once the allocation's lifecycle guard permits preparing its binds.
func (s Store) PrepareParticipantAllocation(box Box, activeMember, declaredChat bool) (ParticipantFolders, error) {
	return s.prepareParticipantFolders(box, activeMember, declaredChat, true)
}

func (s Store) prepareParticipantFolders(box Box, activeMember, declaredChat, repairMode bool) (ParticipantFolders, error) {
	if err := s.checkParticipantFolders(box, activeMember, declaredChat, repairMode); err != nil {
		return ParticipantFolders{}, err
	}
	claim, err := s.readParticipantLayout(box)
	if err == nil && !claim.Preparing {
		folders, err := s.verifyParticipantFolders(box.Name, claim.ParticipantFolders)
		if repairMode && errors.Is(err, boxdata.ErrLeafMode) {
			if err := s.boxData().RepairLeafMode(box.Name, ClientDataFolder, folders.Client); err != nil {
				return ParticipantFolders{}, err
			}
			return s.ReadParticipantFolders(box)
		}
		return folders, err
	}
	if errors.Is(err, os.ErrNotExist) {
		claim = participantLayout{Disk: s.DiskID, Box: box.ID, Preparing: true}
		for i, folder := range []string{MemberDataFolder, ClientDataFolder} {
			inode, err := s.boxData().LeafIdentity(box.Name, folder)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return ParticipantFolders{}, err
			}
			target := [2]*uint64{&claim.Member, &claim.Client}[i]
			*target = inode
		}
		if err := s.writeParticipantLayout(box.Name, claim); err != nil {
			return ParticipantFolders{}, err
		}
	} else if err != nil {
		return ParticipantFolders{}, err
	}
	if err := s.boxData().Ensure(box.Name, []string{MemberDataFolder, ClientDataFolder}); err != nil {
		return ParticipantFolders{}, err
	}
	return s.recordParticipantFolders(box)
}

// RemoveParticipantFoldersClaim is called after authoritative box retirement
// and before removal of its data directories, including --keep-manifest.
func (s Store) RemoveParticipantFoldersClaim(box string) error {
	rel, err := layout.ChatBoxLayoutRelative(box)
	if err != nil {
		return err
	}
	parent := filepath.Dir(rel)
	if err := safepath.VerifyPrivateDirectory(s.Disk, parent, os.Geteuid(), os.Getegid()); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	root, err := os.OpenRoot(filepath.Join(s.Disk, parent))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := root.Remove(filepath.Base(rel)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	return dir.Sync()
}

func (s Store) recordParticipantFolders(box Box) (ParticipantFolders, error) {
	folders, err := s.participantFolderIdentities(box.Name)
	if err != nil {
		return ParticipantFolders{}, err
	}
	return folders, s.writeParticipantLayout(box.Name, participantLayout{Disk: s.DiskID, Box: box.ID, ParticipantFolders: folders})
}

func (s Store) writeParticipantLayout(box string, claim participantLayout) error {
	rel, err := layout.ChatBoxLayoutRelative(box)
	if err != nil {
		return err
	}
	if err := safepath.PrivateDirectory(s.Disk, filepath.Dir(rel), os.Geteuid(), os.Getegid()); err != nil {
		return err
	}
	raw, err := json.Marshal(claim)
	if err != nil {
		return err
	}
	return s.put(rel, raw, os.Geteuid(), os.Getegid())
}
