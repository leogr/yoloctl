package chatui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Channel management (S5): the Channels dialog's Add, Archived, Manage,
// Team and box actions. Each action is one CLI command the person could type
// (the host turns a ManageStep into its argv), bound to the snapshot the
// dialog showed by that command's expect flags. The view holds no channel,
// roster or template logic of its own: after every step it reads the facts
// again and works out what is still missing, so a setup that stopped half
// way is resumed by the same action.

// ManageSnapshot is what the dialogs show: the room's channels (active and
// archived) and the space's boxes as the controller reports them now.
type ManageSnapshot struct {
	Room, Disk string
	LiveAccess bool
	Readers    map[string]string // active identity ID to display name
	// Generation is the desired catalog generation; Applied is the one the
	// verified server holds (0: no proof, or a lifecycle change pending).
	Generation, Applied int
	Channels            []ManagedChannel
	Boxes               []ManagedBox
	// Pending is an archive, restore or purge whose recovery is due (S2's
	// pending_lifecycle); nil once settled.
	Pending *ManagedPending
}

// ManagedPending is an unfinished channel lifecycle change.
type ManagedPending struct {
	Action, ChannelID, Name string
}

// ManagedChannel is one channel of the room.
type ManagedChannel struct {
	ID, Name, AIRCID string
	Access           *ManagedAccess
	Archived         bool
	Protected        bool     // #space: never archived or purged
	Members          []string // member IDs with access
	Operators        []string // member IDs that are channel operators
}

type ManagedAccess struct {
	Mode, Unavailable string
	Grants, Pending   map[string]bool
	Joined            map[string]uint64
}

// ManagedBox is one declared box of the space and its room enrollment.
type ManagedBox struct {
	Name, ID string // declaration name and ID
	// Account is its room account, to tell whether it joined a channel.
	Account string
	// Member is its room member ID ("" when not enrolled); MemberBox is the
	// declaration ID that membership names.
	Member, MemberBox string
	SpaceOperator     bool // holds yolo.space.operator
	// Container: it has a container. RecreatePending: its enrollment is
	// saved but its container's mounted credentials need a recreate.
	Container, Running, RecreatePending bool
	ChatEnrollReady                     bool
	ChatEnrollRemedy                    string
	ChatReason                          string
	// Privileged: starting it launches a privileged box (root in the VM).
	Privileged bool
}

// Manage step kinds: each is one CLI command.
const (
	ManageCreateChannel = "create-channel" // chat channel create
	ManageArchive       = "archive"        // chat channel archive
	ManageRestore       = "restore"        // chat channel restore
	ManagePurge         = "purge"          // chat channel purge --yes
	ManageEnroll        = "enroll"         // chat enroll BOX
	ManageAdd           = "add"            // chat channel add BOX CHANNEL
	ManageRemove        = "remove"         // chat channel remove BOX CHANNEL
	ManageOpen          = "open"
	ManageClose         = "close"
	ManageStart         = "start"   // box start BOX
	ManageDestroy       = "destroy" // box destroy BOX
	// ManageCreateBox declares a box from a template, no container:
	// box create BOX --template T --account A --manifest-only --expect-preview D
	ManageCreateBox = "create-box"
)

// ManageStep is one command the person confirmed, with what the dialog
// showed: the host refuses it when the facts moved since.
type ManageStep struct {
	Kind               string
	Channel, ChannelID string
	AccessChannelID    string
	Box, BoxID         string
	Privileged         bool // start: the dialog named the privileged launch
	MemberID, Disk     string
	LiveAccess         bool
	MemberIdentities   []ManageMemberIdentity
	Members            []string // box names: create and restore
	Coordinator        string   // box name, create and restore; "" for none
	Room               string
	Generation         int
	// create-box: the reviewed inputs and the preview's digest
	Template, Account, Preview string
	AutomaticEnrollment        bool
	// Run is the dialog's own token for the action that issued the step;
	// the host returns the step unchanged, so a late reply is matched to
	// its action and never to a later one.
	Run int
}

type ManageMemberIdentity struct {
	MemberID, BoxID string
}

// TemplateRequest asks the host to resolve a new box from a template. Form
// and Channel identify the form that asked, so a reply reaches only it.
type TemplateRequest struct {
	Box, Template, Account string
	Channel                string
	Form                   int
}

// TemplatePreview is the resolved box as the host previewed it.
type TemplatePreview struct {
	Digest              string
	ChatEligible        bool
	AutomaticEnrollment bool
	Lines               []PreviewLine // in display order
}

// PreviewLine is one resolved setting and where it comes from (template,
// a change for this box, a default).
type PreviewLine struct{ Label, Value, Origin string }

// TemplatePreviewMsg answers a Preview.
type TemplatePreviewMsg struct {
	Request TemplateRequest
	Preview *TemplatePreview
	Err     error
}

// TemplatesMsg answers a Templates read: qualified names.
type TemplatesMsg struct {
	Templates []string
	Err       error
}

// Manage step outcomes.
const (
	ManageDone          = "done"
	ManageServerRefused = "server-refused"
	ManageRefused       = "refused"
	ManagePartial       = "partial"
	ManageUncertain     = "uncertain" // the next action requires a fresh read
)

// ManageResultMsg answers a Manage step.
type ManageResultMsg struct {
	Step             ManageStep
	State            string
	Err              error
	CreatedBoxID     string
	CreatedMemberID  string
	Outcome          []string
	RefreshAttempted bool
	RefreshError     error
	// Snapshot is the facts read again after the step (nil: unreadable).
	Snapshot *ManageSnapshot
}

// ManageSnapshotMsg answers a ManageRead.
type ManageSnapshotMsg struct {
	Snapshot *ManageSnapshot
	Err      error
}

// ManageOptions are the host's hooks; nil Read offers no management.
type ManageOptions struct {
	Read func() tea.Cmd
	Run  func(ManageStep) tea.Cmd
	// Templates and Preview offer Create box from template; nil offers
	// none.
	Templates func() tea.Cmd
	Preview   func(TemplateRequest) tea.Cmd
	// Roles reads each box's role in a channel (S4's box role show); nil
	// shows no roles.
	Roles func(RolesRequest) tea.Cmd
}

// RolesRequest asks for the roles of a Team visit's boxes. Visit numbers
// the visit, so a late answer for an earlier one is left out.
type RolesRequest struct {
	Channel string
	Boxes   []string
	Visit   int
}

// RolesMsg answers Roles: per box, its words ("" when it has none).
type RolesMsg struct {
	Request RolesRequest
	Roles   map[string]string
	Err     error
}

func (s *ManageSnapshot) channel(name string) *ManagedChannel {
	for i := range s.Channels {
		if strings.EqualFold(s.Channels[i].Name, name) {
			return &s.Channels[i]
		}
	}
	return nil
}

func (s *ManageSnapshot) box(name string) *ManagedBox {
	for i := range s.Boxes {
		if s.Boxes[i].Name == name {
			return &s.Boxes[i]
		}
	}
	return nil
}

// memberOf is the box whose enrollment is member, or nil.
func (s *ManageSnapshot) memberOf(member string) *ManagedBox {
	for i := range s.Boxes {
		if s.Boxes[i].Member != "" && s.Boxes[i].Member == member {
			return &s.Boxes[i]
		}
	}
	return nil
}

// Coordinator reports whether member coordinates channel c: a channel
// operator that also holds the space operator capability (leogr #6). half
// names the missing half when only one holds ("" otherwise).
func (s *ManageSnapshot) Coordinator(c *ManagedChannel, member string) (ok bool, half string) {
	op := slices.Contains(c.Operators, member)
	b := s.memberOf(member)
	space := b != nil && b.SpaceOperator
	switch {
	case op && space:
		return true, ""
	case op:
		return false, "channel operator without the space operator capability"
	case space && slices.Contains(c.Members, member):
		return false, "space operator, not a channel operator"
	}
	return false, ""
}

// addState is where adding box to channel stands, from the facts alone.
type addState int

const (
	addMissing   addState = iota // no such declared box
	addEnroll                    // declared, not enrolled
	addMismatch                  // its membership names another declaration
	addRecreate                  // enrolled; its container needs a recreate for the credentials
	addAdd                       // enrolled, not in the channel
	addUnapplied                 // in the channel; the server has not proven the ACL
	addDone                      // in the channel, applied
	addNoChannel                 // the channel is not active
)

// addProgress is where adding box to channel stands. A recreate that is
// pending does not block the add (membership is saved); it is shown apart
// and never chosen for the person.
func (s *ManageSnapshot) addProgress(box, channel string) addState {
	b := s.box(box)
	c := s.channel(channel)
	switch {
	case b == nil:
		return addMissing
	case c == nil || c.Archived:
		return addNoChannel
	case b.Member == "" && s.LiveAccess && !b.ChatEnrollReady:
		return addMismatch
	case b.Member == "":
		return addEnroll
	case b.MemberBox != b.ID:
		return addMismatch
	case c.Access != nil && c.Access.Unavailable != "":
		return addUnapplied
	case s.LiveAccess && c.Access != nil && c.Access.Joined[b.Member] == 0:
		return addAdd
	case !s.LiveAccess && !slices.Contains(c.Members, b.Member):
		return addAdd
	case s.Applied == 0 || s.Applied != s.Generation:
		return addUnapplied
	}
	return addDone
}

// nextAddStep is the one command still missing to put box in channel, or
// false when nothing is to run (done, waiting for the server, or refused
// by the facts; addProgress says which).
func (s *ManageSnapshot) nextAddStep(box, channel string) (ManageStep, bool) {
	b, c := s.box(box), s.channel(channel)
	switch s.addProgress(box, channel) {
	case addEnroll:
		step := ManageStep{Kind: ManageEnroll, Box: b.Name, BoxID: b.ID, Room: s.Room, Generation: s.Generation}
		if s.LiveAccess {
			step.Channel, step.ChannelID = c.Name, c.ID
			step = s.bindAccess(step)
		}
		return step, true
	case addAdd:
		return s.bindAccess(ManageStep{Kind: ManageAdd, Box: b.Name, BoxID: b.ID, Channel: c.Name, ChannelID: c.ID, Room: s.Room, Generation: s.Generation}), true
	}
	return ManageStep{}, false
}

// otherCoordinator reports whether c keeps a coordinator other than member.
func (s *ManageSnapshot) otherCoordinator(c *ManagedChannel, member string) bool {
	for _, id := range c.Members {
		if id != member {
			if ok, _ := s.Coordinator(c, id); ok {
				return true
			}
		}
	}
	return false
}

// bindAccess captures the reviewed lifecycle and the exact enrolled identities
// alongside the labels used to display the command in Manage.
func (s *ManageSnapshot) bindAccess(step ManageStep) ManageStep {
	if !s.LiveAccess {
		return step
	}
	switch step.Kind {
	case ManageCreateChannel, ManageArchive, ManageRestore, ManagePurge, ManageAdd, ManageRemove, ManageOpen, ManageClose, ManageEnroll, ManageCreateBox:
	default:
		return step
	}
	step.Disk, step.LiveAccess = s.Disk, true
	if c := s.channel(step.Channel); c != nil {
		step.AccessChannelID = c.AIRCID
	}
	if b := s.box(step.Box); b != nil {
		step.MemberID = b.Member
	}
	for _, name := range step.Members {
		if b := s.box(name); b != nil {
			step.MemberIdentities = append(step.MemberIdentities, ManageMemberIdentity{b.Member, b.MemberBox})
		}
	}
	return step
}
