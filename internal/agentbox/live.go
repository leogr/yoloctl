package agentbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxcache"
	"github.com/leogr/yoloctl/internal/boxendpoint"
	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/openshell"
	"github.com/leogr/yoloctl/internal/operator"
	"github.com/leogr/yoloctl/internal/port"
	"github.com/leogr/yoloctl/internal/resources"
	"github.com/leogr/yoloctl/internal/sandbox"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// Label keys used by yoloctl-managed containers. Constants live here
// because internal/agentbox is the canonical owner of agentbox
// identity in the new reconcile model; cmd/yoloctl has its own copies
// today that the CLI rewiring commit will collapse onto these.
const (
	LabelAgentbox = "yoloctl.agentbox"
	LabelSpace    = "yoloctl.space"
	// LabelAgent records the agent profile (e.g. "claude") this
	// agentbox hosts. Set at create time from cfg.Agent. The lookup
	// key for `yoloctl agent update <profile>` bulk filtering — that
	// command lists containers carrying this label rather than
	// trying to infer the profile from the image string. Empty/
	// missing means "generic agentbox without a registered agent
	// profile".
	LabelAgent = "yoloctl.agent"
	// LabelEnvKeys records the sorted, comma-joined list of yoloctl-MANAGED
	// env var KEYS (the keys only — non-secret — never the values) set at
	// create time. The reconciler reads it back so a key REMOVED from the
	// agentbox YAML triggers a recreate; without it a removed var would
	// linger in the running container until a manual recreate. Absent when
	// the agentbox declares no env.
	LabelEnvKeys = "yoloctl.env_keys"
)

// SandboxReadyFailSafe ends the wait of Create / Recreate / Restart (and
// the cmd-side post-start guard for existing containers) for
// openshell-sandbox's SSH endpoint when nothing else does. A client ends the
// wait earlier, as does the box's exit; box attach's owned setup can outlive
// its client, and there this is the only bound.
const SandboxReadyFailSafe = 2 * time.Minute

// LiveInspector implements StateInspector against a real Lima VM via
// internal/container + internal/port. Each Inspect call issues:
//   - one nerdctl ps --filter to detect existence
//   - one nerdctl inspect for container metadata
//   - a legacy ReadFile or verified native versioned policy read
//   - one systemctl list-units to enumerate port forwards
//
// Reads remain serial and bounded; native metadata is read by the already
// running controller on its independently verified native storage.
type LiveInspector struct {
	Client *container.Client
}

// Inspect reads the agentbox's actual state from the VM. Returns
// ActualState{Exists: false} (no error) when no container with the
// matching label is found.
func (i LiveInspector) Inspect(ctx context.Context, c *Config) (ActualState, error) {
	labelExpr := fmt.Sprintf("%s=%s", LabelAgentbox, c.Name)
	list, err := i.Client.List(ctx, labelExpr)
	if err != nil {
		return ActualState{}, fmt.Errorf("list containers: %w", err)
	}
	if len(list) == 0 {
		return ActualState{Exists: false}, nil
	}
	details, err := i.Client.Inspect(ctx, c.Name)
	if err != nil {
		return ActualState{}, fmt.Errorf("inspect container %s: %w", c.Name, err)
	}
	if details.Running {
		// The run this plan read is the one its live port changes assume,
		// unless the operation already started or stopped the box itself.
		container.ExpectedRunsFrom(ctx).ExpectIfUnset(c.Name, container.RunOf(details))
	}
	state := ActualState{
		Exists:            true,
		Stopped:           !details.Running,
		Image:             details.Image,
		Env:               details.Env,
		Labels:            details.Labels,
		CPUs:              details.CPUs,
		Memory:            details.Memory,
		WorkloadPoolKnown: true,
		WorkloadPool:      details.Labels[resources.WorkloadLabel] == resources.WorkloadVersion,
	}
	if !c.Privileged {
		if _, err := CacheBound(c.Name, details); err != nil {
			return ActualState{}, err
		}
	}
	// Record which env keys yoloctl managed last time (label present) so
	// Diff can detect a removed managed key. Label absent → nil → Diff
	// keeps the conservative legacy behavior (no removal detection).
	if v, ok := details.Labels[LabelEnvKeys]; ok {
		state.ManagedEnvKeys = splitEnvKeys(v)
	}
	// Decode the account NAME the container was created against (non-secret
	// label). Diff compares it against the desired Config.Account to detect
	// an account RE-POINT. A generic-shell container carries no account
	// label → Account "", which Diff treats as "no account to compare".
	ls := DecodeLabels(details.Labels)
	if desired := details.Labels[labelRuntimeImage]; desired != "" {
		state.Image = desired
	}
	state.Account = ls.Account
	state.UnconfinedNetwork = ls.UnconfinedNetwork
	state.Runtime = ClassifyRuntime(details)
	if spaceenv.Native() && details.MountsObserved && details.Labels[LabelAgentbox] == c.Name && details.Labels[LabelSpace] == c.Space {
		if details.Labels[managedchat.LayoutLabel] != "" || details.Labels[managedchat.DiskLabel] != "" ||
			details.Labels[managedchat.MemberInodeLabel] != "" || details.Labels[managedchat.ClientInodeLabel] != "" {
			observed := *c
			if err := VerifyChatRuntime(&observed, details); err != nil {
				return ActualState{}, err
			}
		} else if c.chat == nil || !c.chat.Server {
			enabled, err := DeclaresChat(c)
			if err != nil {
				return ActualState{}, err
			}
			state.OlderChatAllocation = enabled
		}
	}
	state.SkillMountsKnown = true
	currentBrowserSet := browserbridge.Source()
	boundBrowserSet := browserMountSource(details)
	state.BrowserMountKnown = spaceenv.Native() && details.MountsObserved && currentBrowserSet != ""
	state.BrowserMountVerified = browserbridge.VerifyBound(boundBrowserSet)
	state.BrowserMountCurrent = state.BrowserMountVerified && boundBrowserSet == currentBrowserSet
	_, newRuntime := openShellRuntimeEvidence(details)
	newRuntime = newRuntime && state.Runtime.Mode == RuntimeModeConfined
	workdirMount, err := liveWorkdirMount(details)
	if err != nil {
		return ActualState{}, fmt.Errorf("inspect container %s workdir: %w", c.Name, err)
	}
	for index, m := range details.Mounts {
		switch {
		case index == workdirMount:
			// The persisted launch argv identifies the original workdir,
			// independently of the current declaration. Other /workdir
			// mounts remain extras, including another mirrored project.
			state.ReadOnlyWD = m.ReadOnly
			state.WorkdirSource = m.Source
			state.WorkdirDest = m.Destination
		case m.Tmpfs:
			// Only a declaration supplies a tmpfs. Its size is compared, so
			// unreadable evidence stops here instead of planning a change.
			if m.TmpfsSize <= 0 {
				return ActualState{}, fmt.Errorf("inspect container %s mounts: the tmpfs at %s reports no size", c.Name, m.Destination)
			}
			state.Mounts = append(state.Mounts, Mount{Type: MountTypeTmpfs, Target: m.Destination, ReadOnly: m.ReadOnly, Size: strconv.FormatInt(m.TmpfsSize, 10)})
		case m.Destination == sandbox.BinaryDirContainerPath,
			m.Destination == sandbox.PolicyContainerYAMLPath,
			m.Destination == sandbox.PolicyContainerRegoPath,
			m.Destination == sandbox.SocketDirContainer:
			// canonical fixed infra mounts; not user-declared.
		case m.Destination == boxendpoint.BinaryDir && m.Source == boxendpoint.BinaryDir && m.ReadOnly:
			// The privileged endpoint bind; ClassifyRuntime reports it.
		case newRuntime && (m.Destination == openshell.HelperDirectory || m.Destination == openshell.ArtifactProjection || m.Destination == openshell.NativeProjection):
			// Exact-build runtime infrastructure, checked together with argv
			// and labels above. An inconsistent bind remains visible drift.
		case m.Destination == operator.Mount:
			state.OperatorEnabled = true
		case m.Destination == observe.ContainerDir:
			// Controller infrastructure, not a declared mount: a container
			// without it never gains a recreate reason.
			state.ObservationEnabled = true
		case m.Destination == operator.HelperMount:
		case m.Destination == operator.CodexSkill, m.Destination == operator.ClaudeSkill, m.Destination == operator.GeminiSkill:
			state.LegacyDirectSkills = state.LegacyDirectSkills || details.MountsObserved && m.ReadOnly
		case isManagedBrowserMount(m):
			// Controller-owned pair, never a user declaration mount.
		case isBoxSkillMount(c.Name, m):
			state.SkillMounts = append(state.SkillMounts, Mount{Source: m.Source, Target: m.Destination, ReadOnly: m.ReadOnly})
		case !c.Privileged && m.Destination == boxcache.Target:
			state.CacheMounts = append(state.CacheMounts, Mount{Source: m.Source, Target: m.Destination, ReadOnly: m.ReadOnly})
		case isBoxDataBind(m):
			state.DataMounts = append(state.DataMounts, Mount{Source: m.Source, Target: m.Destination, ReadOnly: m.ReadOnly})
		case managedchat.IsProjectionTarget(m.Destination):
			state.ChatMounts = append(state.ChatMounts, Mount{Source: m.Source, Target: m.Destination, ReadOnly: m.ReadOnly})
		default:
			state.Mounts = append(state.Mounts, Mount{
				Source:   m.Source,
				Target:   m.Destination,
				ReadOnly: m.ReadOnly,
			})
		}
	}
	policy, err := i.readRuntimePolicy(ctx, c.Name, details)
	if err != nil {
		return state, fmt.Errorf("read policy file: %w", err)
	}
	state.PolicyContent = policy.Content
	state.InstalledHelper = policy.HelperFamily
	specs, err := port.List(ctx, i.Client, c.Name)
	if err != nil {
		return state, fmt.Errorf("list port forwards: %w", err)
	}
	state.PortForwards = make([]Port, 0, len(specs))
	for _, s := range specs {
		// The socat units encode only published+target; host_ip/protocol are
		// the resolved defaults (127.0.0.1/tcp) — left omitted on the Port so
		// the diff folds defaults in.
		state.PortForwards = append(state.PortForwards, Port{
			Published: s.HostPort,
			Target:    s.ContainerPort,
		})
	}
	sort.Slice(state.PortForwards, func(i, j int) bool {
		return state.PortForwards[i].Published < state.PortForwards[j].Published
	})
	return state, nil
}

// liveWorkdirMount identifies the primary bind using the container's recorded
// launch command (inspect Path + Args, not image defaults such as
// Config.WorkingDir): OpenShell's or the privileged endpoint's --workdir.
// Neither mount order nor the desired declaration identifies an old workdir.
// Uncertain metadata must stop reconciliation, never authorize a recreation.
func liveWorkdirMount(details *container.Details) (int, error) {
	workdir, err := launchWorkdir(details.Command)
	if err != nil {
		return -1, err
	}
	index := -1
	for n, mount := range details.Mounts {
		if mount.Destination != workdir || mount.Tmpfs {
			continue
		}
		if index != -1 {
			return -1, errors.New("duplicate binds for sandbox workdir")
		}
		if mount.Source == "" {
			return -1, errors.New("sandbox workdir bind has no source")
		}
		index = n
	}
	if index == -1 {
		return -1, errors.New("sandbox workdir bind is missing")
	}
	return index, nil
}

func launchWorkdir(command []string) (string, error) {
	args := command
	if len(args) > 0 && args[0] == sandbox.EntrypointShimPath {
		args = args[1:]
	}
	if len(args) > 1 && args[0] == boxendpoint.Binary && args[1] == boxendpoint.Command {
		// Any recorded protocol: a superseded one is drift, not uncertainty.
		launch, err := boxendpoint.ParseLaunch(args[2:])
		if err != nil {
			return "", fmt.Errorf("unrecognized privileged launch arguments: %w", err)
		}
		return launch.Workdir, nil
	}
	if len(args) > 1 && args[0] == openshell.HelperBinary && args[1] == openshell.HelperCommand {
		launch, err := openshell.ParseHelperLaunch(args[2:])
		if err != nil {
			return "", fmt.Errorf("unrecognized OpenShell helper arguments: %w", err)
		}
		return launch.Workdir, nil
	}
	if len(args) == 0 || args[0] != sandbox.BinaryDirContainerPath+"/openshell-sandbox" {
		return "", errors.New("missing recognized sandbox launch command")
	}
	var workdir string
	for args = args[1:]; len(args) > 0 && args[0] != "--"; args = args[2:] {
		// These are the value-taking flags emitted by EntrypointArgs.
		switch args[0] {
		case "--policy-rules", "--policy-data", "--ssh-socket-path", "--log-level", "--mode", "--workdir":
		default:
			return "", errors.New("unrecognized sandbox launch arguments")
		}
		if len(args) < 2 || args[1] == "--" {
			return "", errors.New("incomplete sandbox launch arguments")
		}
		if args[0] == "--workdir" {
			if workdir != "" {
				return "", errors.New("duplicate sandbox workdir argument")
			}
			workdir = args[1]
			if (workdir != sandbox.WorkdirDir && !strings.HasPrefix(workdir, sandbox.WorkdirDir+"/")) || path.Clean(workdir) != workdir {
				return "", errors.New("invalid sandbox workdir argument")
			}
		}
	}
	if workdir == "" {
		return "", errors.New("missing sandbox workdir argument")
	}
	return workdir, nil
}

// LiveApplier implements Applier against a real Lima VM. Mirrors the
// strategies described in DiffPlan:
//   - Create: write policy file, run container, wait for sandbox
//     socket, apply every declared port forward.
//   - Recreate: tear down forwards, stop+remove the container, then
//     do Create.
//   - Restart: native only: qualify the saved policy, withdraw
//     forwards, stop, launch the saved policy as a fresh generation;
//     a pre-native confined box is refused (LegacyRuntimeError).
//   - AddPortForward / RemovePortForward: thin wrappers over
//     internal/port for the live-update path.
type LiveApplier struct {
	Notice         io.Writer
	nativeCreation *nativeCreationRelease
	Client         *container.Client
	// VerifyStorage is the admitted controller's current native disk proof.
	// It is required by new OpenShell effects, never inferred from labels.
	VerifyStorage func(context.Context) error
}

// Create brings up a new agentbox container with the supplied policy.
func (a LiveApplier) Create(ctx context.Context, c *Config, policy []byte) error {
	c.chatLayout = ""
	ctx, err := PlanChatFolderPreservation(ctx, c)
	if err != nil {
		return err
	}
	if err := ValidateChatAllocation(ctx, c); err != nil {
		return err
	}
	if err := ValidateCacheDeclaration(c); err != nil {
		return err
	}
	if err := ValidateBrowserDeclaration(c); err != nil {
		return err
	}
	if c.WorkdirSource() == "" {
		return errors.New("workdir is required to create an agentbox; the CLI fills this in at create time")
	}
	if err := a.PreserveApprovedChatFolders(ctx, c); err != nil {
		return err
	}
	if spaceenv.Native() && c.ID == "" {
		eligible, err := DeclaresChat(c)
		if err != nil {
			return err
		}
		if eligible {
			c.ID = NewIdentity()
			if err := c.Save(); err != nil {
				return err
			}
		}
	}
	if err := a.clearCacheBeforeReplacementCreate(ctx, c); err != nil {
		return err
	}
	keepStopped := StoppedCreation(ctx)
	if keepStopped && !c.Privileged && a.nativeCreation == nil {
		return errors.New("stopped replacement requires its native creation route")
	}
	var endpointBinary *EndpointBinary
	if c.Privileged {
		// Verify before building or staging anything for this box.
		binary, err := InspectEndpointBinaryFn(ctx, a.Client)
		if err != nil {
			return fmt.Errorf("privileged box %s: %w", c.Name, err)
		}
		endpointBinary = &binary
	}
	// Build-or-select the feature-composed runtime image BEFORE staging policy,
	// so a build failure leaves no partial VM state. EnsureComposedImage builds
	// the base from its embedded context if missing (build-on-demand), then
	// composes the box's effective features on top — content-addressed and
	// cached, so a cached composition costs one `image inspect`. A no-install
	// set returns the base as-is; a non-catalog base falls through to nerdctl's
	// pull semantics. The returned ref is what nerdctl run actually runs.
	candidates, err := RuntimeFeatures(c)
	if err != nil {
		return err
	}
	plan, err := c.FeaturePlan()
	if err != nil {
		return err
	}
	if !c.Privileged && a.nativeCreation != nil {
		if err := a.nativeCreationPrerequisite(ctx); err != nil {
			return err
		}
		runtimeImage, err := agentboximage.RequirePreparedRuntimeImage(ctx, c.Image, candidates, agentboximage.Options{FeaturePlan: plan})
		if err != nil {
			return err
		}
		return a.createQualifiedNativeContainer(ctx, c, runtimeImage, policy)
	}
	runtimeImage, err := agentboximage.EnsureRuntimeImage(ctx, a.Client, c.Image, candidates, agentboximage.Options{Notice: agentboximage.LogNotices, FeaturePlan: plan})
	if err != nil {
		return fmt.Errorf("ensure runtime image for %s: %w", c.Name, err)
	}
	if err := stagePolicyOnVM(ctx, a.Client, c, policy); err != nil {
		return err
	}
	runOpts, err := buildRunOptions(c, runtimeImage.Reference, endpointBinary)
	if err != nil {
		return err
	}
	if err := addCacheRunOptions(c, &runOpts); err != nil {
		return err
	}
	if err := addChatRunOptions(c, &runOpts); err != nil {
		return err
	}
	if err := addObservationRunOptions(c, &runOpts); err != nil {
		return err
	}
	enabled, err := OperatorEnabled(c)
	if err != nil {
		return err
	}
	if err := addBoxSkillMounts(c, enabled, &runOpts); err != nil {
		return err
	}
	if err := addBrowserMount(ctx, c, &runOpts); err != nil {
		return err
	}
	var endpoint operator.Endpoint
	if enabled {
		endpoint, err = operator.Provision(ctx, c.Name)
		if err != nil {
			return err
		}
		runOpts.Labels[operator.IncarnationLabel] = endpoint.Incarnation
		runOpts.Mounts = append(runOpts.Mounts,
			container.Mount{Source: endpoint.Directory(), Destination: operator.Mount, ReadOnly: true},
			container.Mount{Source: operator.HelperMount, Destination: operator.HelperMount, ReadOnly: true},
		)
	}
	if err := a.addDataMountRunOptions(ctx, c, &runOpts); err != nil {
		if enabled {
			_ = os.RemoveAll(endpoint.Directory())
		}
		return err
	}
	promptText, err := a.preparePromptTextCreation(ctx, c, &runOpts)
	if err != nil {
		if enabled {
			_ = os.RemoveAll(endpoint.Directory())
		}
		return err
	}
	discardPromptText := promptText
	defer func() {
		if discardPromptText {
			discardUnsubmittedPromptText(c)
		}
	}()
	if err := a.PrepareCodexAllocation(c, &runOpts, runtimeImage.Models); err != nil {
		if enabled {
			_ = os.RemoveAll(endpoint.Directory())
		}
		return err
	}
	err = forgetChatRetirementBeforeCreation(c)
	var createdID string
	if err == nil {
		discardPromptText = false
		if keepStopped {
			createdID, err = a.Client.Create(ctx, runOpts)
			if err != nil && ctx.Err() != nil {
				return &NativeEffectsUncertain{Cause: fmt.Errorf("container creation was not acknowledged: %w", err)}
			}
		} else if runErr := a.Client.Run(ctx, runOpts); runErr != nil {
			err = fmt.Errorf("nerdctl run: %w", runErr)
		}
	}
	if err != nil {
		if enabled {
			_ = os.RemoveAll(endpoint.Directory())
		}
		if promptText && !discardPromptText && ctx.Err() == nil {
			a.retireFailedPromptTextCreation(ctx, c)
		}
		return err
	}
	if keepStopped {
		details, err := a.Client.Inspect(ctx, createdID)
		if err != nil {
			return err
		}
		if err := VerifyUnstartedCreation(details, createdID); err != nil {
			return err
		}
		if !details.MountsObserved || details.Name != c.Name || details.Labels[LabelAgentbox] != c.Name ||
			details.Labels[LabelSpace] != c.Space || ClassifyRuntime(details).Mode != RuntimeModePrivileged {
			return errors.New("stopped privileged replacement differs from its admitted container")
		}
		if err := verifyPreparedMounts(runOpts.Mounts, details.Mounts); err != nil {
			return err
		}
	}
	if err := operator.RemoveBox(c.Name, endpoint.Incarnation); err != nil {
		return fmt.Errorf("retire old operator endpoints: %w", err)
	}
	if keepStopped {
		return nil
	}
	if err := WaitForSandboxSocketFn(ctx, c.Space, c.Name, SandboxReadyFailSafe); err != nil {
		return err
	}
	if agentprofile.ModelAdapterFor(agentprofile.AdapterOf(c.Agent)) == agentprofile.ModelAgy {
		run, _ := container.ExpectedRunsFrom(ctx).Started(c.Name)
		modelcatalog.SeedAgyInstallation(ctx, modelcatalog.AgyInstall{
			Box: c.Name, Declaration: c.ID, Container: run.ID, Account: c.Account,
		}, runtimeImage.Models)
	}
	return a.applyPortForwards(ctx, c, c.Ports)
}

// verifyPreparedMounts checks a stopped privileged replacement against the
// mounts prepared for it: each bind by source, destination and mode, and each
// tmpfs by destination, writable mode and exact size.
func verifyPreparedMounts(prepared []container.Mount, actual []container.DetailMount) error {
	for _, mount := range prepared {
		if mount.IsTmpfs() {
			if !slices.ContainsFunc(actual, func(a container.DetailMount) bool {
				return a.Tmpfs && a.Destination == mount.Destination && !a.ReadOnly && a.TmpfsSize == mount.Tmpfs.Size
			}) {
				return fmt.Errorf("stopped privileged replacement lacks its prepared tmpfs at %s", mount.Destination)
			}
			continue
		}
		if !slices.ContainsFunc(actual, func(a container.DetailMount) bool {
			return !a.Tmpfs && a.Source == mount.Source && a.Destination == mount.Destination && a.ReadOnly == mount.ReadOnly
		}) {
			return fmt.Errorf("stopped privileged replacement lacks its prepared bind at %s", mount.Destination)
		}
	}
	return nil
}

// Recreate replaces an existing agentbox container. Used when a
// create-only nerdctl property (image, resources, mounts, ...)
// changed.
func (a LiveApplier) Recreate(ctx context.Context, c *Config, policy []byte) error {
	if _, err := prepareBrowserMount(ctx, c); err != nil {
		return err
	}
	if err := a.Client.RequireWorkloadPool(ctx); err != nil {
		return err
	}
	if err := port.UnforwardAgentbox(ctx, a.Client, c.Name); err != nil {
		return fmt.Errorf("teardown port forwards: %w", err)
	}
	if err := a.Stop(ctx, c.Name); err != nil {
		return fmt.Errorf("stop container: %w", err)
	}
	if err := a.Client.Remove(ctx, c.Name, false); err != nil {
		return fmt.Errorf("remove container: %w", err)
	}
	// Best-effort: if the stop escalated to SIGKILL, the supervisor's
	// netns/veth leaked — collect them before bringing up the
	// replacement.
	_ = sandbox.ReapOrphanedNetns(ctx, c.Space, os.Stderr)
	return a.Create(ctx, c, policy)
}

// Restart swaps policy without recreating the container. Native runtimes
// launch the saved policy as a fresh generation and never relaunch the
// previous one. A pre-native confined box is refused before any effect
// (*LegacyRuntimeError): it is never restarted, only explicitly recreated. A
// privileged box has no enforced policy to swap.
func (a LiveApplier) Restart(ctx context.Context, c *Config, policy []byte) error {
	policy = bytes.Clone(policy)
	native, err := a.preflightPolicyRestart(ctx, c, policy)
	if err != nil {
		return err
	}
	if !native {
		return errors.New("box " + c.Name + " has no native runtime whose policy a restart could swap")
	}
	return a.restartNativeGeneration(ctx, c, policy)
}

// AddPortForward installs one forward against an already-running
// container, selecting the transport from inspected launch evidence.
func (a LiveApplier) AddPortForward(ctx context.Context, c *Config, pf Port) error {
	details, err := a.Client.Inspect(ctx, c.Name)
	if err != nil {
		return err
	}
	// A forward assumes the run the operation read or started: a stopped box
	// or a replacement answering on the same name ends the operation.
	if err := container.ExpectedRunsFrom(ctx).Check(c.Name, details, fmt.Sprintf("its port forward %d", pf.Published)); err != nil {
		return err
	}
	return dispatchRuntimePortForward(ctx, details, c, pf,
		func(ctx context.Context, spec port.Spec) error {
			return a.startNativePortForward(ctx, spec)
		},
		func(ctx context.Context, spec port.Spec) error {
			return port.Forward(ctx, a.Client, spec)
		})
}

// RemovePortForward tears down one forward.
func (a LiveApplier) RemovePortForward(ctx context.Context, c *Config, pf Port) error {
	return port.Unforward(ctx, a.Client, portSpec(c, pf))
}

// portSpec routes a privileged box's forwards directly to its container
// network namespace: it has no inner sandbox namespace. The declared mode
// matches the running one here, because a mode change is create-only drift.
func portSpec(c *Config, pf Port) port.Spec {
	return port.Spec{Agentbox: c.Name, HostPort: pf.Published, ContainerPort: pf.Target, Direct: c.Privileged}
}

func (a LiveApplier) applyPortForwards(ctx context.Context, c *Config, pfs []Port) error {
	for _, pf := range pfs {
		if err := a.AddPortForward(ctx, c, pf); err != nil {
			return fmt.Errorf("forward %d:%d: %w", pf.Published, pf.Target, err)
		}
	}
	return nil
}

// buildRunOptions converts a Config into the nerdctl run argument
// shape consumed by container.Client.Run. Mirrors the inlined
// construction in cmd/yoloctl/agentbox.go:createAgentbox — the CLI
// rewiring commit will dedupe. runtimeImage is the resolved image to
// run (the feature-composed ref, or the base when nothing composes);
// it is what the live inspector reads back as a.Image, so the drift
// comparison against ResolvedImage(c) agrees by construction.
//
// endpoint is non-nil exactly for a privileged box: the container then runs
// --privileged with yoloctl's endpoint as PID 1, bound read-only from the VM's
// binary directory, and records its mode and launcher. Every other option,
// including namespaces, resources and the child environment channel, is the
// same as for a confined box. Unused legacy program/Rego binds are omitted.
func buildRunOptions(c *Config, runtimeImage string, endpoint *EndpointBinary) (container.RunOptions, error) {
	envVars, userEnv, err := resolveLaunchEnvironment(c)
	if err != nil {
		return container.RunOptions{}, err
	}
	opts, err := buildRunOptionsWithEnv(c, runtimeImage, endpoint, envVars)
	if err == nil && userEnv != "" {
		opts.PrivateEnv = openshellUserEnvironment + "=" + userEnv
	}
	return opts, err
}

// Both launch paths supply private account overrides separately from the
// public environment assembled here.
func buildRunOptionsWithEnv(c *Config, runtimeImage string, endpoint *EndpointBinary, envVars []string) (container.RunOptions, error) {
	// Stamp the compact identity/reconciliation label set so the live box is
	// reconstructable from container labels alone (no private DB): kind,
	// space/box/agent, account name, managed env keys, and network posture.
	set := c.Labels()
	if endpoint != nil {
		set.Privileged, set.Launcher, set.LauncherSHA256 = true, boxendpoint.Launcher, endpoint.SHA256
	}
	labels, err := EncodeLabels(set)
	if err != nil {
		return container.RunOptions{}, err
	}
	labels[resources.WorkloadLabel] = resources.WorkloadVersion
	labels[LabelRuntimeRevision] = runtimeRevision
	if desired, _, err := ResolvedImage(c); err != nil {
		return container.RunOptions{}, err
	} else {
		labels[labelRuntimeImage] = desired
	}
	mounts, err := buildMounts(c)
	if err != nil {
		return container.RunOptions{}, err
	}
	opts := container.RunOptions{
		Image:           runtimeImage,
		Name:            c.Name,
		Labels:          labels,
		AddCaps:         []string{"SYS_ADMIN", "NET_ADMIN", "SYS_PTRACE", "SYSLOG"},
		SeccompProfile:  "unconfined",
		AppArmorProfile: "unconfined",
		User:            "0",
		CPUs:            c.Resources.CPUs,
		Memory:          c.Resources.Memory,
		WorkloadPool:    true,
		Mounts:          mounts,
		Env:             envVars,
		Sysctl:          []string{"net.ipv4.ip_forward=1"},
		Detach:          true,
		Command:         sandbox.EntrypointArgs(c.Workdir.ContainerPath(), c.UnconfinedNetwork, "sleep", "infinity"),
	}
	if endpoint != nil {
		opts.Privileged = true
		opts.Mounts = withoutLegacyOpenShellBinds(opts.Mounts)
		opts.Command = sandbox.PrivilegedEntrypointArgs(c.Workdir.ContainerPath())
		opts.Mounts = append(opts.Mounts, container.Mount{Source: boxendpoint.BinaryDir, Destination: boxendpoint.BinaryDir, ReadOnly: true})
		// The endpoint applies these non-secret literals below the
		// separate account environment.
		if literals := privilegedFeatureEnvironment(c); len(literals) > 0 {
			raw, err := json.Marshal(literals)
			if err != nil {
				return container.RunOptions{}, err
			}
			opts.Env = append(opts.Env, boxendpoint.FeatureEnvironmentVariable+"="+string(raw))
		}
	}
	return opts, nil
}

// managedEnvKeys returns the sorted keys of the yoloctl-managed env map.
// Stored in the LabelEnvKeys container label so a key removed from the
// agentbox YAML can be detected on the next diff (it would otherwise
// linger in the running container). Keys only — values stay out of labels.
func managedEnvKeys(env map[string]EnvVar) []string {
	if len(env) == 0 {
		return nil
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// splitEnvKeys parses a LabelEnvKeys value (comma-joined keys) into a
// slice. An empty label yields a NON-nil empty slice so Diff can tell
// "yoloctl managed zero env keys" (label present) from "unknown" (label
// absent → nil → no removal detection).
func splitEnvKeys(v string) []string {
	if v == "" {
		return []string{}
	}
	return strings.Split(v, ",")
}

// buildMounts is the canonical mount list every agentbox gets, in
// order: openshell binary, per-agentbox policy YAML, shared rego
// engine, per-agentbox SSH socket dir, the workdir bind, then any
// extra mounts from the Config. The workdir destination mirrors the
// canonical host path under /workdir for host workdirs, bare
// /workdir for ephemeral — see Workdir.ContainerPath.
//
// A declared tmpfs belongs to the same numeric identity as the box user
// (YOLOCTL_HOST_UID/GID in resolveLaunchEnvironment), independently of the
// root setup process.
func buildMounts(c *Config) ([]container.Mount, error) {
	mounts := []container.Mount{
		{Source: sandbox.BinaryDirHostPath, Destination: sandbox.BinaryDirContainerPath, ReadOnly: true},
		{Source: sandbox.AgentboxPolicyHostPath(c.Name), Destination: sandbox.PolicyContainerYAMLPath, ReadOnly: true},
		{Source: sandbox.PolicyHostRegoPath, Destination: sandbox.PolicyContainerRegoPath, ReadOnly: true},
		{Source: sandbox.SocketDirHost(c.Name), Destination: sandbox.SocketDirContainer},
		{Source: c.WorkdirSource(), Destination: c.Workdir.ContainerPath(), ReadOnly: !c.WorkdirWritable(), Opened: c.Workdir.MountSource() != ""},
	}
	accounts, err := layout.AccountStateRoot()
	if err != nil {
		return nil, err
	}
	uid, gid := spaceenv.Identity()
	for _, m := range c.Mounts {
		if m.IsTmpfs() {
			size, err := m.SizeBytes()
			if err != nil {
				return nil, fmt.Errorf("tmpfs mount at %s: %w", m.Target, err)
			}
			mounts = append(mounts, container.Mount{Destination: m.Target, Tmpfs: container.Tmpfs{Size: size, UID: uid, GID: gid}})
			continue
		}
		mounts = append(mounts, container.Mount{
			Source:      m.Source,
			Destination: m.Target,
			ReadOnly:    m.ReadOnly,
			// An account's own folder is in the VM, below folders only root changes.
			Opened: !pathWithin(m.Source, accounts),
		})
	}
	return mounts, nil
}

// resolveLaunchEnvironment returns sorted container literals and the host UID
// and GID, separately from the account's private JSON environment map.
func resolveLaunchEnvironment(c *Config) ([]string, string, error) {
	keys := make([]string, 0, len(c.Env))
	for k := range c.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(c.Env)+2)
	for _, k := range keys {
		out = append(out, fmt.Sprintf("%s=%s", k, c.Env[k].Literal))
	}
	uid, gid := spaceenv.Identity()
	out = append(out,
		fmt.Sprintf("YOLOCTL_HOST_UID=%d", uid),
		fmt.Sprintf("YOLOCTL_HOST_GID=%d", gid),
	)
	// Account secrets the agent declares for env injection (secret_injection) are
	// delivered through the openshell-sandbox supervisor, which injects them into
	// the agent's ENVIRONMENT (not its command line). The value rides this
	// container env var as a JSON map; the supervisor reads it at startup.
	userEnv, err := userEnvironmentJSON(c)
	if err != nil {
		return nil, "", err
	}
	return out, userEnv, nil
}

// stagePolicyOnVM materializes the per-agentbox policy.yaml on the
// VM at sandbox.AgentboxPolicyHostPath. Creates the parent dir if
// missing. Used by Create (where the file may not exist yet);
// Restart writes directly via container.Client.WriteFile because the
// path is already in place.
func stagePolicyOnVM(ctx context.Context, c *container.Client, ab *Config, content []byte) error {
	dir := sandbox.AgentboxPolicyHostDir(ab.Name)
	if err := c.Shell(ctx, "sudo", "mkdir", "-p", dir); err != nil {
		return fmt.Errorf("mkdir policy dir: %w", err)
	}
	if err := c.WriteFile(ctx, sandbox.AgentboxPolicyHostPath(ab.Name), content, "0644"); err != nil {
		return fmt.Errorf("write policy: %w", err)
	}
	return nil
}

// Once a create request is issued, an earlier retirement cannot authorize
// another start if that request's outcome is uncertain.
func forgetChatRetirementBeforeCreation(c *Config) error {
	if !spaceenv.Native() || c.ID == "" {
		return nil
	}
	retirements := managedchat.UpgradeRetirements{Dir: spaceenv.RunRoot}
	if err := retirements.Forget(c.ID); err != nil {
		return fmt.Errorf("clear earlier chat data retirement for %s: %w", c.Name, err)
	}
	return nil
}
