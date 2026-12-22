package boxstate

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

type Depth string

const (
	RuntimeSummary Depth = "runtime_summary"
	// RuntimeInventory is an authoritative lifecycle snapshot. It fails when
	// runtime cannot be listed and omits session probes (cleanup stops holders).
	RuntimeInventory Depth = "runtime_inventory"
	FullDiff         Depth = "full_diff"
)

type DeclarationState string

const (
	DeclarationMissing  DeclarationState = "missing"
	DeclarationDeclared DeclarationState = "declared"
	DeclarationInvalid  DeclarationState = "invalid"
)

type RuntimeState string

const (
	RuntimeUnknown     RuntimeState = "unknown"
	RuntimeUnavailable RuntimeState = "unavailable"
	RuntimeMissing     RuntimeState = "missing"
	RuntimeStopped     RuntimeState = "stopped"
	RuntimeRunning     RuntimeState = "running"
	RuntimeOrphaned    RuntimeState = "orphaned"
)

type SessionState string

const (
	SessionUnknown SessionState = "unknown"
	SessionNone    SessionState = "none"
	SessionRunning SessionState = "running"
	SessionExited  SessionState = "exited"
	SessionLost    SessionState = "lost"
)

// SessionBuild reports whether a running session's holder speaks this exact
// build and terminal core, as its own stats handshake answers. Views of this
// build cannot attach to an "other" session until its box is restarted.
type SessionBuild string

const (
	SessionBuildCurrent SessionBuild = "current"
	SessionBuildOther   SessionBuild = "other"
	SessionBuildUnknown SessionBuild = "unknown"
)

type DriftState string

const (
	DriftUnknown       DriftState = "unknown"
	DriftInSync        DriftState = "in_sync"
	DriftNeedsCreate   DriftState = "needs_create"
	DriftNeedsRecreate DriftState = "needs_recreate"
	DriftNeedsRestart  DriftState = "needs_restart"
	DriftLiveOnly      DriftState = "live_only"
	DriftError         DriftState = "error"
)

type DisplayState string

const (
	DisplayConfigured  DisplayState = "configured"
	DisplayStopped     DisplayState = "stopped"
	DisplayRunning     DisplayState = "running"
	DisplayExited      DisplayState = "exited"
	DisplayLost        DisplayState = "lost"
	DisplayUnavailable DisplayState = "unavailable"
	DisplayDrifted     DisplayState = "drifted"
	DisplayOrphaned    DisplayState = "orphaned"
	DisplayInvalid     DisplayState = "invalid"
)

type ReasonCode string

const (
	ReasonDeclarationInvalid ReasonCode = "declaration_invalid"
	ReasonSchemaOne          ReasonCode = "box_schema_one"
	ReasonRuntimeUnavailable ReasonCode = "runtime_unavailable"
	ReasonRuntimeProbeFailed ReasonCode = "runtime_probe_failed"
	ReasonContainerMissing   ReasonCode = "container_missing"
	ReasonContainerStopped   ReasonCode = "container_stopped"
	ReasonContainerRunning   ReasonCode = "container_running"
	ReasonRuntimeOrphaned    ReasonCode = "runtime_orphaned"
	ReasonSessionRunning     ReasonCode = "session_running"
	ReasonSessionExited      ReasonCode = "session_exited"
	ReasonSessionLost        ReasonCode = "session_lost"
	ReasonDriftNeedsCreate   ReasonCode = "drift_needs_create"
	ReasonDriftNeedsRecreate ReasonCode = "drift_needs_recreate"
	ReasonAllocationRecreate ReasonCode = "allocation_recreate"
	ReasonDriftNeedsRestart  ReasonCode = "drift_needs_restart"
	ReasonDriftLiveOnly      ReasonCode = "drift_live_only"
	ReasonDriftError         ReasonCode = "drift_error"
	// The box was created before the session launcher (or runs the old
	// upstream runtime): a warning, never drift or a refusal (directive 56).
	ReasonLauncherRecreate ReasonCode = "launcher_recreate"
	ReasonHelperRecreate   ReasonCode = "openshell_helper_recreate"
	// A running privileged box whose endpoint predates the main-session
	// request.
	ReasonMainSessionRestart ReasonCode = "main_session_restart"
	// This VM's copy of the box programs is damaged, and the box has a reason
	// that only a new container resolves: its create or recreate cannot work.
	// The message names the space recreation.
	ReasonProgramSetDamaged ReasonCode = "program_set_damaged"
	ReasonModelDiffers      ReasonCode = agentsession.ReasonModelDiffers
	ReasonModelDrift        ReasonCode = agentsession.ReasonModelDrift
)

type Reason struct {
	Code    ReasonCode `json:"code"`
	Message string     `json:"message,omitempty"`
}

type SessionInfo struct {
	State SessionState `json:"state"`
	// Build and Holder are set only for a running session probed beside its
	// holder. Holder names that holder incarnation from the marker it wrote
	// at startup, empty when unreadable.
	Build    SessionBuild `json:"build,omitempty"`
	Holder   string       `json:"holder,omitempty"`
	ExitCode int          `json:"exit_code,omitempty"`
	ExitedAt time.Time    `json:"exited_at,omitempty"`
	// LaunchToken is the launch correlation token in the running holder's
	// marker, empty when tokenless or unread. It binds the session to a
	// conversation record; it is not shown.
	LaunchToken string `json:"-"`
	// LaunchPolicy and Tracked come from the matching ready holder, independent
	// of the declaration. An empty policy means the launch mode is unavailable.
	LaunchPolicy string `json:"launch_policy,omitempty"`
	Tracked      bool   `json:"tracked,omitempty"`
	// ModelSelection comes from the marker for the matching ready holder.
	ModelSelection    *session.ModelSelection `json:"-"`
	modelStatsSession string
	launchRun         session.RunIdentity
	launchRunMatched  bool
}

type Box struct {
	Space       string           `json:"space"`
	Name        string           `json:"name"`
	State       DisplayState     `json:"state"`
	Declaration DeclarationState `json:"declaration"`
	Runtime     RuntimeState     `json:"runtime"`
	Session     SessionInfo      `json:"session"`
	// Conversation is the agent's conversation identity (internal/agentsession),
	// resolved natively beside the records; nil for agentless boxes or when
	// the view does not probe sessions.
	Conversation *agentsession.Status `json:"conversation,omitempty"`
	Drift        DriftState           `json:"drift"`
	Reasons      []Reason             `json:"reasons,omitempty"`
	// PromptText is the box's startup instructions version and state.
	PromptText PromptText `json:"prompt_text"`

	Config      *agentbox.Config     `json:"-"`
	ModelNotice string               `json:"model_notice,omitempty"`
	ConfigError string               `json:"config_error,omitempty"`
	Container   *container.Container `json:"-"`
	RuntimeText string               `json:"runtime_status,omitempty"`
	DiffPlan    *agentbox.DiffPlan   `json:"-"`
	// ResolvedPolicy is the policy used for the current drift comparison.
	ResolvedPolicy []byte `json:"-"`
	DriftError     string `json:"drift_error,omitempty"`
	// LegacyRuntime: the container runs the pre-native runtime and is never
	// started or restarted again; recreation is its only route to a new run.
	// Set from the launcher read, with its launcher_recreate reason.
	LegacyRuntime bool `json:"-"`
	// programSetDamage asks, once for every box of the resolution, whether
	// this VM's copy of the box programs is damaged. Nil asks nothing.
	programSetDamage func() error
}

type Resolver struct {
	// LoadDeclaration is set only by explicit upgrade inventory. Other reads use agentbox.Load.
	LoadDeclaration func(space, name string) (*agentbox.Config, error)
	ListSpaces      func(context.Context) ([]vmhost.Instance, error)
	ListContainers  func(context.Context, string) ([]container.Container, error)
	ProbeSession    func(context.Context, string, string, bool) SessionInfo
	InspectActual   func(context.Context, *agentbox.Config) (agentbox.ActualState, error)
	ComposePolicy   func(*agentbox.Config) ([]byte, error)
	ResolvedImage   func(*agentbox.Config) (string, bool, error)
	// Conversation describes a declared agent box's conversation identity.
	// Nil skips it.
	Conversation func(context.Context, Box) *agentsession.Status
	// HolderStats samples the build and identity of a known running holder.
	HolderStats func(context.Context, string) (SessionBuild, session.Stats)
	// HolderRun reads the current exact container run for mode-aware markers.
	HolderRun func(context.Context, string, string) session.RunIdentity
	// Launcher reads how a box's container takes a managed session. Nil
	// skips it; a failed read adds nothing (it is a warning only).
	Launcher func(ctx context.Context, space, name string) (agentbox.LauncherSupport, error)
	// ProgramSetDamage returns the refusal for a damaged copy of this VM's box
	// programs, or nil. A resolution asks it at most once, and only for a box
	// that needs a new container. Nil skips it.
	ProgramSetDamage func(space string) error
	// Each, when set, receives every box of the per-box pass as soon as its
	// own resolution ends, in resolution order and on the read's context, so
	// a caller can add a per-box read before a later slow box uses that
	// context up. It is not called for boxes the pass never reached.
	Each func(ctx context.Context, b Box)
	// PromptTextVersion is the prompt text version this controller embeds. Nil
	// leaves the current version unknown.
	PromptTextVersion func(string) string
}

func NewResolver() Resolver {
	return Resolver{
		ListSpaces: func(ctx context.Context) ([]vmhost.Instance, error) {
			return vmhost.New().List(ctx)
		},
		ListContainers: func(ctx context.Context, space string) ([]container.Container, error) {
			return container.New(space).List(ctx, agentbox.LabelAgentbox)
		},
		ProbeSession: func(ctx context.Context, space, name string, running bool) SessionInfo {
			c := container.New(space)
			info := ProbeSession(ctx, c, name, running)
			// Only a native worker beside the holders can ask them; a remote
			// probe would need a bridge per session.
			if info.State == SessionRunning && spaceenv.Native() {
				probeHolderMarker(ctx, c, name, &info)
			}
			return info
		},
		HolderStats: readHolderStats,
		HolderRun:   readHolderRun,
		Conversation: func(ctx context.Context, b Box) *agentsession.Status {
			// Records live on the native disk; only a worker can read them.
			if !spaceenv.Native() || b.Config == nil || !b.Config.HasAgent() {
				return nil
			}
			profile, err := agentprofile.LookupForBox(b.Config.Agent)
			if err != nil {
				policy := b.Config.SessionDefault()
				if policy == "" {
					policy = "keep (not set)"
				}
				return &agentsession.Status{Provider: b.Config.Agent, Policy: policy, Note: "agent profile unavailable: " + err.Error()}
			}
			run := container.Run{ID: b.Session.launchRun.ContainerID, StartedAt: b.Session.launchRun.StartedAt, PID: b.Session.launchRun.PID}
			if run.ID == "" && b.Container != nil {
				run.ID = b.Container.ID
			}
			ctx = agentsession.WithSelectionRun(ctx, run)
			return agentsession.DescribeLaunchContext(ctx, b.Config, profile, b.Session.State == SessionRunning || b.Session.State == SessionUnknown && b.Runtime != RuntimeStopped && b.Runtime != RuntimeMissing, b.Session.LaunchToken, b.Session.LaunchPolicy, b.Session.Tracked, b.Session.ModelSelection)
		},
		Launcher: func(ctx context.Context, space, name string) (agentbox.LauncherSupport, error) {
			// Only a native worker can read the box's runtime record.
			if !spaceenv.Native() {
				return agentbox.LauncherSupport{}, nil
			}
			c := container.New(space)
			d, err := c.Inspect(ctx, name)
			if err != nil {
				return agentbox.LauncherSupport{}, err
			}
			return agentbox.BoxLauncher(ctx, c, name, d)
		},
		InspectActual: func(ctx context.Context, cfg *agentbox.Config) (agentbox.ActualState, error) {
			return agentbox.LiveInspector{Client: container.New(cfg.Space)}.Inspect(ctx, cfg)
		},
		ResolvedImage:     agentbox.ResolvedImage,
		ProgramSetDamage:  agentbox.DamagedProgramSet,
		PromptTextVersion: agentbox.PromptTextVersion,
	}
}

func (r Resolver) ResolveAll(ctx context.Context, depth Depth) ([]Box, error) {
	spaces, err := spaceconfig.List()
	if err != nil {
		return nil, err
	}
	var out []Box
	for _, space := range spaces {
		boxes, err := r.ResolveSpace(ctx, space, depth)
		if err != nil {
			return nil, err
		}
		out = append(out, boxes...)
	}
	sortBoxes(out)
	return out, nil
}

func (r Resolver) ResolveOne(ctx context.Context, space, name string, depth Depth) (Box, error) {
	boxes, err := r.ResolveNamed(ctx, space, []string{name}, depth)
	if err != nil {
		return Box{}, err
	}
	return boxes[0], nil
}

// ResolveNamed resolves only the named boxes of space. The space's
// declarations and containers are listed once, as for ResolveSpace; the
// per-box session probe, drift and conversation run for those identities
// alone, so each result equals that box's ResolveSpace entry. The results
// follow names, one per distinct name; a name with neither a declaration nor
// a container is reported missing.
// When ctx ends during a FullDiff read, the boxes finished before then keep
// their results and every other existing container reports a drift error, so
// a caller's deadline yields a partial result, never a wrong one.
func (r Resolver) ResolveNamed(ctx context.Context, space string, names []string, depth Depth) ([]Box, error) {
	want := make(map[string]bool, len(names))
	for _, name := range names {
		want[name] = true
	}
	boxes, err := r.resolveSpace(ctx, space, depth, func(name string) bool { return want[name] })
	if err != nil {
		return nil, err
	}
	byName := make(map[string]Box, len(boxes))
	for _, b := range boxes {
		byName[b.Name] = b
	}
	out := make([]Box, 0, len(want))
	for _, name := range names {
		if !want[name] {
			continue // a repeated name
		}
		want[name] = false
		b, ok := byName[name]
		if !ok {
			b = Box{
				Space:       space,
				Name:        name,
				State:       DisplayConfigured,
				Declaration: DeclarationMissing,
				Runtime:     RuntimeMissing,
				Session:     SessionInfo{State: SessionUnknown},
				Drift:       DriftUnknown,
				PromptText:  PromptText{Status: PromptTextInapplicable},
			}
		}
		out = append(out, b)
	}
	return out, nil
}

func (r Resolver) ResolveSpace(ctx context.Context, space string, depth Depth) ([]Box, error) {
	return r.resolveSpace(ctx, space, depth, func(string) bool { return true })
}

// resolveSpace resolves the boxes whose names selected accepts and returns
// only those: per-box probes, drift and conversations never run for others.
func (r Resolver) resolveSpace(ctx context.Context, space string, depth Depth, selected func(string) bool) ([]Box, error) {
	if r.ListSpaces == nil || r.ListContainers == nil || r.ProbeSession == nil ||
		r.InspectActual == nil {
		def := NewResolver()
		if r.ListSpaces == nil {
			r.ListSpaces = def.ListSpaces
		}
		if r.ListContainers == nil {
			r.ListContainers = def.ListContainers
		}
		if r.ProbeSession == nil {
			r.ProbeSession = def.ProbeSession
		}
		if r.InspectActual == nil {
			r.InspectActual = def.InspectActual
		}
	}

	all, byName, err := declaredBoxes(space, r.LoadDeclaration)
	if err != nil {
		return nil, err
	}
	currentPromptText := r.PromptTextVersion
	if currentPromptText == nil {
		currentPromptText = agentbox.PromptTextVersion
	}
	// Unselected boxes are dropped before any per-box work.
	var boxes []Box
	for _, b := range all {
		if selected(b.Name) {
			byName[b.Name] = len(boxes)
			boxes = append(boxes, b)
		} else {
			delete(byName, b.Name)
		}
	}
	running, status, err := r.spaceRunning(ctx, space)
	if err != nil || !running {
		if depth == RuntimeInventory {
			if err != nil {
				return nil, fmt.Errorf("inspect space runtime: %w", err)
			}
			return nil, fmt.Errorf("space runtime unavailable (%s)", status)
		}
		msg := status
		if err != nil {
			msg = err.Error()
		}
		for i := range boxes {
			if boxes[i].Declaration == DeclarationInvalid {
				boxes[i].PromptText = classifyPromptText(boxes[i], currentPromptText)
				boxes[i].State = deriveDisplay(boxes[i])
				continue
			}
			boxes[i].Runtime = RuntimeUnavailable
			boxes[i].Session.State = SessionUnknown
			boxes[i].Drift = DriftUnknown
			boxes[i].Reasons = append(boxes[i].Reasons, Reason{Code: ReasonRuntimeUnavailable, Message: msg})
			boxes[i].PromptText = classifyPromptText(boxes[i], currentPromptText)
			boxes[i].State = deriveDisplay(boxes[i])
		}
		sortBoxes(boxes)
		return boxes, nil
	}

	containers, err := r.ListContainers(ctx, space)
	if err != nil {
		if depth == RuntimeInventory {
			return nil, fmt.Errorf("list runtime containers: %w", err)
		}
		for i := range boxes {
			if boxes[i].Declaration != DeclarationInvalid {
				boxes[i].Runtime = RuntimeUnavailable
				boxes[i].Reasons = append(boxes[i].Reasons, Reason{Code: ReasonRuntimeProbeFailed, Message: err.Error()})
			}
			boxes[i].PromptText = classifyPromptText(boxes[i], currentPromptText)
			boxes[i].State = deriveDisplay(boxes[i])
		}
		sortBoxes(boxes)
		return boxes, nil
	}
	for _, ctr := range containers {
		name := ctr.Name
		if !selected(name) {
			continue
		}
		running := ContainerRunning(ctr.Status)
		if idx, ok := byName[name]; ok {
			b := &boxes[idx]
			b.Container = cloneContainer(ctr)
			b.RuntimeText = ctr.Status
			if running {
				b.Runtime = RuntimeRunning
				b.Reasons = append(b.Reasons, Reason{Code: ReasonContainerRunning})
			} else {
				b.Runtime = RuntimeStopped
				b.Reasons = append(b.Reasons, Reason{Code: ReasonContainerStopped, Message: ctr.Status})
			}
			if depth != RuntimeInventory {
				b.Session = r.ProbeSession(ctx, space, name, running)
			}
			addSessionReason(b)
			continue
		}
		b := Box{
			Space:       space,
			Name:        name,
			Declaration: DeclarationMissing,
			Runtime:     RuntimeOrphaned,
			Session:     SessionInfo{State: SessionUnknown},
			Drift:       DriftUnknown,
			Container:   cloneContainer(ctr),
			RuntimeText: ctr.Status,
			Reasons: []Reason{{
				Code:    ReasonRuntimeOrphaned,
				Message: "runtime container has no agentbox declaration",
			}},
		}
		if depth != RuntimeInventory {
			b.Session = r.ProbeSession(ctx, space, name, running)
		}
		addSessionReason(&b)
		b.State = deriveDisplay(b)
		byName[name] = len(boxes)
		boxes = append(boxes, b)
	}

	var damage func() error
	if r.ProgramSetDamage != nil {
		damage = sync.OnceValue(func() error { return r.ProgramSetDamage(space) })
	}
	for i := range boxes {
		b := &boxes[i]
		b.programSetDamage = damage
		if b.Declaration == DeclarationDeclared && b.Runtime == RuntimeUnknown {
			b.Runtime = RuntimeMissing
			b.Session.State = SessionNone
			b.Reasons = append(b.Reasons, Reason{Code: ReasonContainerMissing})
		}
		if depth == FullDiff {
			r.resolveDrift(ctx, b)
		}
		if depth != RuntimeInventory && !defersInventoryDetails(ctx) && r.Conversation != nil && b.Config != nil {
			b.Conversation = r.Conversation(ctx, *b)
		}
		if depth != RuntimeInventory && r.Launcher != nil && b.Declaration == DeclarationDeclared && (b.Runtime == RuntimeRunning || b.Runtime == RuntimeStopped) {
			if support, err := r.Launcher(ctx, space, b.Name); err == nil {
				switch {
				case support.NeedsRecreate || support.RuntimeNeedsRecreate:
					b.Reasons = append(b.Reasons, Reason{Code: ReasonLauncherRecreate, Message: agentbox.RecreateWarning(space, b.Name)})
					b.LegacyRuntime = support.LegacyRuntime
				case support.NeedsRestart:
					b.Reasons = append(b.Reasons, Reason{Code: ReasonMainSessionRestart, Message: agentbox.RestartWarning(space, b.Name)})
				}
			}
		}
		b.addProgramSetDamage()
		b.PromptText = classifyPromptText(*b, currentPromptText)
		if depth == FullDiff {
			incompleteAtDeadline(ctx, b)
		}
		b.State = deriveDisplay(*b)
		if r.Each != nil {
			r.Each(ctx, *b)
		}
	}
	sortBoxes(boxes)
	return boxes, nil
}

// incompleteAtDeadline reports an existing container's drift as an error when
// the context ended while its evidence was read: a later step (the launcher
// check) may have failed on the expired context without saying so. A partial
// read therefore never shows such a box as resolved; boxes finished before the
// deadline keep their results, and unreadable evidence decides nothing.
func incompleteAtDeadline(ctx context.Context, b *Box) {
	err := ctx.Err()
	if err == nil || b.Declaration != DeclarationDeclared || (b.Runtime != RuntimeRunning && b.Runtime != RuntimeStopped) ||
		b.Drift == DriftError || b.Drift == DriftUnknown {
		return
	}
	b.Drift = DriftError
	b.DriftError = err.Error()
	b.DiffPlan = nil
	b.Reasons = append(b.Reasons, Reason{Code: ReasonDriftError, Message: b.DriftError})
}

func declaredBoxes(space string, load func(string, string) (*agentbox.Config, error)) ([]Box, map[string]int, error) {
	if load == nil {
		load = agentbox.Load
	}
	names, err := agentbox.ListNames(space)
	if err != nil {
		return nil, nil, err
	}
	boxes := make([]Box, 0, len(names))
	byName := make(map[string]int, len(names))
	for _, name := range names {
		b := Box{
			Space:       space,
			Name:        name,
			Declaration: DeclarationDeclared,
			Runtime:     RuntimeUnknown,
			Session:     SessionInfo{State: SessionUnknown},
			Drift:       DriftUnknown,
		}
		cfg, err := load(space, name)
		if err == nil {
			err = agentbox.ValidateCacheDeclaration(cfg)
		}
		if err != nil {
			b.Declaration = DeclarationInvalid
			b.ConfigError = err.Error()
			code := ReasonDeclarationInvalid
			if errors.Is(err, agentbox.ErrSchemaOne) {
				code = ReasonSchemaOne
			}
			b.Reasons = append(b.Reasons, Reason{Code: code, Message: err.Error()})
		} else {
			b.Config = cfg
		}
		b.State = deriveDisplay(b)
		byName[name] = len(boxes)
		boxes = append(boxes, b)
	}
	return boxes, byName, nil
}

func (r Resolver) spaceRunning(ctx context.Context, space string) (bool, string, error) {
	instances, err := r.ListSpaces(ctx)
	if err != nil {
		return false, "", err
	}
	for _, inst := range instances {
		if inst.Name == space {
			if inst.Status == "Running" {
				return true, inst.Status, nil
			}
			return false, inst.Status, nil
		}
	}
	return false, "missing", nil
}

func (r Resolver) resolveDrift(ctx context.Context, b *Box) {
	if b.Declaration != DeclarationDeclared || b.Config == nil {
		return
	}
	if b.Runtime == RuntimeUnavailable {
		b.Drift = DriftUnknown
		return
	}
	if b.Runtime == RuntimeMissing {
		b.Drift = DriftNeedsCreate
		b.Reasons = append(b.Reasons, Reason{Code: ReasonDriftNeedsCreate})
		return
	}
	actual, err := r.InspectActual(ctx, b.Config)
	if err != nil {
		b.Drift = DriftError
		b.DriftError = err.Error()
		b.Reasons = append(b.Reasons, Reason{Code: ReasonDriftError, Message: err.Error()})
		return
	}
	var policy []byte
	if r.ComposePolicy == nil {
		policy, err = agentbox.ComposePolicyForContainer(b.Config, actual)
	} else {
		policy, err = r.ComposePolicy(b.Config)
	}
	if err != nil {
		b.Drift = DriftError
		b.DriftError = err.Error()
		b.Reasons = append(b.Reasons, Reason{Code: ReasonDriftError, Message: err.Error()})
		return
	}
	b.ResolvedPolicy = policy
	desiredImage, _, err := r.ResolvedImage(b.Config)
	if err != nil {
		b.Drift = DriftError
		b.DriftError = err.Error()
		b.Reasons = append(b.Reasons, Reason{Code: ReasonDriftError, Message: err.Error()})
		return
	}
	plan := agentbox.Diff(b.Config, actual, desiredImage, policy)
	b.DiffPlan = &plan
	if plan.AllocationRecreateReason != "" {
		b.Reasons = append(b.Reasons, Reason{Code: ReasonAllocationRecreate, Message: plan.AllocationRecreateReason})
	}
	switch {
	case plan.NeedsCreate:
		b.Drift = DriftNeedsCreate
		b.Reasons = append(b.Reasons, Reason{Code: ReasonDriftNeedsCreate, Message: plan.CreateReason})
	case plan.NeedsRecreate:
		b.Drift = DriftNeedsRecreate
		b.Reasons = append(b.Reasons, Reason{Code: ReasonDriftNeedsRecreate, Message: plan.RecreateReason})
	case plan.NeedsRestart:
		b.Drift = DriftNeedsRestart
		b.Reasons = append(b.Reasons, Reason{Code: ReasonDriftNeedsRestart, Message: plan.RestartReason})
	case len(plan.PortForwardsToAdd) > 0 || len(plan.PortForwardsToRemove) > 0:
		b.Drift = DriftLiveOnly
		b.Reasons = append(b.Reasons, Reason{Code: ReasonDriftLiveOnly})
	default:
		b.Drift = DriftInSync
	}
}

func ProbeSession(ctx context.Context, c *container.Client, name string, containerRunning bool) SessionInfo {
	if session.HolderUnitActive(ctx, c, name) {
		return SessionInfo{State: SessionRunning}
	}
	if ts, ok := session.ReadVMTombstone(ctx, c, name); ok {
		return SessionInfo{State: SessionExited, ExitCode: ts.ExitCode, ExitedAt: ts.ExitedAt}
	}
	// A marker without a holder: on a running box a session still stopping
	// or one that does not stop its box; on a stopped box a holder lost
	// while the box stopped with its session (stop-box).
	if c.ShellQuiet(ctx, "sudo", "test", "-f", session.MarkerPath(name)) == nil {
		return SessionInfo{State: SessionLost}
	}
	return SessionInfo{State: SessionNone}
}

// ProbeHolder identifies a running session's holder: whether it speaks this
// build and core, asked through the read-only stats handshake that admits no
// viewer, and its incarnation from its marker ("" when unreadable).
func ProbeHolder(ctx context.Context, c *container.Client, name string) (SessionBuild, string) {
	var info SessionInfo
	probeHolderMarker(ctx, c, name, &info)
	return info.Build, info.Holder
}

// probeHolderMarker reads the marker now and the stats handshake now or in
// the optional per-view pass. The handshake binds selection to a ready holder.
func probeHolderMarker(ctx context.Context, c *container.Client, name string, info *SessionInfo) {
	if m, ok := session.ReadVMMarker(ctx, c, name); ok {
		info.setMarker(m)
	}
	info.Build = SessionBuildUnknown
	if !defersInventoryDetails(ctx) {
		if info.LaunchPolicy != "" {
			info.matchHolderRun(readCurrentHolderRun(ctx, c, name))
		}
		info.acceptHolderStats(readHolderStats(ctx, name))
	}
}

// setMarker copies private marker evidence before completing the ready-holder check.
func (info *SessionInfo) setMarker(m session.Marker) {
	info.Holder, info.LaunchToken = m.Identity(), m.LaunchToken
	info.ModelSelection, info.modelStatsSession = m.ModelSelection, m.ModelStatsSession
	info.LaunchPolicy, info.Tracked, info.launchRun = m.LaunchPolicy, m.Tracked, m.Run
}

// VerifyMarker applies the inventory holder proof to a marker obtained by a
// caller that retains probe errors, such as box session.
func VerifyMarker(ctx context.Context, c *container.Client, name string, marker session.Marker) SessionInfo {
	info := SessionInfo{State: SessionRunning, Build: SessionBuildUnknown}
	info.setMarker(marker)
	if marker.LaunchPolicy != "" {
		info.matchHolderRun(readCurrentHolderRun(ctx, c, name))
	}
	if marker.ModelStatsSession != "" || marker.LaunchPolicy != "" {
		info.acceptHolderStats(readHolderStats(ctx, name))
	}
	return info
}

func (info *SessionInfo) acceptHolderStats(build SessionBuild, stats session.Stats) {
	if build != "" {
		info.Build = build
	}
	matched := build == SessionBuildCurrent && stats.Session != "" && stats.Session == info.modelStatsSession
	// An explicit other-build answer proves the holder answered, even
	// though its stats counters cannot be read with this build. Legacy
	// markers predate mode and run evidence; retain their token association.
	// New markers must match the run as well.
	if build == SessionBuildOther && info.State == SessionRunning &&
		info.modelStatsSession != "" && (stats.Session == "" || stats.Session == info.modelStatsSession) &&
		(info.LaunchPolicy == "" || info.launchRunMatched) && info.Holder != "" &&
		session.ValidLaunchToken(info.LaunchToken) && session.ValidLaunchPolicy(info.LaunchPolicy, info.Tracked) {
		info.ModelSelection = nil
		return
	}
	if !matched || !session.ValidLaunchPolicy(info.LaunchPolicy, info.Tracked) ||
		info.LaunchPolicy != "" && (!info.launchRunMatched || info.Holder == "" || !session.ValidLaunchToken(info.LaunchToken)) {
		info.ModelSelection = nil
		// Older tracked records can still be attributed by their matching token
		// when their marker predates the independent stats digest. For a marker
		// carrying a digest or launch mode, failed verification proves no binding.
		if info.modelStatsSession != "" || info.LaunchPolicy != "" {
			info.LaunchToken = ""
		}
		info.LaunchPolicy, info.Tracked = "", false
	}
}

func readHolderRun(ctx context.Context, space, name string) session.RunIdentity {
	return readCurrentHolderRun(ctx, container.New(space), name)
}

func readCurrentHolderRun(ctx context.Context, c *container.Client, name string) session.RunIdentity {
	d, err := c.Inspect(ctx, name)
	if err != nil || d == nil || !d.Running || d.AmbiguousTaskStateObserved {
		return session.RunIdentity{}
	}
	return session.RunIdentity{ContainerID: d.ID, PID: d.PID, StartedAt: d.StartedAt}
}

func (info *SessionInfo) matchHolderRun(current session.RunIdentity) {
	old := info.launchRun
	info.launchRunMatched = old.Valid() && current.Valid() && old.ContainerID == current.ContainerID &&
		old.StartedAt == current.StartedAt && old.PID == current.PID
}

// sessionBuild classifies a stats handshake: only the holder's explicit
// answer decides current or other; a failure to ask stays unknown.
func sessionBuild(err error) SessionBuild {
	switch {
	case err == nil:
		return SessionBuildCurrent
	case errors.Is(err, session.ErrBuildMismatch):
		return SessionBuildOther
	default:
		return SessionBuildUnknown
	}
}

func addSessionReason(b *Box) {
	switch b.Session.State {
	case SessionRunning:
		b.Reasons = append(b.Reasons, Reason{Code: ReasonSessionRunning})
	case SessionExited:
		b.Reasons = append(b.Reasons, Reason{Code: ReasonSessionExited})
	case SessionLost:
		b.Reasons = append(b.Reasons, Reason{Code: ReasonSessionLost})
	}
}

func deriveDisplay(b Box) DisplayState {
	switch {
	case b.Declaration == DeclarationInvalid:
		return DisplayInvalid
	case b.Runtime == RuntimeOrphaned:
		return DisplayOrphaned
	case b.Runtime == RuntimeUnavailable:
		return DisplayUnavailable
	case b.Drift == DriftNeedsRecreate || b.Drift == DriftNeedsRestart ||
		b.Drift == DriftLiveOnly || b.Drift == DriftError:
		return DisplayDrifted
	// The container decides first: a box that is not running is stopped,
	// whatever session files exist; its last exit or lost session is shown
	// beside it (stop-box).
	case b.Runtime == RuntimeStopped:
		return DisplayStopped
	case b.Session.State == SessionLost:
		return DisplayLost
	case b.Session.State == SessionExited:
		return DisplayExited
	case b.Runtime == RuntimeRunning:
		return DisplayRunning
	default:
		return DisplayConfigured
	}
}

func ContainerRunning(status string) bool {
	s := strings.TrimSpace(strings.ToLower(status))
	return strings.HasPrefix(s, "up") || s == "running"
}

func cloneContainer(c container.Container) *container.Container {
	clone := c
	return &clone
}

func sortBoxes(boxes []Box) {
	sort.Slice(boxes, func(i, j int) bool {
		if boxes[i].Space != boxes[j].Space {
			return boxes[i].Space < boxes[j].Space
		}
		return boxes[i].Name < boxes[j].Name
	})
}

// ModelComparisonReasons are appended only when projecting a public view.
// They do not enter reconciliation or lifecycle decision inputs.
func ModelComparisonReasons(st *agentsession.Status) []Reason {
	var reasons []Reason
	for _, reason := range st.Comparisons() {
		reasons = append(reasons, Reason{Code: ReasonCode(reason.Code), Message: reason.Message})
	}
	return reasons
}

func (b Box) ViewReasons() []Reason {
	reasons := slices.Clone(b.Reasons)
	for _, reason := range ModelComparisonReasons(b.Conversation) {
		if !slices.ContainsFunc(reasons, func(r Reason) bool { return r.Code == reason.Code }) {
			reasons = append(reasons, reason)
		}
	}
	return reasons
}

func ReasonSummary(reasons []Reason) string {
	if len(reasons) == 0 {
		return ""
	}
	for _, r := range reasons {
		if r.Message != "" {
			return r.Message
		}
	}
	return fmt.Sprint(reasons[0].Code)
}

// ProgramSetDamage is the resolution's answer whether this VM's copy of the box
// programs is damaged, asked at most once for all its boxes: the refusal that
// names the space recreation, or nil, also when the resolution asks nothing.
func (b Box) ProgramSetDamage() error {
	if b.programSetDamage == nil {
		return nil
	}
	return b.programSetDamage()
}

// needsNewContainer reports a reason that only a new container resolves.
func (b Box) needsNewContainer() bool {
	return slices.ContainsFunc(b.Reasons, func(r Reason) bool {
		switch r.Code {
		case ReasonDriftNeedsCreate, ReasonDriftNeedsRecreate, ReasonLauncherRecreate, ReasonHelperRecreate:
			return true
		}
		return false
	})
}

// addProgramSetDamage adds program_set_damaged to a box that needs a new
// container when this VM's copy of the box programs is damaged. The drift
// state, the plan and the other reasons stay.
func (b *Box) addProgramSetDamage() {
	if !b.needsNewContainer() || ProgramSetDamageMessage(b.Reasons) != "" {
		return
	}
	if err := b.ProgramSetDamage(); err != nil {
		b.Reasons = append(b.Reasons, Reason{Code: ReasonProgramSetDamaged, Message: err.Error()})
	}
}

// ProgramSetDamageMessage is the program_set_damaged reason's sentence, or "".
func ProgramSetDamageMessage(reasons []Reason) string {
	for _, r := range reasons {
		if r.Code == ReasonProgramSetDamaged {
			return r.Message
		}
	}
	return ""
}
