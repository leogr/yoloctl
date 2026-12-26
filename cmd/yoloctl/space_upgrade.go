package main

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/spf13/cobra"
)

func newSpaceUpgradeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "upgrade [SPACE]",
		Short: "Update a space to this build and review box changes",
		Long: `Selects this yoloctl build for the space and restarts eligible sessions from the previous build. Asks before replacing containers. Replacement discards files stored only in the container. Stopped boxes stay stopped. Answer yes for the named box. When several need replacement, the first question offers all for the listed boxes.

At the end of the upgrade, any box that needs recreation and was not recreated will stop. Its conversations stay. Its running sessions and port forwards stop, and its tmpfs contents are lost.

On Firecracker and Lima, upgrade moves an existing managed chat box to the VM
service before reviewing boxes. It keeps the room's identity, credentials and
data. A room backup is saved on the native disk before the backend changes.
A portable export restores the room as a service in a new space.

Upgrade checks the retained space with its selected controller and can start
it for the check. If chat needs the new VM and you decline, the space keeps its
current build. Upgrade checks whether Firecracker uses this build's default VM
image or Lima uses this build's container stack and chat provisioning pins.
When a new VM is needed, it shows why and asks before running space recreate
(with --update-vm-image on Firecracker). It inspects chat data before
replacement. Box review continues after replacement.

An older chat participant's member identity and room history survive the
one-time data mount upgrade. The command separately asks before retiring the
listed containers or moving their native chat folders. The first replacement
loses tools and files stored only in the container, including local AIRC joins,
cursors and pending deliveries. Resolve pending deliveries before consenting.`,
		Args: cobra.MaximumNArgs(1),
		RunE: hostControllerLifecycle("upgrade"),
	}
}

type spaceUpgradeAction string

const (
	upgradeKeep     spaceUpgradeAction = ""
	upgradeManual   spaceUpgradeAction = "manual action"
	upgradeRestart  spaceUpgradeAction = "restart"
	upgradeRecreate spaceUpgradeAction = "recreate"
)

type spaceUpgradeRow struct {
	box       boxstate.Box
	drift     boxDriftView
	action    spaceUpgradeAction
	reason    string
	command   string
	confirm   bool
	migration bool
	finalStop bool
	kind      sessionKind
	restore   bool
	// damage is the program_set_damaged sentence when the row would show or
	// run a box recreate: the row names the space recreation instead.
	damage string
}

type spaceUpgradeDecision struct {
	row    spaceUpgradeRow
	action spaceUpgradeAction
}

type spaceUpgradeConsent int

const (
	upgradeUnanswered spaceUpgradeConsent = iota
	upgradeDeclined
	upgradeAccepted
	upgradeAcceptedAll
)

type spaceUpgradeOps struct {
	sessionRestartOffer
	chatHandled      map[string]string
	chatNotStarted   []chatAgentNotStarted
	room             func(context.Context) (managedchat.Status, error)
	recreate         func(context.Context, spaceUpgradeRow) error
	stop             func(context.Context, upgradeFinalStopTarget) (upgradeFinalStopResult, error)
	kept             map[string]upgradedDeclaration
	participantStops map[string]upgradeStopRow
	selected         *selectedUpgradeState
	// vm is the space VM recreation decided before the controller update.
	vm spaceUpgradeVMResult
}

func finishRepairedSpaceUpgrade(cmd *cobra.Command, space string) error {
	boot, err := checkControllerSpace(cmd.Context(), space)
	if err != nil {
		return err
	}
	if err := checkCommandVMCompatibility(cmd.Context(), boot); err != nil {
		return err
	}
	return finishSpaceUpgrade(cmd, boot, spaceUpgradeVMResult{})
}

func finishSpaceUpgrade(cmd *cobra.Command, boot *spaceconfig.Bootstrap, vm spaceUpgradeVMResult) error {
	ctx := cmd.Context()
	addTeam, err := upgradeTeamDecision(ctx, boot)
	if err != nil {
		return err
	}
	var declarations declarationUpgradeResult
	declarationErr := controllerJSON(ctx, boot, upgradeDeclarationsMethod, nil, map[string][]string{addTeamUpgradeFlag: {fmt.Sprint(addTeam)}}, &declarations, cmd.ErrOrStderr())
	selected := &selectedUpgradeState{kept: declarations.kept()}
	cmd.SetContext(context.WithValue(ctx, selectedUpgradeStateKey{}, selected))
	defer cmd.SetContext(ctx)
	offer := hostSessionRestartOffer(cmd, boot)
	offer.drift = func(ctx context.Context, names []string) ([]boxDriftView, error) {
		var view []boxDriftView
		err := controllerJSON(ctx, boot, boxDriftMethod, names, map[string][]string{upgradeDriftFlag: {"true"}}, &view, cmd.ErrOrStderr())
		return view, err
	}
	if len(selected.kept) > 0 {
		offer.inventory = func(ctx context.Context) ([]boxstate.Box, error) {
			return readUpgradeReviewInventory(ctx, boot, cmd.ErrOrStderr(), selected)
		}
	}
	ops := spaceUpgradeOps{
		sessionRestartOffer: offer, kept: selected.kept, selected: selected,
		room: func(ctx context.Context) (managedchat.Status, error) {
			var status managedchat.Status
			err := controllerJSON(ctx, boot, "chat.status", nil, nil, &status, cmd.ErrOrStderr())
			return status, err
		},
		recreate: func(ctx context.Context, row spaceUpgradeRow) error {
			req, err := upgradeRecreateRequest(boot.Name, row)
			if err != nil {
				return err
			}
			signals := make(chan int, 4)
			stopSignals := forwardCommandSignals(ctx, signals)
			defer stopSignals()
			err = callHostController(ctx, boot, req, controller.ClientIO{Out: cmd.OutOrStdout(), Err: cmd.ErrOrStderr(), Signals: signals})
			return spaceUpgradeConnectionError(ctx, boot, err, false)
		},
		stop: func(ctx context.Context, target upgradeFinalStopTarget) (upgradeFinalStopResult, error) {
			return upgradeStopForHost(ctx, boot, target, cmd.ErrOrStderr())
		},
		vm: vm,
	}
	stopAfterFailure := func(cause error) error {
		if haltSpaceUpgrade(cause) || cmd.Context().Err() != nil {
			return cause
		}
		ops.chatHandled = selected.previewed
		rows, err := readSpaceUpgradePlan(cmd.Context(), boot.Name, ops)
		cause = errors.Join(cause, selected.keptStopErr)
		if haltSpaceUpgrade(err) || cmd.Context().Err() != nil {
			return errors.Join(cause, err, cmd.Context().Err(), declarations.failure())
		}
		pending := ordinaryUpgradeStopRows(rows)
		for name, row := range selected.keptStops {
			if _, participant := selected.previewed[name]; !participant {
				pending[name] = row
			}
		}
		for name, row := range selected.participantStops {
			pending[name] = row
		}
		if len(pending) > 0 {
			selected.warnStops()
		}
		count, stopErr := finishUpgradeStops(cmd.Context(), ops, pending)
		if count > 0 {
			cliNotice(logging.Host, "%s stopped at the end of upgrade.", boxCount(count))
		}
		return errors.Join(cause, err, stopErr, declarations.failure())
	}
	if declarationErr != nil {
		return stopAfterFailure(fmt.Errorf("controller selected, but declaration upgrade failed: %w", declarationErr))
	}
	var migrated chatUpgradeResult
	if err := controllerJSON(cmd.Context(), boot, chatMigrateMethod, nil, nil, &migrated, cmd.ErrOrStderr()); err != nil {
		return stopAfterFailure(fmt.Errorf("controller selected, but managed chat migration failed: %w", err))
	}
	if migrated.ServiceMoved {
		cliNotice(logging.Host, "Space %s chat now runs as a VM service. The pre-migration room backup was retained.", boot.Name)
	} else if migrated.Reservation {
		cliNotice(logging.Host, "Space %s chat room now uses the VM service.", boot.Name)
	}
	if migrated.Access != nil {
		if !migrated.Access.validFor(boot.DiskID) {
			return stopAfterFailure(errors.New("chat upgrade reported an invalid room generation transition"))
		}
		cliNotice(logging.Host, "Chat access upgraded. Existing channel grants were kept. Use Invite to bring an absent box into a channel.")
		cmd.SetContext(context.WithValue(cmd.Context(), chatAccessUpgradeKey{}, *migrated.Access))
	}
	chatHandled, notStarted, err := applySpaceChatDataUpgrade(cmd, boot)
	if err != nil {
		if errors.Is(err, errChatDataUpgradeDeclined) {
			cliNotice(logging.Host, "Chat data migration declined. Run yoloctl space upgrade %s when ready.", boot.Name)
			err := stopAfterFailure(nil)
			if err == nil && selected.replacementCount > 0 {
				cliNotice(logging.Host, "Space upgraded. 0 box actions completed. Replacements declined for %s.", boxCount(selected.replacementCount))
			}
			return err
		}
		return stopAfterFailure(err)
	}
	for name := range chatHandled {
		delete(selected.participantStops, name)
	}
	ops.chatHandled = selected.previewed
	if ops.chatHandled == nil {
		ops.chatHandled = chatHandled
	}
	ops.chatNotStarted = notStarted
	ops.participantStops = selected.participantStops
	cliNotice(logging.Host, "Checking which boxes in %s need action.", boot.Name)
	cliLog(slog.LevelDebug, logging.Host, "Selected controller build %s for space %s", boot.Bundle, boot.Name)
	err = runSpaceUpgrade(cmd.Context(), boot.Name, ops)
	warnHostDisk(cmd.Context(), boot)
	return err
}

func readSpaceUpgradePlan(ctx context.Context, space string, ops spaceUpgradeOps) ([]spaceUpgradeRow, error) {
	boxes, err := ops.inventory(ctx)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(boxes))
	seen := make(map[string]bool, len(boxes))
	for _, b := range boxes {
		if seen[b.Name] || validateAgentboxName(b.Name) != nil {
			return nil, errors.New("box inventory contains an invalid or duplicate name")
		}
		seen[b.Name] = true
		if _, handled := ops.chatHandled[b.Name]; handled || keptUpgradeDeclaration(ops.kept, b) {
			continue
		}
		if b.Declaration == boxstate.DeclarationDeclared {
			names = append(names, b.Name)
		}
	}
	room, roomErr := ops.room(ctx)
	if haltSpaceUpgrade(roomErr) || ctx.Err() != nil {
		return nil, errors.Join(ctx.Err(), roomErr)
	}
	drift := make(map[string]boxDriftView, len(names))
	for batch := range slices.Chunk(names, maxDriftBoxes) {
		views, err := readUpgradeDrift(ctx, ops.drift, batch)
		if err != nil {
			return nil, err
		}
		for _, d := range views {
			drift[d.Name] = d
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	rows := make([]spaceUpgradeRow, 0, len(boxes))
	for _, b := range boxes {
		// A completed move owns this name for the invocation, even if a
		// different declaration has since taken the name.
		if _, handled := ops.chatHandled[b.Name]; handled || keptUpgradeDeclaration(ops.kept, b) {
			continue
		}
		rows = append(rows, classifySpaceUpgradeBox(space, b, drift[b.Name], room, roomErr))
	}
	slices.SortFunc(rows, func(a, b spaceUpgradeRow) int {
		return strings.Compare(a.box.Name, b.box.Name)
	})
	return rows, nil
}

func readUpgradeDrift(ctx context.Context, read func(context.Context, []string) ([]boxDriftView, error), names []string) ([]boxDriftView, error) {
	view, err := read(ctx, names)
	if haltSpaceUpgrade(err) {
		return nil, err
	}
	if err == nil && len(view) == len(names) {
		for i, d := range view {
			if d.Name != names[i] {
				err = errors.New("unmatched box drift reply")
				break
			}
		}
		if err == nil {
			return view, nil
		}
	}
	if err == nil {
		err = errors.New("incomplete box drift reply")
	}
	result := make([]boxDriftView, len(names))
	for i, name := range names {
		result[i] = boxDriftView{Name: name, Error: err.Error()}
	}
	return result, nil
}

// classifySpaceUpgradeBox uses the verified allocation evidence before considering a session restart.
func classifySpaceUpgradeBox(space string, b boxstate.Box, d boxDriftView, status managedchat.Status, roomErr error) spaceUpgradeRow {
	r := spaceUpgradeRow{box: b, drift: d}
	inspect := "yoloctl box inspect " + b.Name + " --space " + space
	unavailable := func(reason string) spaceUpgradeRow {
		r.action, r.reason, r.command = upgradeManual, reason, inspect
		return r
	}
	if b.Declaration != boxstate.DeclarationDeclared || b.Config == nil {
		return unavailable(boxStateReasonField(b))
	}
	if status.Room != nil && status.Room.Server.Name == b.Name && status.Room.Server.ID == b.Config.ID {
		// The room's reserved server name is never reviewed as an ordinary
		// box: the chat move retires its old server box.
		r.action = upgradeManual
		if status.Room.Backend.IsService() {
			r.reason, r.command = "the chat service reserves this name", fmt.Sprintf("yoloctl box destroy %s --space %s", b.Name, space)
		} else {
			r.reason, r.command = "the chat room's old server box", "yoloctl space upgrade "+space
		}
		return r
	}
	blocked := blocksModelLaunch(b.Config, b.ModelNotice)
	if b.Runtime == boxstate.RuntimeMissing && d.Drift == boxstate.DriftNeedsCreate {
		if blocked {
			return r
		}
		r.reason = fmt.Sprintf("no existing container; start explicitly with yoloctl box start %s --space %s if wanted", b.Name, space)
		return r
	}
	if d.Error != "" {
		return unavailable("drift evidence unavailable: " + d.Error)
	}
	if b.Runtime != boxstate.RuntimeRunning && b.Runtime != boxstate.RuntimeStopped || d.Upgrade == nil ||
		d.Upgrade.Running != (b.Runtime == boxstate.RuntimeRunning) || b.Container == nil ||
		b.Container.ID == "" || !strings.HasPrefix(d.Upgrade.Run.ID, b.Container.ID) {
		return unavailable("container identity or runtime state unavailable")
	}
	if d.Drift != boxstate.DriftInSync && d.Drift != boxstate.DriftNeedsRestart &&
		d.Drift != boxstate.DriftLiveOnly && d.Drift != boxstate.DriftNeedsRecreate {
		return unavailable("drift evidence unavailable: " + d.DriftError)
	}

	r.migration = isUpgradeRecreationMigration(d)
	needsRecreate := upgradeNeedsRecreation(d)
	if needsRecreate {
		hash, err := upgradeManifestHash(b.Config)
		if err != nil || hash != d.Upgrade.ManifestHash {
			r = unavailable("box declaration changed during upgrade planning")
			r.command = "yoloctl space upgrade " + space
			return r
		}
		r.finalStop = b.Runtime == boxstate.RuntimeRunning && d.Upgrade.Run.ID != "" && d.Upgrade.Run.StartedAt != "" && d.Upgrade.Run.PID >= 2
	}
	if damage := boxstate.ProgramSetDamageMessage(d.Reasons); needsRecreate && damage != "" {
		r.action, r.damage, r.command = upgradeManual, damage, "yoloctl space recreate "+space
		return r
	}
	running := b.Runtime == boxstate.RuntimeRunning
	if !running && !r.migration {
		switch d.Drift {
		case boxstate.DriftNeedsRecreate:
			r.reason = "recreation deferred until you want to use this box again"
			r.command = upgradeRecreateCommand(space, b.Name)
		case boxstate.DriftNeedsRestart, boxstate.DriftLiveOnly:
			if blocked {
				return r
			}
			r.reason = "saved changes apply on next start"
			r.command = fmt.Sprintf("yoloctl box start %s --space %s", b.Name, space)
		default:
			r.reason = "no box change needed"
		}
		return r
	}
	workload := len(b.Config.SessionCommand) > 0
	if workload {
		// The reserved server name was set aside above. With the room
		// known, an agentless workload is ordinary, whatever its argv.
		if roomErr != nil {
			return unavailable("managed workload identity unavailable")
		}
		r.kind, r.restore = workloadSession, running && b.Session.State == boxstate.SessionRunning
	}
	stale := b.Session.State == boxstate.SessionRunning && b.Session.Build == boxstate.SessionBuildOther
	stale = stale && b.Session.Holder != ""
	switch {
	case needsRecreate:
		r.action, r.confirm = upgradeRecreate, true
		const replacementRequired = "existing container requires explicit replacement"
		driftReason := upgradeDriftReason(d, boxstate.ReasonDriftNeedsRecreate)
		if r.migration {
			r.reason = cmp.Or(upgradeDriftReason(d, boxstate.ReasonHelperRecreate), replacementRequired)
			if driftReason != "" && driftReason != r.reason {
				r.reason = strings.TrimSuffix(r.reason, ".") + ". " + driftReason
			}
		} else {
			r.reason = cmp.Or(driftReason, replacementRequired)
		}
		r.command = upgradeRecreateCommand(space, b.Name)
	case stale:
		if blocked {
			return r
		}
		r.action, r.reason = upgradeRestart, "session uses the previous build"
		r.command = sessionRestartCommand(space, b.Name)
	case b.Session.State == boxstate.SessionRunning && b.Session.Build != boxstate.SessionBuildCurrent:
		return unavailable("could not identify the running session")
	case d.Drift == boxstate.DriftNeedsRestart:
		if blocked {
			return r
		}
		r.action, r.confirm = upgradeRestart, true
		r.reason = upgradeDriftReason(d, boxstate.ReasonDriftNeedsRestart)
		r.command = sessionRestartCommand(space, b.Name)
	case d.Drift == boxstate.DriftLiveOnly:
		r.action, r.reason = upgradeManual, "port forwards differ"
		r.command = "yoloctl box reconcile " + b.Name + " --space " + space
	default:
		r.reason = "no box change needed"
	}
	return r
}

func upgradeDriftReason(d boxDriftView, codes ...boxstate.ReasonCode) string {
	for _, r := range d.Reasons {
		if r.Message != "" && slices.Contains(codes, r.Code) {
			return r.Message
		}
	}
	return ""
}

func upgradeRecreateCommand(space, name string) string {
	return fmt.Sprintf("yoloctl box recreate %s --space %s --no-attach", name, space)
}

func runSpaceUpgrade(ctx context.Context, space string, ops spaceUpgradeOps) (result error) {
	rows, err := readSpaceUpgradePlan(ctx, space, ops)
	if ops.selected != nil && ops.selected.keptStopErr != nil {
		defer func() { result = errors.Join(result, ops.selected.keptStopErr) }()
	}
	if err != nil {
		return withAgentsNotStarted(fmt.Errorf("controller updated, but box planning failed: %w", err), ops.chatNotStarted)
	}
	pending := ordinaryUpgradeStopRows(rows)
	if ops.selected != nil {
		for name, row := range ops.selected.keptStops {
			if _, participant := ops.selected.previewed[name]; !participant {
				pending[name] = row
			}
		}
	}
	for name, row := range ops.participantStops {
		pending[name] = row
	}
	if len(pending) > 0 {
		if ops.selected != nil {
			ops.selected.warnStops()
		} else {
			cliWarn(logging.Host, "%s", upgradeStopWarning)
		}
	}
	for _, r := range rows {
		reportSpaceUpgradeRow(r)
	}

	var declined, outstanding []string
	declinedReplacements := 0
	var declinedReplacementRows []spaceUpgradeRow
	completed := 0
	outstandingByBox := map[string]int{}
	addOutstanding := func(name, line string) {
		if index, exists := outstandingByBox[name]; exists {
			outstanding[index] += "\n" + line
			return
		}
		outstandingByBox[name] = len(outstanding)
		outstanding = append(outstanding, line)
	}
	for _, box := range ops.chatNotStarted {
		addOutstanding(box.Box, box.outstanding())
	}
	defer func() {
		if len(ops.vm.declined) != 0 {
			cliLogLines(prettylog.LevelWarn, logging.Host, "Space VM left as you chose", ops.vm.declined)
		}
		if len(ops.vm.outstanding) != 0 {
			cliLogLines(prettylog.LevelWarn, logging.Host, "Outstanding space action", ops.vm.outstanding)
		}
		if len(declined) != 0 {
			cliLogLines(prettylog.LevelWarn, logging.Host, "Boxes left as you chose", declined)
		}
		if len(outstanding) != 0 {
			level := prettylog.LevelWarn
			if len(ops.chatNotStarted) != 0 {
				level = slog.LevelError // nothing else names these failures
			}
			cliLogLines(level, logging.Host, "Outstanding box actions", outstanding)
		}
	}()
	defer func() {
		if !haltSpaceUpgrade(result) && ctx.Err() == nil {
			stopped, stopErr := finishUpgradeStops(ctx, ops, pending)
			if stopped > 0 {
				cliNotice(logging.Host, "%s stopped at the end of upgrade.", boxCount(stopped))
			}
			result = errors.Join(result, stopErr)
		}
		if len(ops.kept) == 1 {
			result = errors.Join(result, errors.New("1 declaration was kept; correct the reported settings and repeat upgrade"))
		} else if len(ops.kept) > 1 {
			result = errors.Join(result, fmt.Errorf("%d declarations were kept; correct the reported settings and repeat upgrade", len(ops.kept)))
		}
		if result != nil && declinedReplacements != 0 {
			cliNotice(logging.Host, "Replacements declined for %s.", boxCount(declinedReplacements))
			for _, row := range declinedReplacementRows {
				cliNotice(logging.Host, "%s", row.outstanding("replacement declined"))
			}
		}
		if result == nil {
			switch {
			case declinedReplacements != 0:
				cliNotice(logging.Host, "Space upgraded. %s. Replacements declined for %s.", completedBoxActions(completed), boxCount(declinedReplacements))
			case len(ops.vm.declined) != 0:
				cliNotice(logging.Host, "Space upgraded. %s. The VM recreate was left as you chose.", completedBoxActions(completed))
			default:
				cliNotice(logging.Host, "Controller updated and %s.", completedBoxActions(completed))
			}
		}
	}()
	approved := make([]spaceUpgradeDecision, 0, len(rows))
	input := bufio.NewReader(ops.in)
	var replacements []spaceUpgradeRow
	if ops.interactive {
		for _, r := range rows {
			if r.confirm && r.action == upgradeRecreate {
				replacements = append(replacements, r)
			}
		}
	}
	approveAll := false
	for _, r := range rows {
		action := r.action
		switch {
		case action == upgradeKeep:
			continue
		case action == upgradeManual:
			addOutstanding(r.box.Name, r.outstanding(r.reason))
			continue
		case r.confirm:
			consent, reason := upgradeUnanswered, "needs terminal consent"
			switch {
			case action == upgradeRecreate && approveAll:
				consent = upgradeAccepted
			case ops.interactive:
				var offer []spaceUpgradeRow
				if action == upgradeRecreate && len(replacements) > 1 {
					offer, replacements = replacements, nil
				}
				var err error
				consent, err = confirmSpaceUpgrade(ctx, input, ops.errw, space, r, offer)
				if err != nil {
					return fmt.Errorf("Controller updated. Could not read the answer. %w", err) //nolint:staticcheck // shown to the person as written
				}
				if consent == upgradeAcceptedAll {
					approveAll, consent = true, upgradeAccepted
				}
				reason = "no yes or no answer received"
			}
			if consent != upgradeAccepted {
				switch {
				case consent == upgradeDeclined && r.action == upgradeRecreate:
					declinedReplacements++
					declinedReplacementRows = append(declinedReplacementRows, r)
				case consent == upgradeDeclined:
					declined = append(declined, r.outstanding("declined"))
				default:
					addOutstanding(r.box.Name, r.outstanding(reason))
				}
				continue
			}
		}
		approved = append(approved, spaceUpgradeDecision{r, action})
	}

	for i, decision := range approved {
		r, action := decision.row, decision.action
		err := ctx.Err()
		if err == nil {
			err = recheckSpaceUpgradeRow(ctx, space, ops, r)
		}
		if err != nil {
			if haltSpaceUpgrade(err) || ctx.Err() != nil {
				return spaceUpgradeFailure(approved[i:], err, completed)
			}
			// The box changed, left or could not be read after the plan was
			// shown: a new upgrade plans from what is there now.
			r.command = "yoloctl space upgrade " + space
			addOutstanding(r.box.Name, r.outstanding(err.Error()))
			continue
		}
		if action == upgradeRestart {
			holder := ""
			if r.box.Session.Build == boxstate.SessionBuildOther {
				holder = r.box.Session.Holder
			}
			err = ops.restart(ctx, r.box.Name, holder, r.restore && r.kind == workloadSession)
		} else {
			err = ops.recreate(ctx, r)
		}
		if err != nil {
			if reason := agentSessionFailureReason(ctx, err); r.kind == agentSession && reason != "" {
				addOutstanding(r.box.Name, chatAgentNotStarted{Box: r.box.Name, Reason: reason}.outstanding())
				continue
			}
			var exit *controller.ExitError
			if errors.As(err, &exit) && exit.State == "" && exit.Remedy == controller.FolderRemedy && ctx.Err() == nil {
				addOutstanding(r.box.Name, exit.Outcome) // the other boxes don't wait for this one's folder
				continue
			}
			legacyRefused := action == upgradeRestart && errors.As(err, &exit) && exit.State == "" && exit.Remedy == remedyLegacyRecreate && ctx.Err() == nil
			if !haltSpaceUpgrade(err) && ctx.Err() == nil {
				reportSpaceUpgradeRecovery(space, r, legacyRefused)
			}
			if legacyRefused {
				r.command = upgradeRecreateCommand(space, r.box.Name)
				addOutstanding(r.box.Name, r.outstanding("pre-native runtime stopped, separate recreation consent required"))
				continue
			}
			return spaceUpgradeFailure(approved[i:], err, completed)
		}
		completed++
		if action == upgradeRecreate {
			delete(pending, r.box.Name)
		}
	}
	if len(outstanding) != 0 || len(ops.vm.outstanding) != 0 {
		return asUserError(fmt.Errorf("controller updated; %s, %d outstanding", completedBoxActions(completed), len(outstanding)+len(ops.vm.outstanding)))
	}

	return nil
}

func (r spaceUpgradeRow) outstanding(reason string) string {
	if reason == "" {
		return fmt.Sprintf("%s: %s", r.box.Name, r.command)
	}
	return fmt.Sprintf("%s (%s): %s", r.box.Name, reason, r.command)
}

func reportSpaceUpgradeRecovery(space string, row spaceUpgradeRow, recreateFirst bool) {
	if !row.restore || row.kind == agentSession {
		return
	}
	session := staleSession{name: row.box.Name, kind: row.kind}
	recovery := []string{session.recovery(space)}
	if recreateFirst {
		recovery = append([]string{upgradeRecreateCommand(space, row.box.Name)}, recovery...)
	}
	cliLogLines(prettylog.LevelWarn, logging.Host, "The managed workload of box "+row.box.Name+" may be down. Recover it with the following commands.", recovery)
}

func reportSpaceUpgradeRow(r spaceUpgradeRow) {
	action := string(r.action)
	if action == "" {
		action = "leave unchanged"
	}
	details := spaceUpgradeEffects(r)
	if r.damage != "" {
		details = append(details, r.damage)
	}
	if r.action == upgradeKeep && r.command != "" {
		details = append(details, r.command)
	}
	summary := fmt.Sprintf("Box %s (%s): %s.", r.box.Name, r.box.Runtime, action)
	if r.reason != "" {
		summary += " " + r.reason
	}
	cliLogLines(prettylog.LevelNotice, logging.Host, summary, details)
}

const recreationEffects = "Recreation ends any current session and replaces the container. Container-only files are lost. Workdir, account state and separate cache are kept."

func spaceUpgradeEffects(r spaceUpgradeRow) []string {
	var details []string
	switch r.action {
	case upgradeRecreate:
		details = append(details, recreationEffects)
	case upgradeRestart:
		details = append(details, "Restart ends the current session.")
	}
	return append(details, spaceUpgradeSpecificEffects(r)...)
}

func spaceUpgradeSpecificEffects(r spaceUpgradeRow) []string {
	var details []string
	if r.kind == agentSession && r.drift.Upgrade != nil && r.drift.Upgrade.Running &&
		(r.action == upgradeRestart || r.action == upgradeRecreate) {
		if blocksModelLaunch(r.box.Config, r.box.ModelNotice) {
			details = append(details, "The replacement box will stay stopped until you start it after correcting the model.")
		} else if note := conversationNote(r.box); note != "" {
			details = append(details, "The box will try to start its agent session without attaching.", fmt.Sprintf("Box %s: %s", r.box.Name, note))
		}
	}
	if r.drift.Upgrade != nil && (r.action == upgradeRestart || r.action == upgradeRecreate) {
		desired := agentbox.RuntimeModeConfined
		if r.box.Config.Privileged {
			desired = agentbox.RuntimeModePrivileged
		}
		if desired == agentbox.RuntimeModePrivileged || r.drift.Upgrade.Mode == agentbox.RuntimeModePrivileged {
			details = append(details, fmt.Sprintf("Current mode %s, saved mode %s. A privileged launch runs as space-VM root.", r.drift.Upgrade.Mode, desired))
		}
	}
	if r.action == upgradeRecreate && r.drift.Upgrade != nil {
		for _, move := range r.drift.Upgrade.ChatFolders {
			if move.Inode != 0 {
				details = append(details, fmt.Sprintf("Keep the existing contents of %s in %s.", move.Folder, move.Saved))
			}
		}
	}
	return details
}

func confirmSpaceUpgrade(ctx context.Context, input *bufio.Reader, out io.Writer, space string, r spaceUpgradeRow, offer []spaceUpgradeRow) (spaceUpgradeConsent, error) {
	if err := ctx.Err(); err != nil {
		return upgradeUnanswered, err
	}
	resume := suspendCLISteps()
	defer resume()
	// The reason and effects are part of the consent review. Keep them
	// visible at every log level and keep output errors on the prompt path.
	format, color := prettylog.DecideColor(out, logging.CurrentSettings().Color, os.Getenv, logging.IsTerminal)
	review := prettylog.New(out, logging.Presentation(prettylog.Options{
		Format: format, Color: color, Verbosity: prettylog.Normal,
	}))
	log := review.Slog()
	notice := func(line string) {
		log.LogAttrs(ctx, prettylog.LevelNotice, line, prettylog.Actor(logging.Host))
	}
	answers := "y/N"
	if len(offer) > 1 {
		answers = "y/N/all"
		notice("Boxes to recreate in " + space)
		var privileged []string
		for _, row := range offer {
			notice(fmt.Sprintf("  %s — %s", row.box.Name, row.reason))
			for _, line := range spaceUpgradeSpecificEffects(row) {
				notice("    " + line)
			}
			if row.box.Config.Privileged {
				privileged = append(privileged, row.box.Name)
			}
		}
		notice(recreationEffects)
		instruction := fmt.Sprintf("Type all to recreate all %d listed boxes", len(offer))
		if len(privileged) > 0 {
			instruction += ". Privileged launches: " + strings.Join(privileged, ", ")
		}
		notice(instruction + ".")
	} else {
		if reason := upgradeDriftReason(r.drift, boxstate.ReasonHelperRecreate); reason != "" {
			notice(reason)
		}
		for _, line := range spaceUpgradeEffects(r) {
			notice(line)
		}
	}
	if err := review.Close(); err != nil {
		return upgradeUnanswered, err
	}
	question := fmt.Sprintf("%s box %s?", r.action, r.box.Name)
	if r.action == upgradeRecreate && r.migration {
		question = fmt.Sprintf("Recreate %s to migrate it? Otherwise it might not work.", r.box.Name)
	}
	if _, err := fmt.Fprintf(out, "%s [%s]: ", question, answers); err != nil {
		return upgradeUnanswered, err
	}
	if err := ctx.Err(); err != nil {
		return upgradeUnanswered, err
	}
	line, err := awaitLine(ctx, func() (string, error) { return input.ReadString('\n') })
	if err != nil {
		if errors.Is(err, io.EOF) {
			return upgradeUnanswered, ctx.Err()
		}
		return upgradeUnanswered, err
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return upgradeAccepted, ctx.Err()
	case "", "n", "no":
		return upgradeDeclined, ctx.Err()
	case "all":
		if len(offer) > 1 {
			return upgradeAcceptedAll, ctx.Err()
		}
	}
	return upgradeUnanswered, ctx.Err()
}

func completedBoxActions(completed int) string {
	if completed == 1 {
		return "1 box action completed"
	}
	return fmt.Sprintf("%d box actions completed", completed)
}

func spaceUpgradeFailure(remaining []spaceUpgradeDecision, err error, completed int) error {
	names := make([]string, 0, len(remaining)-1)
	for _, r := range remaining[1:] {
		names = append(names, r.row.box.Name)
	}
	if len(names) > 0 {
		cliLogLines(prettylog.LevelWarn, logging.Host, "Box actions not attempted", names)
	}
	return fmt.Errorf("controller updated; %s before %s: %w", completedBoxActions(completed), remaining[0].row.box.Name, err)
}

func recheckSpaceUpgradeRow(ctx context.Context, space string, ops spaceUpgradeOps, planned spaceUpgradeRow) error {
	boxes, err := ops.inventory(ctx)
	if err != nil {
		return err
	}
	for _, b := range boxes {
		if b.Name != planned.box.Name {
			continue
		}
		room, roomErr := ops.room(ctx)
		if haltSpaceUpgrade(roomErr) || ctx.Err() != nil {
			return errors.Join(ctx.Err(), roomErr)
		}
		views, err := readUpgradeDrift(ctx, ops.drift, []string{b.Name})
		if err != nil {
			return err
		}
		d := views[0]
		fresh := classifySpaceUpgradeBox(space, b, d, room, roomErr)
		if fresh.action == planned.action && fresh.reason == planned.reason && fresh.confirm == planned.confirm &&
			fresh.kind == planned.kind && fresh.restore == planned.restore &&
			fresh.migration == planned.migration && d.LegacyRuntime == planned.drift.LegacyRuntime && d.Drift == planned.drift.Drift &&
			fresh.box.Session.Holder == planned.box.Session.Holder && fresh.box.Session.State == planned.box.Session.State &&
			fresh.box.Session.Build == planned.box.Session.Build && d.Upgrade != nil && *d.Upgrade == *planned.drift.Upgrade {
			return nil
		}
		return errors.New("box state or action changed since the plan")
	}
	return errors.New("box left the inventory")
}
