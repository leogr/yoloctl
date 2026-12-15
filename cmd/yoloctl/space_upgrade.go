package main

import (
	"bufio"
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
		Long: `Selects this yoloctl build for the space controller and restarts
eligible sessions from the previous build. Reviews the changes needed by the
space's running boxes and asks before replacing any container. Replacement
discards files stored only in that container. When multiple boxes need
replacement, the first recreation prompt offers "all" for the listed boxes.
A yes approves just the named box. Other decisions are separate.
Stopped boxes stay stopped, with
a follow-up command for known drift. Explicit declines are warnings. Actions
that could not be decided or completed return a nonzero exit.

An earlier-build OpenShell helper is a reason to offer recreation.

On supported Firecracker images, upgrade moves an existing managed chat room
from its chat box to the VM service before reviewing boxes. The room keeps
its identity, credentials and data. A room backup is saved on the native disk
before the backend changes. Keep a portable space export before upgrading if
you may need to restore the box-backed room into a separate space.

First, upgrade checks whether the space's VM matches this build: on
Firecracker, whether it uses this build's default VM image; on Lima, whether
its container stack and chat provisioning use this build's pins. Other Lima template changes are
not detectable and are reported as such. When the VM does not match, upgrade
shows why and asks before running space recreate (with --update-vm-image on
Firecracker). After consent, only the retained VM and its selected controller
start if the VM is stopped. Upgrade inspects chat data before replacement.
Declining chat migration leaves the old VM running. Box review continues
after replacement.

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
	box               boxstate.Box
	drift             boxDriftView
	action            spaceUpgradeAction
	reason            string
	command           string
	confirm           bool
	legacyStop        bool
	restartIfDeclined bool
	kind              sessionKind
	restore           bool
	room              string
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
	room     func(context.Context) (managedchat.Status, error)
	recreate func(context.Context, spaceUpgradeRow) error
	ensure   func(context.Context, string) error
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
	var migrated bool
	if err := controllerJSON(cmd.Context(), boot, chatMigrateMethod, nil, nil, &migrated, cmd.ErrOrStderr()); err != nil {
		return fmt.Errorf("controller selected, but managed chat migration failed: %w", err)
	}
	if migrated {
		cliNotice(logging.Host, "Space %s chat now runs as a VM service. The pre-migration room backup was retained.", boot.Name)
	}
	if err := applySpaceChatDataUpgrade(cmd, boot); err != nil {
		if errors.Is(err, errChatDataUpgradeDeclined) {
			cliNotice(logging.Host, "Chat data migration left as you chose; run space upgrade when ready.")
			return nil
		}
		return err
	}
	cliNotice(logging.Host, "Checking which boxes in %s need action.", boot.Name)
	cliLog(slog.LevelDebug, logging.Host, "Selected controller build %s for space %s", boot.Bundle, boot.Name)
	offer := hostSessionRestartOffer(cmd, boot)
	offer.drift = func(ctx context.Context, names []string) ([]boxDriftView, error) {
		var view []boxDriftView
		err := controllerJSON(ctx, boot, boxDriftMethod, names, map[string][]string{upgradeDriftFlag: {"true"}}, &view, cmd.ErrOrStderr())
		return view, err
	}
	ops := spaceUpgradeOps{
		sessionRestartOffer: offer,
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
		ensure: func(ctx context.Context, room string) error {
			err := ensureControllerChat(ctx, boot, cmd.ErrOrStderr(), room)
			return spaceUpgradeConnectionError(ctx, boot, err, false)
		},
		vm: vm,
	}
	err := runSpaceUpgrade(cmd.Context(), boot.Name, ops)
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
		rows = append(rows, classifySpaceUpgradeBox(space, b, drift[b.Name], room, roomErr))
	}
	slices.SortFunc(rows, func(a, b spaceUpgradeRow) int {
		if (a.kind == chatServerSession) != (b.kind == chatServerSession) {
			if a.kind == chatServerSession {
				return 1
			}
			return -1
		}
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

// classifySpaceUpgradeBox plans one box. On a damaged copy of this VM's box
// programs no box recreate works: a row that would show or run one shows the
// sentence and the space recreation, asks no consent and recreates nothing.
// A recreate that restarts its stale session when declined still restarts it,
// as after "no".
func classifySpaceUpgradeBox(space string, b boxstate.Box, d boxDriftView, status managedchat.Status, roomErr error) spaceUpgradeRow {
	r := classifySpaceUpgradeDrift(space, b, d, status, roomErr)
	damage := boxstate.ProgramSetDamageMessage(d.Reasons)
	if damage == "" || r.command != upgradeRecreateCommand(space, b.Name) {
		return r
	}
	r.damage, r.command = damage, "yoloctl space recreate "+space
	if r.action == upgradeRecreate {
		r.action, r.confirm = upgradeManual, false
		if r.restartIfDeclined {
			r.action, r.restartIfDeclined = upgradeRestart, false
		}
	}
	return r
}

func classifySpaceUpgradeDrift(space string, b boxstate.Box, d boxDriftView, status managedchat.Status, roomErr error) spaceUpgradeRow {
	r := spaceUpgradeRow{box: b, drift: d}
	inspect := "yoloctl box inspect " + b.Name + " --space " + space
	unavailable := func(reason string) spaceUpgradeRow {
		r.action, r.reason, r.command = upgradeManual, reason, inspect
		return r
	}
	if b.Declaration != boxstate.DeclarationDeclared || b.Config == nil {
		return unavailable(boxStateReasonField(b))
	}
	if d.Error != "" {
		return unavailable("drift evidence unavailable: " + d.Error)
	}
	if b.Runtime == boxstate.RuntimeMissing && d.Drift == boxstate.DriftNeedsCreate {
		r.reason = fmt.Sprintf("no existing container; start explicitly with yoloctl box start %s --space %s if wanted", b.Name, space)
		return r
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

	launcherRecreate := slices.ContainsFunc(d.Reasons, func(reason boxstate.Reason) bool {
		return reason.Code == boxstate.ReasonLauncherRecreate
	})
	needsRecreate := d.LegacyRuntime || d.Drift == boxstate.DriftNeedsRecreate || launcherRecreate
	helperReason := upgradeDriftReason(d, boxstate.ReasonHelperRecreate)
	if b.Runtime == boxstate.RuntimeStopped {
		switch {
		case needsRecreate:
			r.reason = "recreation deferred until you want to use this box again"
			if helperReason != "" {
				r.reason = strings.TrimSuffix(helperReason, ".") + ". " + r.reason
			}
			r.command = upgradeRecreateCommand(space, b.Name)
		case d.Drift == boxstate.DriftNeedsRestart || d.Drift == boxstate.DriftLiveOnly:
			r.reason = "saved changes apply on next start"
			r.command = fmt.Sprintf("yoloctl box start %s --space %s", b.Name, space)
		default:
			r.reason = "no box change needed"
		}
		return r
	}
	workload := len(b.Config.SessionCommand) > 0
	chatCommand := slices.Equal(b.Config.SessionCommand, agentbox.ChatServerCommand())
	switch {
	case status.Room != nil && status.Room.Server.Name == b.Name:
		if status.Room.ID == "" || status.Room.Server.ID == "" || status.Room.Server.ID != b.Config.ID {
			return unavailable("managed chat server identity unavailable")
		}
		r.kind, r.room = chatServerSession, status.Room.ID
		r.restore = status.ServerReady || b.Session.State == boxstate.SessionRunning
	case workload:
		if roomErr != nil || chatCommand {
			return unavailable("managed workload identity unavailable")
		}
		r.kind, r.restore = workloadSession, b.Session.State == boxstate.SessionRunning
	}
	stale := b.Session.State == boxstate.SessionRunning && b.Session.Build == boxstate.SessionBuildOther
	stale = stale && b.Session.Holder != ""
	switch {
	case d.LegacyRuntime && stale:
		r.action, r.reason, r.legacyStop = upgradeRestart, "stop pre-native run; recreation requires separate consent", true
		r.command = upgradeRecreateCommand(space, b.Name)
	case needsRecreate:
		// The review shows the saved mode from inventory. Match that
		// declaration to the drift target that will bind the replacement.
		if hash, err := upgradeManifestHash(b.Config); err != nil || hash != d.Upgrade.ManifestHash {
			// Inspecting changes nothing: a new upgrade plans from the
			// changed declaration.
			r = unavailable("box declaration changed during upgrade planning")
			r.command = "yoloctl space upgrade " + space
			return r
		}
		r.action, r.confirm = upgradeRecreate, true
		r.restartIfDeclined = stale && launcherRecreate && !d.LegacyRuntime && d.Drift != boxstate.DriftNeedsRecreate
		r.reason = helperReason
		if r.reason == "" {
			r.reason = upgradeDriftReason(d, boxstate.ReasonDriftNeedsRecreate, boxstate.ReasonLauncherRecreate)
		}
		if r.reason == "" {
			r.reason = "existing container requires explicit replacement"
		}
		r.command = upgradeRecreateCommand(space, b.Name)
	case stale:
		r.action, r.reason = upgradeRestart, "session uses the previous build"
		r.command = sessionRestartCommand(space, b.Name)
	case b.Session.State == boxstate.SessionRunning && b.Session.Build != boxstate.SessionBuildCurrent:
		return unavailable("could not identify the running session")
	case d.Drift == boxstate.DriftNeedsRestart:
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

func runSpaceUpgrade(ctx context.Context, space string, ops spaceUpgradeOps) error {
	rows, err := readSpaceUpgradePlan(ctx, space, ops)
	if err != nil {
		return fmt.Errorf("controller updated, but box planning failed: %w", err)
	}
	for _, r := range rows {
		reportSpaceUpgradeRow(r)
	}

	var declined, outstanding []string
	outstandingByBox := map[string]int{}
	addOutstanding := func(name, line string) {
		if index, exists := outstandingByBox[name]; exists {
			outstanding[index] += "\n" + line
			return
		}
		outstandingByBox[name] = len(outstanding)
		outstanding = append(outstanding, line)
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
			cliLogLines(prettylog.LevelWarn, logging.Host, "Outstanding box actions", outstanding)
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
		if r.damage != "" && action == upgradeRestart && !r.legacyStop {
			addOutstanding(r.box.Name, r.outstanding(r.reason))
		}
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
					return fmt.Errorf("controller updated before consent. No box changes started: %w", err)
				}
				if consent == upgradeAcceptedAll {
					approveAll, consent = true, upgradeAccepted
				}
				reason = "no yes or no answer received"
			}
			if consent != upgradeAccepted {
				if consent == upgradeDeclined {
					reason = "declined"
				}
				if r.restartIfDeclined {
					reason += ". The upgrade still restarts its stale session in the existing container if it matches the plan"
				}
				if consent == upgradeDeclined {
					declined = append(declined, r.outstanding(reason))
				} else {
					addOutstanding(r.box.Name, r.outstanding(reason))
				}
				if !r.restartIfDeclined {
					continue
				}
				action = upgradeRestart
			}
		}
		approved = append(approved, spaceUpgradeDecision{r, action})
	}

	completed := 0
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
				addOutstanding(r.box.Name, fmt.Sprintf("%s (agent session startup failed): %s", r.box.Name, reason))
				continue
			}
			var exit *controller.ExitError
			legacyRefused := action == upgradeRestart && errors.As(err, &exit) && exit.State == "" && exit.Remedy == remedyLegacyRecreate && ctx.Err() == nil
			if !haltSpaceUpgrade(err) && ctx.Err() == nil {
				reportSpaceUpgradeRecovery(space, r, legacyRefused)
			}
			if legacyRefused {
				// r.command is the box recreate, or the space recreation on a
				// damaged copy of the box programs.
				addOutstanding(r.box.Name, fmt.Sprintf("%s (pre-native runtime stopped, separate recreation consent required): %s", r.box.Name, r.command))
				continue
			}
			return spaceUpgradeFailure(approved[i:], err, completed)
		}
		if r.restore && r.kind == chatServerSession {
			if err := ops.ensure(ctx, r.room); err != nil {
				if haltSpaceUpgrade(err) || ctx.Err() != nil {
					return spaceUpgradeFailure(approved[i:], fmt.Errorf("restore chat server: %w", err), completed)
				}
				return spaceUpgradeFailure(approved[i:], fmt.Errorf("restore chat server (recover with yoloctl chat ensure --space %s): %w", space, err), completed)
			}
			cliNotice(logging.Host, "Chat server ready. Reconnect chat clients and re-arm their delivery consumers.")
		}
		completed++
	}
	if len(outstanding) != 0 || len(ops.vm.outstanding) != 0 {
		return asUserError(fmt.Errorf("controller updated; %d box actions completed, %d outstanding", completed, len(outstanding)+len(ops.vm.outstanding)))
	}
	if len(ops.vm.declined) != 0 && len(declined) == 0 {
		cliNotice(logging.Host, "Space upgraded. %d box actions completed. The VM recreate was left as you chose.", completed)
		return nil
	}
	if len(declined) != 0 {
		cliNotice(logging.Host, "Space upgraded. %d box actions completed. %s left as you chose.", completed, boxCount(len(declined)))
	} else {
		cliNotice(logging.Host, "Controller updated and %d box actions completed.", completed)
	}
	return nil
}

func (r spaceUpgradeRow) outstanding(reason string) string {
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
	affected := "The managed workload of box " + row.box.Name
	if row.kind == chatServerSession {
		affected = "The chat room served by box " + row.box.Name
	}
	cliLogLines(prettylog.LevelWarn, logging.Host, affected+" may be down. Recover it with the following commands.", recovery)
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
	cliLogLines(prettylog.LevelNotice, logging.Host, fmt.Sprintf("Box %s (%s): %s. %s", r.box.Name, r.box.Runtime, action, r.reason), details)
}

// chatServerRecreateNotice tells the person that a chat server created before
// chat-client-launch refuses every chat view until it is recreated.
const chatServerRecreateNotice = "Until it is recreated, chat does not open if its program set predates the chat client launcher."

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
	if r.kind == agentSession && !r.legacyStop && (r.action == upgradeRestart || r.action == upgradeRecreate) {
		if note := conversationNote(r.box); note != "" {
			details = append(details, "The box will try to start its agent session without attaching.", fmt.Sprintf("Box %s: %s", r.box.Name, note))
		}
	}
	if r.restartIfDeclined {
		details = append(details, "If you decline replacement, the upgrade will still restart the stale session in its existing container if it still matches the plan. The replacement remains deferred.")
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
	if (r.action == upgradeRestart || r.action == upgradeRecreate) && r.kind == chatServerSession {
		details = append(details, "This is the managed chat server. Connected clients must reconnect and re-arm their delivery consumers.")
	}
	if r.action == upgradeRecreate && r.kind == chatServerSession {
		details = append(details, chatServerRecreateNotice)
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
	if _, err := fmt.Fprintf(out, "%s box %s? [%s]: ", r.action, r.box.Name, answers); err != nil {
		return upgradeUnanswered, err
	}
	if err := ctx.Err(); err != nil {
		return upgradeUnanswered, err
	}
	line, err := input.ReadString('\n')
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

func spaceUpgradeFailure(remaining []spaceUpgradeDecision, err error, completed int) error {
	names := make([]string, 0, len(remaining)-1)
	for _, r := range remaining[1:] {
		names = append(names, r.row.box.Name)
	}
	if len(names) > 0 {
		cliLogLines(prettylog.LevelWarn, logging.Host, "Box actions not attempted", names)
	}
	return fmt.Errorf("controller updated; %d box actions completed before %s: %w", completed, remaining[0].row.box.Name, err)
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
			fresh.kind == planned.kind && fresh.restore == planned.restore && fresh.room == planned.room &&
			fresh.legacyStop == planned.legacyStop && fresh.restartIfDeclined == planned.restartIfDeclined && d.LegacyRuntime == planned.drift.LegacyRuntime && d.Drift == planned.drift.Drift &&
			fresh.box.Session.Holder == planned.box.Session.Holder && fresh.box.Session.State == planned.box.Session.State &&
			fresh.box.Session.Build == planned.box.Session.Build && d.Upgrade != nil && *d.Upgrade == *planned.drift.Upgrade {
			return nil
		}
		return errors.New("box state or action changed since the plan")
	}
	return errors.New("box left the inventory")
}
