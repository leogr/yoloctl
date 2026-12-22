package agentbox

import (
	"strconv"

	"github.com/leogr/yoloctl/internal/container"
)

// LauncherSupport is how a box's container takes a managed session (stop-box
// route M-b, contract sections 2, 7 and 8; directive 56).
type LauncherSupport struct {
	// NeedsRecreate: a confined box whose record does not say that its main
	// process is the launcher (created before it), or one on the old
	// upstream runtime.
	NeedsRecreate bool
	// RuntimeNeedsRecreate is a stale creation-time contract. It uses the
	// same recreation advice without changing how the existing box launches.
	RuntimeNeedsRecreate bool
	// LegacyRuntime: the NeedsRecreate box runs the pre-native upstream
	// runtime. It is never started or restarted again (LegacyRuntimeError);
	// a running one keeps its current run.
	LegacyRuntime bool
	// NeedsRestart: a running privileged box whose endpoint refuses the
	// main-session request (started before it).
	NeedsRestart bool
	// Privileged: the box's own endpoint takes the session; a main session
	// starts with exec after the endpoint's main-session request.
	Privileged bool
}

// CreatedBeforeRuntimeRevision reads the allocation stamp of an identified box.
// Callers verify the launch mode separately.
func CreatedBeforeRuntimeRevision(details *container.Details, space, name string) bool {
	if details == nil || details.Name != name || container.ValidateContainerID(details.ID) != nil {
		return false
	}
	labels := details.Labels
	return labels[LabelKind] == KindAgentbox && labels[LabelAgentbox] == name &&
		labels[LabelSpace] == space && earlierRuntimeRevision(labels[LabelRuntimeRevision])
}

func earlierRuntimeRevision(revision string) bool {
	if revision == "" {
		return true
	}
	recorded, err := strconv.ParseUint(revision, 10, 64)
	current, _ := strconv.ParseUint(runtimeRevision, 10, 64)
	return err == nil && strconv.FormatUint(recorded, 10) == revision && recorded < current
}

// RecreateWarning is the directive-56 warning for a box that needs recreate.
// It names the space: another one may have a box of the same name.
func RecreateWarning(space, name string) string {
	return "box " + name + " was created before this version; recreate it (yoloctl box recreate " + name + " --space " + space + "): data stored only inside the container is lost"
}

// RecreateWarningFor is RecreateWarning, except that on a damaged copy of the
// box programs (damage) the box recreate cannot work: the warning names the
// space recreation instead.
func RecreateWarningFor(space, name string, damage error) string {
	if damage == nil {
		return RecreateWarning(space, name)
	}
	return "box " + name + " was created before this version. " + damage.Error()
}

// RestartWarning is the warning for a privileged box that needs a restart but
// runs something now.
func RestartWarning(space, name string) string {
	return "box " + name + " runs an endpoint from before this version; restart it (yoloctl box restart " + name + " --space " + space + ") when nothing runs in it"
}
