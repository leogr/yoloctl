package agentbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

const participantChatFeature = "yolo.chat.skill"

// ObserveChatLayout records the layout to verify against native storage.
func (c *Config) ObserveChatLayout(details *container.Details) {
	c.chatLayout = details.Labels[managedchat.LayoutLabel]
}

func (c *Config) FixedChatInstalled() bool { return c.chatLayout == managedchat.FixedLayout }

// DeclaresChat resolves the declaration before adding runtime-only features.
func DeclaresChat(c *Config) (bool, error) {
	names, err := EffectiveFeaturesStrict(c)
	return slices.Contains(names, participantChatFeature), err
}

func nativeChatProjectionStore(c *Config) managedchat.Store {
	native := spaceenv.Current()
	return managedchat.Store{Space: c.Space, Disk: native.DiskMount, DiskID: native.DiskID, UID: native.UID, GID: native.GID}
}

func refreshChatProjection(c *Config) error {
	c.chat = nil
	native := spaceenv.Current()
	if native == nil {
		return nil
	}
	if err := spaceenv.RequireSpace(c.Space); err != nil {
		return err
	}
	s := nativeChatProjectionStore(c)
	box := managedchat.Box{Name: c.Name, ID: c.ID}
	if c.chatLayout == managedchat.FixedLayout {
		p, err := s.ParticipantProjection(box, false)
		c.chat = p
		return err
	}
	if c.chatLayout != "" {
		return fmt.Errorf("box %s has an unsupported chat layout; run yoloctl space upgrade %s on the host", c.Name, c.Space)
	}
	p, err := s.Projection(box)
	if err != nil {
		return fmt.Errorf("managed chat projection: %w", err)
	}
	if p != nil && p.Server {
		room, err := s.ReadManifestSnapshot()
		if err != nil {
			return err
		}
		if err := checkChatMigration(s, room, true); err != nil {
			return err
		}
		if room.ID != p.RoomID || room.Backend.IsService() {
			return errors.New("the chat service reserves this server box name")
		}
		if err := ValidateChatServer(c, managedchat.Box{Name: c.Name, ID: p.BoxID}); err != nil {
			return err
		}
	}
	c.chat = p
	return nil
}

// ChatDataUpgradeConfig describes the replacement after a verified member
// projection moves to box data. This copy has no effect on files or bindings.
func ChatDataUpgradeConfig(c *Config) (*Config, error) {
	next := *c
	if err := refreshChatProjection(&next); err != nil {
		return nil, err
	}
	if next.chat == nil || next.chat.Server || next.chat.MemberID == "" {
		return nil, errors.New("chat upgrade requires its current member projection")
	}
	next.chat.MemberMount = managedchat.MemberDataMount
	next.chat.Fixed = true
	next.chat.DiskID = spaceenv.Current().DiskID
	next.chatLayout = managedchat.FixedLayout
	next.chat.Binds = slices.DeleteFunc(next.chat.Binds, func(bind managedchat.Bind) bool {
		return bind.Target == managedchat.IdentityMount
	})
	if err := ValidateDataMountDeclaration(&next); err != nil {
		return nil, err
	}
	return &next, nil
}

// ComposeChatDataUpgradePolicy compiles the replacement returned by
// ChatDataUpgradeConfig while the current member still uses its legacy bind.
func ComposeChatDataUpgradePolicy(c *Config) ([]byte, error) {
	if c.chat == nil || c.chat.Server || c.chat.MemberMount != managedchat.MemberDataMount {
		return nil, errors.New("chat upgrade policy requires the proposed member data projection")
	}
	return composePolicyWithChatProjection(c, true)
}

// SameDeclaration reports whether two configs declare the same box. The managed
// chat projection is runtime state that validation derives from the native
// room (VerifyChatRuntime refreshes it), so it is not compared here; callers
// verify bindings and identities against the runtime separately.
func SameDeclaration(a, b *Config) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, y := *a, *b
	x.chat, y.chat = nil, nil
	x.chatLayout, y.chatLayout = "", ""
	return reflect.DeepEqual(x, y)
}

// ValidateChatDeclaration runs before a native declaration save or lifecycle
// teardown, even when explicit recreation is authorized. It does no I/O on a
// host-only ordinary Save and never mints IDs or enables a dormant room.
func ValidateChatDeclaration(c *Config) error {
	if err := refreshChatProjection(c); err != nil {
		return err
	}
	if c.chat == nil || c.chat.Server || c.chat.MemberID == "" {
		return nil
	}
	return RequireChatMemberFeature(c, c.chat.MemberID)
}

// RequireChatMemberFeature validates the declaration for an already verified
// membership without selecting or checking the current projection.
func RequireChatMemberFeature(c *Config, member string) error {
	enabled, err := DeclaresChat(c)
	if err != nil {
		return err
	}
	if !enabled {
		return fmt.Errorf("box %s still uses its managed chat membership; run yoloctl chat revoke %s --space %s before removing yolo.chat.skill", c.Name, member, c.Space)
	}
	return nil
}

// ValidateChatAllocation is read-only and runs before saving a new
// declaration or retiring a container. A future endpoint is reserved only
// during actual creation under the native space guard.
func ValidateChatAllocation(ctx context.Context, c *Config) error {
	if !spaceenv.Native() {
		return nil
	}
	if err := spaceenv.RequireSpace(c.Space); err != nil {
		return err
	}
	enabled, err := DeclaresChat(c)
	if err != nil || !enabled {
		return err
	}
	store := nativeChatProjectionStore(c)
	owner, err := store.AllocationMember(managedchat.Box{Name: c.Name, ID: c.ID})
	if err != nil || owner.Server {
		return err
	}
	if owner.Legacy {
		return fmt.Errorf("box %s has a legacy chat projection; run yoloctl space upgrade %s on the host", c.Name, c.Space)
	}
	for _, mount := range c.Mounts {
		if chatTargetsOverlap(mount.Target, managedchat.EndpointMount) {
			return errors.New("ordinary mounts cannot overlap the managed chat endpoint")
		}
	}
	if approved, ok := ctx.Value(chatFolderPreservationKey{}).(chatFolderPreservation); ok && approved.moves != (managedchat.ParticipantFolderMoves{}) {
		if approved.disk != store.DiskID || approved.box != c.Name {
			return errors.New("chat folder preservation refers to a different box or disk")
		}
		return store.CheckParticipantFolderMoves(c.Name, approved.moves)
	}
	return store.CheckParticipantAllocation(managedchat.Box{Name: c.Name, ID: c.ID},
		owner.Member, owner.Member)
}

func ChatServerCommand() []string {
	return []string{"/bin/sh", "-c", "umask 077; exec /usr/local/bin/aircd serve --config " + managedchat.ServerConfigMount + "/server.toml"}
}

func usesChatServerImage(c *Config) (bool, error) {
	if !slices.Equal(c.SessionCommand, ChatServerCommand()) {
		return false, nil
	}
	if err := spaceenv.RequireSpace(c.Space); err != nil {
		return false, err
	}
	room, err := nativeChatProjectionStore(c).ReadManifestSnapshot()
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if room.Server.Name != c.Name || room.Backend.IsService() {
		return false, nil
	}
	if err := ValidateChatServer(c, room.Server); err != nil {
		return false, err
	}
	return true, nil
}

// ValidateChatServer also guards ordinary box create/recreate paths. The
// reserved declaration ID alone must never project human credentials/control
// into a declaration edited into an agent, operator or different workload.
func ValidateChatServer(c *Config, reserved managedchat.Box) error {
	if c == nil || c.Name != reserved.Name || c.ID != reserved.ID || c.Agent != "none" || c.Account != "none" || normalizeImage(c.Image) != normalizeImage(agentboximage.RefAgentbox) || c.Workdir != NewEphemeralWorkdir(reserved.Name) || c.UnconfinedNetwork || c.Privileged || c.OpenShellHelper != nil || len(c.Ports) != 0 || len(c.Mounts) != 0 || len(c.DataMounts) != 0 || len(c.Triggers) != 0 || len(c.Env) != 0 || len(c.Capabilities) != 0 || len(c.AgentExtraArgs) != 0 || c.AgentSession != nil || len(c.FeatureOptions) != 0 || len(c.FeatureLocks) != 0 || !slices.Equal(c.Features, []string{"yolo.chat.skill"}) || !slices.Equal(c.SessionCommand, ChatServerCommand()) {
		return errors.New("managed chat server declaration no longer matches its confined reserved workload; inspect it before recovery")
	}
	return c.Validate()
}

// PrepareChatRuntime is shared by container create and existing-container start.
// It only prepares stable directory binds; it never removes socket inodes.
func PrepareChatRuntime(c *Config, inspect func() (*container.Details, error)) error {
	if err := VerifyChatServerStart(c, inspect); err != nil {
		return err
	}
	if c.chat == nil {
		return nil
	}
	native := spaceenv.Current()
	if !c.chat.Server {
		return managedchat.PreparePublicEndpoint(spaceenv.RunRoot, c.chat.RoomID, native.UID, native.GID)
	}
	return managedchat.PrepareEndpoints(spaceenv.RunRoot, c.chat, native.UID, native.GID)
}

// VerifyChatServerStart checks the published reservation before a fresh server
// process can start, even when the holder alone is being replaced. An existing
// container also supplies its inspected reader for saved 8 MiB rooms.
func VerifyChatServerStart(c *Config, inspect func() (*container.Details, error)) error {
	if err := refreshChatProjection(c); err != nil {
		return err
	}
	if c.chat == nil || !c.chat.Server {
		return nil
	}
	native := spaceenv.Current()
	store := managedchat.Store{Space: c.Space, Disk: native.DiskMount, DiskID: native.DiskID, UID: native.UID, GID: native.GID}
	r, err := store.Load()
	if err != nil {
		return err
	}
	if err := store.VerifyPublished(r); err != nil {
		return err
	}
	if r.ArtifactMaxBytes == 0 || inspect == nil {
		return nil
	}
	details, err := inspect()
	if err != nil {
		return fmt.Errorf("cannot verify the chat server's mounted reader; inspect the box and retry: %w", err)
	}
	if err := verifyChatRuntimeProjection(c, details); err != nil {
		return err
	}
	return RequireChatRelay8(c.Space, c.Name, details)
}

func chatMounts(p *managedchat.Projection) []Mount {
	if p == nil {
		return nil
	}
	result := make([]Mount, 0, len(p.Binds))
	for _, b := range p.Binds {
		result = append(result, Mount{Source: b.Source, Target: b.Target, ReadOnly: b.ReadOnly})
	}
	return result
}

func chatRole(p *managedchat.Projection) string {
	if p.Server {
		return "server"
	}
	return "member"
}

func addChatRunOptions(c *Config, opts *container.RunOptions) error {
	c.chatLayout = ""
	if err := VerifyChatServerStart(c, nil); err != nil {
		return err
	}
	p := c.chat
	var folders managedchat.ParticipantFolders
	enabled, err := DeclaresChat(c)
	if err != nil {
		return err
	}
	if spaceenv.Native() && enabled && (p == nil || !p.Server) {
		store := nativeChatProjectionStore(c)
		box := managedchat.Box{Name: c.Name, ID: c.ID}
		var err error
		p, err = store.ParticipantProjection(box, true)
		if err != nil {
			return err
		}
		folders, err = store.PrepareParticipantAllocation(box, p.MemberID != "", p.MemberID != "")
		if err != nil {
			return err
		}
		c.chat = p
		c.chatLayout = managedchat.FixedLayout
	}
	if p == nil || !p.Server && !enabled {
		return nil
	}
	for _, m := range opts.Mounts {
		for _, b := range p.Binds {
			if chatTargetsOverlap(m.Destination, b.Target) {
				return errors.New("ordinary mounts cannot overlap managed chat infrastructure")
			}
		}
	}
	native := spaceenv.Current()
	if p.Server {
		if err := managedchat.PrepareEndpoints(spaceenv.RunRoot, p, native.UID, native.GID); err != nil {
			return err
		}
	} else if err := managedchat.PreparePublicEndpoint(spaceenv.RunRoot, p.RoomID, native.UID, native.GID); err != nil {
		return err
	}
	for _, b := range p.Binds {
		opts.Mounts = append(opts.Mounts, container.Mount{Source: b.Source, Destination: b.Target, ReadOnly: b.ReadOnly, NonRecursive: p.Fixed})
	}
	opts.Labels[managedchat.RoomLabel] = p.RoomID
	opts.Labels[managedchat.BoxLabel] = p.BoxID
	if p.Fixed {
		opts.Labels[managedchat.LayoutLabel] = managedchat.FixedLayout
		opts.Labels[managedchat.DiskLabel] = p.DiskID
		opts.Labels[managedchat.MemberInodeLabel] = strconv.FormatUint(folders.Member, 10)
		opts.Labels[managedchat.ClientInodeLabel] = strconv.FormatUint(folders.Client, 10)
	} else {
		opts.Labels[managedchat.MemberLabel] = p.MemberID
		opts.Labels[managedchat.RoleLabel] = chatRole(p)
	}
	opts.Labels[managedchat.IncarnationLabel] = NewIdentity()
	return addChatEnvironment(c, opts, p)
}

// chatServerEnvironment points the managed server's temporary files at /tmp,
// which every box policy lets it write. Unset, SQLite falls back to
// /var/tmp, which older box policies do not grant, so a publication that
// needs a temporary file failed to store there.
// SQLITE_TMPDIR is set too because SQLite prefers it to TMPDIR.
var chatServerEnvironment = map[string]string{"TMPDIR": "/tmp", "SQLITE_TMPDIR": "/tmp"}

// Confined SSH children use env_clear. Supply non-secret discovery values,
// and the server's temporary directory, through the supervisor's existing
// child-environment channel, preserving the account injection map without
// exposing any value in diagnostics. The channel is read when the container
// is created, so only a recreation applies a change.
func addChatEnvironment(c *Config, opts *container.RunOptions, p *managedchat.Projection) error {
	identityPath := p.MemberMount
	if identityPath == "" {
		identityPath = managedchat.IdentityMount
	}
	if p.Server {
		identityPath = managedchat.HumanMount
	}
	account, _ := managedchat.AuthAccount(p.MemberID)
	env := map[string]string{}
	if opts.PrivateEnv != "" {
		raw, ok := strings.CutPrefix(opts.PrivateEnv, openshellUserEnvironment+"=")
		if !ok || json.Unmarshal([]byte(raw), &env) != nil || env == nil {
			return errors.New("invalid sandbox child environment")
		}
	}
	index := -1
	for i, raw := range opts.Env {
		if value, ok := strings.CutPrefix(raw, openshellUserEnvironment+"="); ok {
			if opts.PrivateEnv != "" || index >= 0 || json.Unmarshal([]byte(value), &env) != nil || env == nil {
				return errors.New("invalid or duplicate sandbox child environment")
			}
			index = i
		}
	}
	discovery := map[string]string{
		"YOLOCTL_CHAT_CONFIG":  identityPath + "/client.toml",
		"YOLOCTL_CHAT_ROOM":    p.RoomID,
		"YOLOCTL_CHAT_ACCOUNT": account,
		"AIRC_UPLOAD_BACKEND":  string(managedchat.ServerBackendVM),
		"AIRC_UPLOAD_SPACE":    c.Space,
	}
	if p.ServerBox != "" {
		discovery["AIRC_UPLOAD_BACKEND"] = "box"
		discovery["AIRC_UPLOAD_SERVER_BOX"] = p.ServerBox
	}
	for key, value := range discovery {
		if _, exists := c.Env[key]; exists {
			return fmt.Errorf("%s is reserved for managed chat enrollment", key)
		}
		if _, exists := env[key]; exists {
			return errors.New("account injection overlaps managed chat discovery")
		}
		if !p.Fixed || key == "YOLOCTL_CHAT_CONFIG" {
			env[key] = value
		}
	}
	if p.Server {
		for key, value := range chatServerEnvironment {
			if _, exists := c.Env[key]; exists {
				return fmt.Errorf("%s is reserved for the managed chat server", key)
			}
			if _, exists := env[key]; exists {
				return errors.New("sandbox child environment overlaps the managed chat server's temporary directory")
			}
			env[key] = value
		}
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	value := openshellUserEnvironment + "=" + string(raw)
	if opts.PrivateEnv != "" {
		opts.PrivateEnv = value
	} else if index < 0 {
		opts.Env = append(opts.Env, value)
	} else {
		opts.Env[index] = value
	}
	return nil
}

func chatBindingReason(c *Config, actual ActualState) string {
	want := chatMounts(c.chat)
	if reason := extraMountsRecreateReason(want, actual.ChatMounts); reason != "" {
		if c.FixedChatInstalled() {
			return chatMountChange(c)
		}
		return "managed chat bindings changed; explicit box recreate required"
	}
	p := c.chat
	if !c.FixedChatInstalled() && (actual.Labels[managedchat.DiskLabel] != "" ||
		actual.Labels[managedchat.MemberInodeLabel] != "" || actual.Labels[managedchat.ClientInodeLabel] != "") {
		return "managed chat layout evidence disagrees; inspect the box before starting it"
	}
	if p == nil {
		for _, label := range []string{managedchat.RoomLabel, managedchat.BoxLabel, managedchat.MemberLabel, managedchat.RoleLabel, managedchat.IncarnationLabel} {
			if actual.Labels[label] != "" {
				return "managed chat identity was revoked or changed; explicit box recreate required"
			}
		}
		return ""
	}
	if p.Fixed {
		if actual.Labels[managedchat.LayoutLabel] != managedchat.FixedLayout ||
			actual.Labels[managedchat.RoomLabel] != p.RoomID || actual.Labels[managedchat.DiskLabel] != p.DiskID ||
			actual.Labels[managedchat.BoxLabel] != p.BoxID || actual.Labels[managedchat.MemberLabel] != "" ||
			actual.Labels[managedchat.RoleLabel] != "" || layout.ValidateIdentity(actual.Labels[managedchat.IncarnationLabel]) != nil {
			return "managed chat runtime identity differs; explicit box recreate required"
		}
		return ""
	}
	if actual.Labels[managedchat.RoomLabel] != p.RoomID || actual.Labels[managedchat.BoxLabel] != p.BoxID || actual.Labels[managedchat.MemberLabel] != p.MemberID || actual.Labels[managedchat.RoleLabel] != chatRole(p) || layout.ValidateIdentity(actual.Labels[managedchat.IncarnationLabel]) != nil {
		return "managed chat runtime identity differs; explicit box recreate required"
	}
	return ""
}

func chatMountChange(c *Config) string {
	return fmt.Sprintf("Box %s has different chat mounts. Run yoloctl box recreate %s --space %s. Recreation removes files stored only in the container.", c.Name, c.Name, c.Space)
}

// chatServerRuntimeReason is the managed server's create-time deployment
// drift that Diff reports: its children's temporary directory, read from the
// inspected environment. It is no authority check, so runtime verification
// (and the connections it gates) keeps serving an older server until an
// explicit recreation. An uninspected environment is unverified, not healthy.
func chatServerRuntimeReason(c *Config, actual ActualState) string {
	if c.chat == nil || !c.chat.Server {
		return ""
	}
	return chatServerDeploymentReason(actual.Env)
}

// ChatServerDeploymentDrift is the same drift read from one inspection of
// the room's server container, for status: a reason to show, never an
// authority check. The caller has verified that details are the server's.
func ChatServerDeploymentDrift(details *container.Details) string {
	if details == nil {
		return chatServerDeploymentReason(nil)
	}
	return chatServerDeploymentReason(details.Env)
}

func chatServerDeploymentReason(env []string) string {
	if env == nil {
		return "managed chat server runtime environment was not inspected, so its temporary directory is unverified; inspect the server box again"
	}
	return chatServerEnvironmentReason(env)
}

// chatServerEnvironmentReason checks the server container's actual child
// environment: exactly one envelope, a JSON object of strings, with each
// chatServerEnvironment value. No value is ever part of the reason.
func chatServerEnvironmentReason(env []string) string {
	const recreate = "; explicit box recreate required"
	var raw []string
	for _, kv := range env {
		if value, ok := strings.CutPrefix(kv, openshellUserEnvironment+"="); ok {
			raw = append(raw, value)
		}
	}
	switch len(raw) {
	case 0:
		return "managed chat server runtime lacks its sandbox child environment" + recreate
	case 1:
	default:
		return "managed chat server runtime has more than one sandbox child environment" + recreate
	}
	var values map[string]*string
	if json.Unmarshal([]byte(raw[0]), &values) != nil || values == nil || slices.Contains(slices.Collect(maps.Values(values)), nil) {
		return "managed chat server runtime has an invalid sandbox child environment" + recreate
	}
	for _, key := range slices.Sorted(maps.Keys(chatServerEnvironment)) {
		if v := values[key]; v == nil || *v != chatServerEnvironment[key] {
			return "managed chat server runtime lacks its temporary directory (" + key + ")" + recreate
		}
	}
	return ""
}

// VerifyChatRuntime rejects name reuse, copied/stale labels and any missing,
// duplicate, writable or foreign bind. It does not prove server application.
func VerifyChatRuntime(c *Config, details *container.Details) error {
	return verifyObservedChatRuntime(c, details, false)
}

// VerifyChatDataUpgradeRuntime verifies legacy binds for the data move.
func VerifyChatDataUpgradeRuntime(c *Config, details *container.Details) error {
	return verifyObservedChatRuntime(c, details, true)
}

func verifyObservedChatRuntime(c *Config, details *container.Details, dataMove bool) error {
	if details == nil {
		return errors.New("managed chat requires authoritative container inspection")
	}
	c.ObserveChatLayout(details)
	if err := refreshChatProjection(c); err != nil {
		return err
	}
	if spaceenv.Native() && c.chatLayout == "" && (c.chat == nil || !c.chat.Server) &&
		(details.Labels[managedchat.DiskLabel] != "" || details.Labels[managedchat.MemberInodeLabel] != "" ||
			details.Labels[managedchat.ClientInodeLabel] != "") {
		return dataStorageError(c, errors.New("managed chat layout evidence disagrees"))
	}
	enabled, err := DeclaresChat(c)
	if err != nil {
		return err
	}
	if spaceenv.Native() && enabled && !dataMove && c.chatLayout == "" && (c.chat == nil || !c.chat.Server) {
		if c.chat != nil && c.chat.MemberMount == managedchat.IdentityMount {
			return fmt.Errorf("box %s has a legacy chat projection; run yoloctl space upgrade %s on the host", c.Name, c.Space)
		}
		return StartRecreateError(c, oldAllocationReason)
	}
	if c.chat != nil && c.chat.Fixed {
		store := nativeChatProjectionStore(c)
		folders, err := store.ReadParticipantFolders(managedchat.Box{Name: c.Name, ID: c.ID})
		if err != nil {
			return dataStorageError(c, err)
		}
		if details.Labels[managedchat.MemberInodeLabel] != strconv.FormatUint(folders.Member, 10) ||
			details.Labels[managedchat.ClientInodeLabel] != strconv.FormatUint(folders.Client, 10) {
			return dataStorageError(c, errors.New("container and native chat folder identities differ"))
		}
	}
	if err := verifyChatRuntimeProjection(c, details); err != nil {
		return err
	}
	if c.chat != nil && c.chat.MemberMount == managedchat.MemberDataMount {
		return verifyChatDataMountRuntime(c, details)
	}
	return nil
}

// ChatParticipantAccount describes the current native projection. Callers must
// still verify it against the exact running container before using the client.
func ChatParticipantAccount(c *Config) (string, error) {
	_, member := ChatParticipantIdentity(c)
	if member == "" {
		return "", nil
	}
	return managedchat.AuthAccount(member)
}

// ChatParticipantIdentity reads the participant selected by this launch's
// native projection. Server or absent projections have no participant.
func ChatParticipantIdentity(c *Config) (roomID, memberID string) {
	if c.chat == nil || c.chat.Server {
		return "", ""
	}
	return c.chat.RoomID, c.chat.MemberID
}

// ChatClientPaths uses the projection already proved by VerifyChatRuntime.
// The command and the image's airc launcher use the same membership store.
func ChatClientPaths(c *Config) (config, state string) {
	if c.chat == nil || !c.chat.Fixed || c.chat.MemberID == "" || c.chat.ClientStore == "" {
		return "", ""
	}
	return managedchat.MemberDataMount + "/" + managedchat.ClientConfigFile, c.chat.ClientStore
}

func verifyChatRuntimeProjection(c *Config, details *container.Details) error {
	a := ActualState{Labels: details.Labels}
	seen := map[string]bool{}
	for _, m := range details.Mounts {
		if c.chat != nil {
			for _, b := range c.chat.Binds {
				if m.Destination != b.Target && chatTargetsOverlap(m.Destination, b.Target) {
					return errors.New("runtime mount overlaps managed chat authority")
				}
			}
		}
		if !managedchat.IsProjectionTarget(m.Destination) {
			continue
		}
		if seen[m.Destination] {
			return errors.New("duplicate managed chat bind")
		}
		seen[m.Destination] = true
		a.ChatMounts = append(a.ChatMounts, Mount{Source: m.Source, Target: m.Destination, ReadOnly: m.ReadOnly})
	}
	if reason := chatBindingReason(c, a); reason != "" {
		return errors.New(reason)
	}
	if c.chat != nil && (details.ID == "" || details.Name != c.Name || details.Labels[LabelSpace] != c.Space || details.Labels[LabelAgentbox] != c.Name) {
		return errors.New("managed chat container scope differs from its declaration")
	}
	return nil
}

func chatTargetsOverlap(a, b string) bool {
	return a == b || strings.HasPrefix(b, strings.TrimSuffix(a, "/")+"/") || strings.HasPrefix(a, strings.TrimSuffix(b, "/")+"/")
}

type chatRecreateKey struct{}

// WithChatRecreate is used only by an explicit recreation request, not start,
// attach, set or a policy reconcile. A changed native bind loses container-home
// data, so permission must be established before session teardown.
func WithChatRecreate(ctx context.Context) context.Context {
	return context.WithValue(ctx, chatRecreateKey{}, true)
}
func ChatRecreateAllowed(ctx context.Context) bool {
	allowed, _ := ctx.Value(chatRecreateKey{}).(bool)
	return allowed
}

// ValidateChatMountTargets reserves the narrow infrastructure namespaces. Wider
// parent mounts are checked when a projection is actually being installed.
func ValidateChatMountTargets(c *Config) error {
	for _, m := range c.Mounts {
		if managedchat.IsProjectionTarget(m.Target) {
			return errors.New("mount overlaps managed chat infrastructure")
		}
	}
	return nil
}
