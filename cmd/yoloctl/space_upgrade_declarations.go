package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/capabilities"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/manifestio"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

type upgradeSourceVersion struct {
	Channel            string          `json:"channel"`
	ConfigRoot         string          `json:"config_root"`
	CacheRoot          string          `json:"cache_root"`
	Yoloctl            string          `json:"yoloctl"`
	OpenShellSandbox   string          `json:"openshell_sandbox"`
	Limactl            string          `json:"limactl,omitempty"`
	Bundle             string          `json:"bundle"`
	ControllerProtocol int             `json:"controller_protocol"`
	YoloTeam           json.RawMessage `json:"yolo_team"`
}

func previousBuildNeedsTeam(raw []byte, bundle string) (bool, error) {
	var version upgradeSourceVersion
	if err := json.Unmarshal(raw, &version); err != nil {
		return false, err
	}
	if version.Bundle != bundle || version.Channel == "" || version.Yoloctl == "" || version.ConfigRoot == "" || version.CacheRoot == "" || version.OpenShellSandbox == "" || version.ControllerProtocol <= 0 {
		return false, errors.New("incomplete version response or bundle mismatch")
	}
	switch string(version.YoloTeam) {
	case "":
		return true, nil
	case "true":
		return false, nil
	default:
		return false, errors.New("invalid yolo_team capability")
	}
}

var readInstalledUpgradeVersion = func(ctx context.Context, boot *spaceconfig.Bootstrap, notice io.Writer) ([]byte, error) {
	cmd := vmhost.ShellCommand(ctx, boot.Name, "sudo", session.VMBinaryPath, "version", "--json")
	var raw boundedBuffer
	raw.Limit = controller.MaxDocument
	cmd.Stdout = &raw
	stderr, flush := infraStderr(notice, "version")
	defer flush()
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return raw.Bytes(), nil
}

// observeSource follows the old selected companion only until this upgrade
// has selected its own target. An inspector's build is never evidence.
func (r *retainedChatReader) observeSource(ctx context.Context, boot *spaceconfig.Bootstrap, invoking string, notice io.Writer) error {
	if r.upgradeTarget != nil {
		if sameUpgradeVMSelection(r.upgradeTarget, boot) {
			return nil
		}
		return fmt.Errorf("the selected VM or controller changed. Run yoloctl space upgrade %s again", boot.Name)
	}
	if r.upgradeSource != nil {
		return validateUpgradeVMSelection(r.upgradeSource, boot)
	}
	add := false
	var version upgradeSourceVersion
	if boot.Bundle != invoking {
		raw, err := readInstalledUpgradeVersion(ctx, boot, notice)
		if err == nil {
			add, err = previousBuildNeedsTeam(raw, boot.Bundle)
		}
		if err == nil {
			err = json.Unmarshal(raw, &version)
		}
		if err != nil {
			return fmt.Errorf("Could not verify the previous build of %[1]s (%[2]v). Run yoloctl space upgrade %[1]s again with the selected guest available.", boot.Name, err) //nolint:staticcheck // shown to the person as written
		}
	}
	source := *boot
	r.upgradeSource, r.upgradeAddTeam = &source, add
	r.upgradeVersion, r.upgradeRelease = version.Yoloctl, version.Channel == "release"
	return nil
}

// bindUpgradeSelection is called under the host lifecycle lock after this
// invocation's deployment has successfully selected its target.
func bindUpgradeSelection(ctx context.Context, boot *spaceconfig.Bootstrap) error {
	reader, _ := ctx.Value(retainedChatInventoryKey{}).(*retainedChatReader)
	if reader == nil {
		return nil
	}
	if source := reader.upgradeSource; source != nil && (source.Name != boot.Name || source.DiskID != boot.DiskID || source.DiskUUID != boot.DiskUUID) {
		return errors.New("space disk changed since upgrade source verification")
	}
	target := *boot
	reader.upgradeTarget = &target
	return nil
}

func upgradeTeamDecision(ctx context.Context, boot *spaceconfig.Bootstrap) (bool, error) {
	reader, _ := ctx.Value(retainedChatInventoryKey{}).(*retainedChatReader)
	if reader == nil || reader.upgradeSource == nil {
		return false, nil
	}
	if reader.upgradeTarget == nil || !sameUpgradeVMSelection(reader.upgradeTarget, boot) {
		return false, fmt.Errorf("the selected VM or controller changed. Run yoloctl space upgrade %s again", boot.Name)
	}
	return reader.upgradeSource != nil && reader.upgradeAddTeam, nil
}

// checkUpgradeCatalogs reads every custom feature, capability and agent on the
// host before the upgrade changes anything. It stops at the first file that this
// build can't use. The agents come last: the build that the space still runs
// can't read one that is already corrected, and it can be needed until then to
// change the references of the others.
func checkUpgradeCatalogs(space string) error {
	if _, err := loadUpgradeFeatures(space); err != nil {
		return err
	}
	_, err := capabilities.LoadUser()
	var file *capabilities.UserFileError
	if errors.As(err, &file) {
		return upgradeFileRepair(space, "capability", file.Path, file.BuiltIn, file.Cause)
	}
	if err != nil {
		return err
	}
	names, err := agentprofile.Names()
	if err != nil {
		return err
	}
	for _, name := range names {
		if agentprofile.IsBuiltin(name) {
			continue // an old copy of a built-in agent is not used
		}
		path, err := layout.AgentPath(name)
		if err != nil {
			return err
		}
		if _, err := agentprofile.Lookup(name); err != nil {
			reason := strings.TrimPrefix(strings.TrimPrefix(err.Error(), "parse "), path+": ")
			return upgradeFileRepair(space, "agent", path, "", errors.New(reason))
		}
	}
	return nil
}

// loadUpgradeFeatures reads every custom feature. The host calls it before the
// upgrade changes anything, and the selected worker reads its own copy again.
func loadUpgradeFeatures(space string) (map[string]features.Feature, error) {
	user, err := features.LoadUserFeatures()
	var file *features.UserFileError
	if errors.As(err, &file) {
		return nil, upgradeFileRepair(space, "feature", file.Path, file.BuiltIn, file.Cause)
	}
	return user, err
}

// upgradeFileRepair says what to change in a custom file, the kind of which is
// feature, capability or agent. Only features are read again inside the VM.
func upgradeFileRepair(space, kind, path, builtIn string, cause error) error {
	if native := spaceenv.Current(); native != nil {
		path = filepath.Join(native.HostConfigRoot, "features", filepath.Base(path))
	}
	if builtIn != "" {
		name := "update its name field and"
		if kind == "capability" { // the field can be missing there
			name = "set its name field and update"
		}
		return fmt.Errorf("%[1]s conflicts with the built-in %[2]s. Copy the custom %[4]s under a free name, %[5]s all its references with the matching builds, then move %[1]s out of the catalog and run yoloctl space upgrade %[3]s again.", path, builtIn, space, kind, name) //nolint:staticcheck // shown to the person as written
	}
	reason := strings.Join(strings.Fields(cause.Error()), " ")
	return fmt.Errorf("Could not read the custom %s file %s (%s). Correct it, then run yoloctl space upgrade %s again.", kind, path, reason, space) //nolint:staticcheck // shown to the person as written
}

// readUpgradeInventory uses the current typed view only for observation
// during upgrade. It cannot authorize a new membership or a replacement.
func readUpgradeInventory(ctx context.Context, space string) ([]boxstate.Box, error) {
	user, err := loadUpgradeFeatures(space)
	if err != nil {
		return nil, err
	}
	resolver := newBoxStateResolver()
	resolver.LoadDeclaration = func(space, name string) (*agentbox.Config, error) {
		cfg, err := agentbox.LoadUpgradeView(space, name, user)
		if err == nil {
			return cfg, nil
		}
		var identity *agentbox.UpgradeIdentityFailure
		if errors.As(err, &identity) {
			return nil, err
		}
		if native := spaceenv.Current(); native != nil {
			invoking, identityErr := controller.ExecutableIdentity()
			if identityErr != nil {
				return nil, identityErr
			}
			if invoking == native.Bundle {
				return nil, fmt.Errorf("box %s declaration could not be read (%v). Run yoloctl box edit %s --space %s to supply a valid current declaration, then repeat upgrade", name, err, name, space)
			}
		}
		return nil, fmt.Errorf("box %s declaration could not be read (%v). Restore its original supported declaration and matching data from a known-good backup of this space before running yoloctl space upgrade %s", name, err, space)
	}
	return resolver.ResolveSpace(ctx, space, boxstate.RuntimeInventory)
}

func chatUpgradeInventoryFromBoxes(space string, boxes []boxstate.Box, room *managedchat.Room) (managedchat.Inventory, error) {
	byName := map[string]boxstate.Box{}
	for _, box := range boxes {
		if box.Declaration == boxstate.DeclarationInvalid {
			return managedchat.Inventory{}, fmt.Errorf("box %s: %s", box.Name, box.ConfigError)
		}
		byName[box.Name] = box
	}
	if room != nil {
		for _, member := range room.Members {
			if member.Revoked {
				continue
			}
			box := byName[member.Name]
			if box.Config == nil || box.Config.ID != member.BoxID {
				return managedchat.Inventory{}, upgradeMemberIdentityRepair(space, member.Name)
			}
		}
	}
	return chatInventory(boxes)
}

func upgradeMemberIdentityRepair(space, name string) error {
	path, _ := layout.BoxPath(space, name)
	return agentbox.UpgradeIdentityRepair(space, name, path, errors.New("declaration does not match its active membership"))
}

func requireUpgradeMemberFeature(cfg *agentbox.Config, member string) error {
	enabled, err := agentbox.DeclaresChat(cfg)
	if err == nil && enabled {
		return nil
	}
	if err == nil {
		err = errors.New("the declaration no longer selects the chat feature")
	}
	return fmt.Errorf("box %s membership %s cannot be verified (%v). Restore its original chat-capable declaration and retry yoloctl space upgrade %s", cfg.Name, member, err, cfg.Space)
}

type selectedUpgradeStateKey struct{}
type selectedUpgradeState struct {
	kept             map[string]upgradedDeclaration
	previewed        map[string]string
	participantStops map[string]upgradeStopRow
	keptStops        map[string]upgradeStopRow
	keptStopsRead    bool
	keptStopErr      error
	warned           bool
	replacementCount int
}

func (s *selectedUpgradeState) warnStops() {
	if s.warned {
		return
	}
	s.warned = true
	cliWarn(logging.Host, "%s", upgradeStopWarning)
}

func (s *selectedUpgradeState) recordParticipants(plan chatDataUpgradePlan) {
	if s.previewed != nil {
		return
	}
	s.previewed = map[string]string{}
	s.participantStops = map[string]upgradeStopRow{}
	for _, target := range plan.Targets {
		s.previewed[target.Box] = target.BoxID
		if target.Run.ID != "" && !target.Retired {
			s.replacementCount++
		}
	}
	for _, target := range plan.stopTargets {
		remedy := "needs recreation, run yoloctl space upgrade again to move its legacy chat projection"
		if kept, ok := s.kept[target.Name]; ok && kept.ID == target.ID {
			remedy = kept.Kept
		}
		s.participantStops[target.Name] = upgradeStopRow{target: target, remedy: remedy}
	}
}

func keptUpgradeDeclaration(kept map[string]upgradedDeclaration, box boxstate.Box) bool {
	row, ok := kept[box.Name]
	return ok && box.Config != nil && row.ID == box.Config.ID
}

const upgradeReviewInventoryMethod = "box.upgrade.inventory"

type upgradeReviewInventoryReply struct {
	Boxes          []controllerBoxView
	KeptStops      []upgradeFinalStopTarget
	KeptStopErrors map[string]string
}

func readUpgradeReviewInventory(ctx context.Context, boot *spaceconfig.Bootstrap, notice io.Writer, selected *selectedUpgradeState) ([]boxstate.Box, error) {
	var names []string
	if !selected.keptStopsRead {
		for name := range selected.kept {
			if _, participant := selected.previewed[name]; !participant {
				names = append(names, name)
			}
		}
		slices.Sort(names)
	}
	var reply upgradeReviewInventoryReply
	if err := controllerJSON(ctx, boot, upgradeReviewInventoryMethod, names, nil, &reply, notice); err != nil {
		return nil, err
	}
	if !selected.keptStopsRead {
		selected.keptStopsRead = true
		selected.keptStops = map[string]upgradeStopRow{}
		// Record failed reads once, independently of any later stop or halt.
		// A failed read supplies no target.
		for _, name := range names {
			if problem, ok := reply.KeptStopErrors[name]; ok {
				selected.keptStopErr = errors.Join(selected.keptStopErr, fmt.Errorf("box %s final upgrade stop: %s", name, problem))
			}
		}
		for _, target := range reply.KeptStops {
			if kept, ok := selected.kept[target.Name]; ok && target.ID == kept.ID {
				selected.keptStops[target.Name] = upgradeStopRow{target: target, remedy: kept.Kept}
			}
		}
	}
	boxes := make([]boxstate.Box, 0, len(reply.Boxes))
	for _, entry := range reply.Boxes {
		entry.State.Config, entry.State.Container = entry.Config, entry.Container
		boxes = append(boxes, entry.State)
	}
	return boxes, nil
}

func runUpgradeReviewInventory(ctx context.Context, req controller.Request, out io.Writer) error {
	if !currentControllerPrincipal(ctx).Admin() || len(req.Flags) != 0 || len(req.Payload) != 0 || req.View || req.Terminal || req.Session != nil {
		return errors.New("upgrade inventory requires the host space upgrade")
	}
	resolver := newBoxStateResolver()
	listContainers := resolver.ListContainers
	if listContainers == nil {
		listContainers = boxstate.NewResolver().ListContainers
	}
	listed := false
	resolver.ListContainers = func(ctx context.Context, space string) ([]container.Container, error) {
		containers, err := listContainers(ctx, space)
		listed = err == nil
		return containers, err
	}
	boxes, err := resolver.ResolveSpaceSummary(ctx, req.Space)
	if err != nil {
		return err
	}
	var reply upgradeReviewInventoryReply
	for _, name := range req.Args {
		if err := validateAgentboxName(name); err != nil {
			return err
		}
	}
	for _, box := range boxes {
		cfg := box.Config
		// An invalid raw declaration may still identify the kept row. Only
		// its identity is exposed by this host-only view, never for drift.
		if cfg == nil && box.Declaration == boxstate.DeclarationInvalid {
			path, err := layout.BoxPath(req.Space, box.Name)
			if err != nil {
				return err
			}
			if raw, err := manifestio.Read(path); err == nil {
				if id, err := agentbox.ReadUpgradeIdentity(raw, req.Space, box.Name); err == nil {
					cfg = &agentbox.Config{Name: id.Name, Space: id.Space, ID: id.ID, Agent: id.Agent}
				}
			}
		}
		box.ModelNotice = storedModelNotice(box.Config)
		reply.Boxes = append(reply.Boxes, controllerBoxView{State: box, Config: cfg, Container: box.Container})
		if slices.Contains(req.Args, box.Name) {
			box.Config = cfg
			// The summary retains an invalid declaration's unknown runtime
			// even when a successful list found no matching container. That
			// absence settles only the kept declaration's final-stop check.
			if listed && box.Declaration == boxstate.DeclarationInvalid && box.Runtime == boxstate.RuntimeUnknown && box.Container == nil {
				box.Runtime = boxstate.RuntimeMissing
			}
			target, err := keptIndependentStopTarget(ctx, box)
			switch {
			case haltSpaceUpgrade(err) || ctx.Err() != nil:
				return fmt.Errorf("box %s final upgrade stop: %w", box.Name, errors.Join(err, ctx.Err()))
			case err != nil:
				if reply.KeptStopErrors == nil {
					reply.KeptStopErrors = make(map[string]string)
				}
				reply.KeptStopErrors[box.Name] = err.Error()
			case target != nil:
				reply.KeptStops = append(reply.KeptStops, *target)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(reply)
}
