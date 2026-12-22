package agentbox

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"slices"
	"strconv"

	"github.com/leogr/yoloctl/internal/boxendpoint"
	"github.com/leogr/yoloctl/internal/resources"
	"github.com/leogr/yoloctl/internal/trigger"
)

// Cause names one independent reason for replacing a container. Its key is
// stable across the actual-state and requested-change comparisons.
type Cause struct{ Key, Reason string }

type ModeSwitch string

const (
	ModeUnchanged ModeSwitch = ""
	ModeEnterTeam ModeSwitch = "enter-team"
	ModeLeaveTeam ModeSwitch = "leave-team"
)

// RequestedChange is the work the set or edit itself asks for.
type RequestedChange struct {
	Role        bool
	Replacement []Cause
	Restart     bool
	Mode        ModeSwitch
	NextSession bool
	Triggers    bool
	Ports       bool // edited port forwards
	previous    *Config
	observed    *ActualState
	drift       DiffPlan
}

// ExpectedActual describes the create-only properties and policy that follow
// from a declaration. It is only an input for comparing two declarations.
// Chat endpoint and incarnation are allocated when an actual container is
// created; the requested chat binding comparison uses DeclaresChat separately.
func ExpectedActual(c *Config) (ActualState, error) {
	declared := *c
	declared.chat, declared.chatLayout = nil, ""
	c = &declared
	image, _, err := ResolvedImage(c)
	if err != nil {
		return ActualState{}, err
	}
	memory, err := resources.BoxMemory(c.Resources.Memory)
	if err != nil {
		return ActualState{}, err
	}
	if _, err := resources.CPUQuota(c.Resources.CPUs); err != nil {
		return ActualState{}, err
	}
	cpus := c.Resources.CPUs
	if cpus == "" {
		cpus = "0"
	}
	operator, err := OperatorEnabled(c)
	if err != nil {
		return ActualState{}, err
	}
	labels, err := EncodeLabels(c.Labels())
	if err != nil {
		return ActualState{}, err
	}
	policy, err := composePolicyWithChatProjection(c, true)
	if err != nil {
		return ActualState{}, err
	}
	actual := ActualState{
		Exists: true, Image: image, CPUs: cpus, Memory: strconv.FormatInt(memory, 10),
		WorkloadPoolKnown: true, WorkloadPool: true,
		ReadOnlyWD: !c.WorkdirWritable(), WorkdirSource: c.WorkdirSource(), WorkdirDest: c.Workdir.ContainerPath(),
		UnconfinedNetwork: c.UnconfinedNetwork, OperatorEnabled: operator,
		Runtime: RuntimeEvidence{Mode: RuntimeModeConfined},
		Mounts:  slices.Clone(c.Mounts), Labels: labels, Account: DecodeLabels(labels).Account,
		SkillMountsKnown: true, BrowserMountKnown: true, BrowserMountCurrent: true, BrowserMountVerified: true,
		PolicyContent: policy, PortForwards: slices.Clone(c.Ports),
		ManagedEnvKeys: append([]string{}, managedEnvKeys(c.Env)...), Env: []string{},
	}
	if c.Privileged {
		actual.Runtime = RuntimeEvidence{Mode: RuntimeModePrivileged, AnyPrivileged: true, Launcher: boxendpoint.Launcher, Protocol: boxendpoint.ProtocolVersion}
	}
	for _, key := range actual.ManagedEnvKeys {
		actual.Env = append(actual.Env, fmt.Sprintf("%s=%s", key, c.Env[key].Literal))
	}
	// The runtime discloses only non-secret managed keys and their literals.
	// The secret mapping digest is already in Config.Labels.
	for _, mount := range boxSkillMounts(c, operator) {
		actual.SkillMounts = append(actual.SkillMounts, Mount{Source: mount.Source, Target: mount.Destination, ReadOnly: mount.ReadOnly})
	}
	if c.RequiresCodexRequirements() {
		selected, err := CodexProjectionMountSelected(c)
		if err != nil {
			return ActualState{}, err
		}
		if selected {
			actual.Env = append(actual.Env, codexProjectionEnabled)
		}
	}
	data, err := ResolveDataMounts(c)
	if err != nil {
		return ActualState{}, err
	}
	if len(data) != 0 {
		storage, err := dataStorage(c)
		if err != nil {
			return ActualState{}, err
		}
		actual.DataMounts, err = dataMountsForDisk(c.Name, storage.Disk, data)
		if err != nil {
			return ActualState{}, err
		}
	}
	return actual, nil
}

// requestedContainerChange compares the two declarations using the same cause
// checks as Diff. The requested chat cause comes from the effective feature
// boolean, independent of the allocated room identity or its absence.
func requestedContainerChange(old, next *Config) (RequestedChange, error) {
	before, err := DeclaresChat(old)
	if err != nil {
		return RequestedChange{}, err
	}
	after, err := DeclaresChat(next)
	if err != nil {
		return RequestedChange{}, err
	}
	actual, err := ExpectedActual(old)
	if err != nil {
		return RequestedChange{}, err
	}
	image, _, err := ResolvedImage(next)
	if err != nil {
		return RequestedChange{}, err
	}
	proposed := *next
	proposed.chat, proposed.chatLayout = nil, ""
	policy, err := composePolicyWithChatProjection(&proposed, true)
	if err != nil {
		return RequestedChange{}, err
	}
	// A Config used by an inspector may carry a private projection. Leave that
	// actual-state observation with the inspector and compare declarations here.
	causes := recreateCauses(&proposed, actual, image, false)
	if before != after {
		causes = append([]Cause{{Key: "chat", Reason: "managed chat bindings changed; explicit box recreate required"}}, causes...)
	}
	add, remove := portForwardDiff(next.Ports, old.Ports)
	return RequestedChange{
		Replacement: causes,
		Restart:     !bytes.Equal(policy, actual.PolicyContent),
		NextSession: !slices.Equal(old.AgentExtraArgs, next.AgentExtraArgs) || !slices.Equal(old.SessionCommand, next.SessionCommand) ||
			old.SessionDefault() != next.SessionDefault() || old.Model != next.Model || old.Effort != next.Effort,
		Ports:    len(add)+len(remove) != 0,
		Triggers: !slices.EqualFunc(old.Triggers, next.Triggers, func(a, b trigger.Entry) bool { return reflect.DeepEqual(a, b) }),
	}, nil
}

// PlanChange compares declarations and the installed role. The caller reads the
// prompt record only for an explicit role selection and clears Role for other
// requests, so a pending role cannot be applied incidentally.
func PlanChange(old, next *Config, installed PromptRecord) (RequestedChange, error) {
	change, err := requestedContainerChange(old, next)
	if err != nil {
		return change, err
	}
	change.previous = old
	change.Role = Mode(next) != "" && (!installed.MatchesRole(next) || installed.Version == "")
	change.Mode = TeamModeChange(old, next)
	return change, nil
}

// TeamModeChange is shared by change planning, previews and effect scopes.
// Agentless declarations have no mode; only real team agents enter the team.
func TeamModeChange(old, next *Config) ModeSwitch {
	oldTeam, nextTeam := Mode(old) == ModeTeam, Mode(next) == ModeTeam
	switch {
	case !oldTeam && nextTeam:
		return ModeEnterTeam
	case oldTeam && !nextTeam:
		return ModeLeaveTeam
	default:
		return ModeUnchanged
	}
}

func (r RequestedChange) RuntimeChange() bool {
	return r.Role || len(r.Replacement) != 0 || r.Restart || r.Ports
}

func (r RequestedChange) HasCause(key string) bool {
	return causeReason(r.Replacement, key) != ""
}

type requestedChangeKey struct{}

// ObserveRuntime records the actual state and drift read under the space and
// box locks before saving, including before any membership transition.
func (r *RequestedChange) ObserveRuntime(actual ActualState, drift DiffPlan) {
	r.observed, r.drift = &actual, drift
}

// AllowsChatReplacement is confined to a request whose prior allocation was
// observed in sync and whose own changes authorize new chat bindings.
func (r RequestedChange) AllowsChatReplacement() bool {
	return r.observed != nil && r.observed.Exists && !r.drift.NeedsRecreate && (r.HasCause("chat") || r.Mode != ModeUnchanged)
}

func WithRequestedChange(ctx context.Context, change RequestedChange) context.Context {
	return context.WithValue(ctx, requestedChangeKey{}, change)
}

// RequestedChangeFrom reports a set or edit's limited authorization to apply
// changes. Explicit reconcile and creation have their own authority.
func RequestedChangeFrom(ctx context.Context) (RequestedChange, bool) {
	change, ok := ctx.Value(requestedChangeKey{}).(RequestedChange)
	return change, ok
}

// RequestedRecreateError names the remedy for drift which existed before this
// declaration change. Check the VM program set before recommending replacement.
func RequestedRecreateError(c *Config, reason string) error {
	if err := DamagedProgramSet(c.Space); err != nil {
		return err
	}
	return &RequestedRecreateRequired{Box: c.Name, Space: c.Space, Reason: reason}
}

type RequestedRecreateRequired struct{ Box, Space, Reason string }

func (e *RequestedRecreateRequired) Error() string {
	return fmt.Sprintf("box %s needs recreation (%s): yoloctl box recreate %s --space %s", e.Box, e.Reason, e.Box, e.Space)
}

// PrivilegeModeChange is the same explicit-recreation refusal used by the
// runtime guard and the requested-change planner.
type PrivilegeModeChange struct {
	Box, Space string
	Privileged bool
}

func (e *PrivilegeModeChange) Error() string {
	from, to, host := "confined", "privileged", " on the host"
	if !e.Privileged {
		from, to, host = to, from, ""
	}
	return fmt.Sprintf("box %s would change from a %s to a %s launch; only an explicit `yoloctl box recreate %s --space %s`%s changes the launch mode", e.Box, from, to, e.Box, e.Space, host)
}

// TeamSwitchRecreateError refuses a combined team switch and a change whose
// application needs separate explicit recreation consent. This depends on the
// requested causes, before any membership or runtime outcome is considered.
func (r RequestedChange) TeamSwitchRecreateError(c *Config) error {
	privilege, secret := r.HasCause("privilege"), r.HasCause("secret")
	if r.Mode == ModeUnchanged || (!privilege && !secret) {
		return nil
	}
	if err := DamagedProgramSet(c.Space); err != nil {
		return err
	}
	setting, command := "secret mappings", fmt.Sprintf("yoloctl box edit %s --space %s", c.Name, c.Space)
	if privilege && secret {
		setting = "privilege and secret mappings"
	} else if privilege {
		setting = "privilege"
		command = fmt.Sprintf("yoloctl box set %s --privileged=%t --space %s", c.Name, c.Privileged, c.Space)
	}
	if secret && r.Mode == ModeEnterTeam && r.previous != nil && !r.previous.HasAgent() {
		// An agentless declaration cannot carry secret mappings. Save them
		// together with a real agent and account before entering team mode.
		return fmt.Errorf("box %s: first use %s to select the intended account and a real agent in solo mode "+
			"(remove yolo.team from features, use a profile that does not require yolo.team, and list yolo.chat.skill explicitly if already enrolled) with the requested %s, "+
			"then run yoloctl box recreate %s --space %s, then repeat the team switch with the intended agent profile and features",
			c.Name, command, setting, c.Name, c.Space)
	}
	return fmt.Errorf("box %s: change %s alone first with %s, then run yoloctl box recreate %s --space %s, then repeat the team switch", c.Name, setting, command, c.Name, c.Space)
}

func (r RequestedChange) ExplicitRecreateError(c *Config) error {
	if r.HasCause("privilege") {
		if err := DamagedProgramSet(c.Space); err != nil {
			return err
		}
		return &PrivilegeModeChange{Box: c.Name, Space: c.Space, Privileged: c.Privileged}
	}
	if r.HasCause("secret") {
		if err := DamagedProgramSet(c.Space); err != nil {
			return err
		}
		return &SecretInjectionChange{Box: c.Name, Space: c.Space}
	}
	return nil
}
