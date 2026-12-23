package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/termio"
)

// The host side of Chat's Manage channels dialog (S5). Each confirmed step
// runs as the CLI command the person could type, as a child of this binary
// with the view's own authority, bound to what the dialog showed by that
// command's expect flags.

// manageStepArgv is the command a confirmed step runs in space.
func manageStepArgv(space string, s chatui.ManageStep) ([]string, error) {
	expect := func(channel bool) []string {
		out := []string{"--expect-room", s.Room, "--expect-generation", strconv.Itoa(s.Generation)}
		if channel {
			out = append(out, "--expect-channel", s.ChannelID)
		}
		if s.LiveAccess {
			out = append(out, "--expect-disk", s.Disk)
			if channel {
				out = append(out, "--expect-airc-id", s.AccessChannelID)
			}
		}
		return out
	}
	members := func() []string {
		var out []string
		for _, b := range s.Members {
			out = append(out, "--member", b)
		}
		for _, identity := range s.MemberIdentities {
			out = append(out, "--expect-selected", identity.MemberID+"/"+identity.BoxID)
		}
		if s.Coordinator != "" {
			out = append(out, "--coordinator", s.Coordinator)
		}
		return out
	}
	var argv []string
	switch s.Kind {
	case chatui.ManageCreateChannel:
		argv = append(append([]string{"chat", "channel", "create", s.Channel}, members()...), expect(false)...)
	case chatui.ManageArchive:
		argv = append([]string{"chat", "channel", "archive", s.Channel}, expect(true)...)
	case chatui.ManageRestore:
		argv = append(append([]string{"chat", "channel", "restore", s.Channel}, members()...), expect(true)...)
	case chatui.ManagePurge:
		argv = append([]string{"chat", "channel", "purge", s.Channel, "--yes"}, expect(true)...)
	case chatui.ManageEnroll:
		argv = []string{"chat", "enroll", s.Box}
		if s.LiveAccess {
			argv = append(argv, "--channel", s.Channel, "--expect-box", s.BoxID, "--expect-new-member")
			argv = append(argv, expect(true)...)
		}
	case chatui.ManageAdd:
		argv = append([]string{"chat", "channel", "add", s.Box, s.Channel}, expect(true)...)
	case chatui.ManageRemove:
		argv = append([]string{"chat", "channel", "remove", s.Box, s.Channel}, expect(true)...)
	case chatui.ManageOpen:
		argv = append([]string{"chat", "channel", "open", s.Channel, "--confirmed-access"}, expect(true)...)
	case chatui.ManageClose:
		argv = append([]string{"chat", "channel", "close", s.Channel, "--keep-joined", "--confirmed-access"}, expect(true)...)
	case chatui.ManageStart:
		// The child has no terminal, so it attaches to nothing.
		argv = []string{"box", "start", s.Box}
	case chatui.ManageDestroy:
		argv = []string{"box", "destroy", s.Box}
	case chatui.ManageCreateBox:
		argv = append(templateArgv(chatui.TemplateRequest{Box: s.Box, Template: s.Template, Account: s.Account}), "--expect-preview", s.Preview)
		if s.LiveAccess {
			argv = append(argv, "--manifest-receipt")
		}
	default:
		return nil, fmt.Errorf("unknown management step %q", s.Kind)
	}
	if s.LiveAccess && (s.Kind == chatui.ManageAdd || s.Kind == chatui.ManageRemove) {
		argv = append(argv, "--expect-member", s.MemberID, "--expect-box", s.BoxID)
	}
	return append(argv, "--space", space), nil
}

// manageStartClaim binds a Start to the launch the dialog showed, as a card's
// box start does: the worker's under-lock check refuses a box that would now
// start privileged without the dialog having said so. Like a typed start it
// names the box, not its declaration ID. The disk is that of the chat's space,
// which need not be the window's.
func manageStartClaim(target controllerTarget, s chatui.ManageStep) string {
	claim := presentClaim{Class: controller.PresentRun, Space: target.Space, DiskID: target.DiskID,
		Warning: presentWarning("box.start", nil, runTarget{Privileged: s.Privileged})}
	if len(claim.Warning) > 0 {
		claim.Class = controller.PresentConfirm
	}
	return presentEnv + "=" + claim.encode()
}

// manageDestroyClaim binds a Destroy to the box and losses the dialog
// showed, as a ⚠ Confirm chip's popup does: the worker's under-lock check
// refuses a replaced box or changed losses. It needs the window's disk.
func manageDestroyClaim(space, disk string, s chatui.ManageStep) (string, error) {
	if layout.ValidateIdentity(disk) != nil {
		return "", errors.New("destroying a box from Chat needs the host TUI window; run box destroy yourself")
	}
	claim := presentClaim{Class: controller.PresentConfirm, Space: space, DiskID: disk, BoxID: s.BoxID,
		Warning: presentWarning("box.destroy", nil, runTarget{})}
	return presentEnv + "=" + claim.encode(), nil
}

// manageOutcome classifies a finished child: a clean refusal (the user
// exit status) ran nothing; after any other failure the dialog reads the
// current state before allowing another action.
func manageOutcome(err error) string {
	var exit *exec.ExitError
	switch {
	case err == nil:
		return chatui.ManageDone
	case errors.As(err, &exit) && exit.ExitCode() == exitUser:
		return chatui.ManageRefused
	}
	return chatui.ManageUncertain
}

// runManageStepFn runs one step's command; tests replace it.
var runManageStepFn = func(ctx context.Context, argv, env []string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	c := exec.CommandContext(ctx, self, argv...)
	c.Env = append(viewChildEnv(), env...)
	stderr := &tailBuffer{limit: 4096}
	c.Stderr = stderr
	err = c.Run()
	return lastLine(strings.TrimSpace(stderr.String())), err
}

// manageRun is the dialog's Run hook: the step's command, then a fresh
// read of the facts (read) answered in the same message.
func manageRun(ctx context.Context, target controllerTarget, disk string, read func(context.Context) (*chatui.ManageSnapshot, error)) func(chatui.ManageStep) tea.Cmd {
	return func(step chatui.ManageStep) tea.Cmd {
		return func() tea.Msg {
			argv, err := manageStepArgv(target.Space, step)
			if err != nil {
				return chatui.ManageResultMsg{Step: step, State: chatui.ManageRefused, Err: err}
			}
			var env []string
			switch step.Kind {
			case chatui.ManageStart:
				env = []string{manageStartClaim(target, step), termio.WindowDiskEnv + "=" + disk}
			case chatui.ManageDestroy:
				claim, err := manageDestroyClaim(target.Space, disk, step)
				if err != nil {
					return chatui.ManageResultMsg{Step: step, State: chatui.ManageRefused, Err: err}
				}
				env = []string{claim, termio.WindowDiskEnv + "=" + disk}
			}
			var words string
			var outcome []string
			var state string
			var created manageManifestReceipt
			if step.LiveAccess && step.Kind == chatui.ManageCreateBox {
				words, created, outcome, state, err = runManageCreateStep(ctx, step, target.Space, argv)
			} else if step.LiveAccess && step.Kind == chatui.ManageEnroll {
				words, outcome, state, err = runManageEnrollmentStep(ctx, step, argv)
			} else if hasManageAccessReceipt(step) {
				words, outcome, state, err = runManageAccessStep(ctx, step, argv, env)
			} else {
				words, err = runManageStepFn(ctx, argv, env)
				state = manageOutcome(err)
			}
			msg := chatui.ManageResultMsg{Step: step, State: state, Outcome: outcome, CreatedBoxID: created.BoxID, CreatedMemberID: created.MemberID}
			if err != nil {
				if words == "" {
					words = err.Error()
				}
				msg.Err = errors.New(words)
			}
			if state != chatui.ManageRefused {
				msg.RefreshAttempted = true
				msg.Snapshot, msg.RefreshError = read(ctx)
				if step.LiveAccess && state == chatui.ManageUncertain && msg.RefreshError == nil {
					msg.Outcome, msg.RefreshError = observeManageAccessResult(step, msg.Snapshot)
				}
			}
			return msg
		}
	}
}

// templateArgv is the create of a reviewed template box: its declaration
// only (S4), so enrollment comes before its first container.
func templateArgv(r chatui.TemplateRequest) []string {
	return []string{"box", "create", r.Box, "--template", r.Template, "--account", r.Account, "--manifest-only"}
}

// runManageOutputFn runs a read-only command and returns its stdout; tests
// replace it.
var runManageOutputFn = func(ctx context.Context, argv []string) ([]byte, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	c := exec.CommandContext(ctx, self, argv...)
	c.Env = viewChildEnv()
	var stdout bytes.Buffer
	stderr := &tailBuffer{limit: 4096}
	c.Stdout, c.Stderr = &stdout, stderr
	if err := c.Run(); err != nil {
		if msg := lastLine(strings.TrimSpace(stderr.String())); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

// manageTemplates is the Templates hook: box template list --json.
func manageTemplates(ctx context.Context, space string) func() tea.Cmd {
	return func() tea.Cmd {
		return func() tea.Msg {
			out, err := runManageOutputFn(ctx, []string{"box", "template", "list", "--json", "--chat-enrollment", "--space", space})
			if err != nil {
				return chatui.TemplatesMsg{Err: err}
			}
			var names []string
			if err := json.Unmarshal(out, &names); err != nil {
				return chatui.TemplatesMsg{Err: fmt.Errorf("read the template list: %w", err)}
			}
			return chatui.TemplatesMsg{Templates: names}
		}
	}
}

// manageTemplatePreview is the Preview hook: the same create with
// --preview --json, mapped to the dialog's lines.
func manageTemplatePreview(ctx context.Context, space string) func(chatui.TemplateRequest) tea.Cmd {
	return func(r chatui.TemplateRequest) tea.Cmd {
		return func() tea.Msg {
			out, err := runManageOutputFn(ctx, append(templateArgv(r), "--preview", "--json", "--space", space))
			if err != nil {
				return chatui.TemplatePreviewMsg{Request: r, Err: err}
			}
			p, err := templatePreviewLines(out)
			return chatui.TemplatePreviewMsg{Request: r, Preview: p, Err: err}
		}
	}
}

// templatePreviewLines maps S4's preview to the dialog's lines: every
// setting with its origin, and the privileged and operator status always.
func templatePreviewLines(raw []byte) (*chatui.TemplatePreview, error) {
	var p templatePreview
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("read the preview: %w", err)
	}
	if p.Digest == "" || !p.ManifestOnly {
		return nil, errors.New("the preview is not a declaration-only create; nothing was previewed")
	}
	// origin is where the settings under S4's flag-named keys come from.
	origin := func(keys ...string) string {
		var out []string
		for _, key := range keys {
			if o, ok := p.Origins[key]; ok && !slices.Contains(out, o) {
				out = append(out, o)
			}
		}
		return strings.Join(out, ", ")
	}
	yes := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	var lines []chatui.PreviewLine
	add := func(label, value string, keys ...string) {
		lines = append(lines, chatui.PreviewLine{Label: label, Value: value, Origin: origin(keys...)})
	}
	add("Agent", p.Agent, "agent")
	if p.Model != "" || p.Origins["model"] == "override" || p.Origins["model"] == "template" {
		add("Requested model", strconv.Quote(p.Model), "model")
	}
	if p.Effort != "" || p.Origins["effort"] == "override" || p.Origins["effort"] == "template" {
		add("Requested effort", strconv.Quote(p.Effort), "effort")
	}
	add("Account", p.Account, "account")
	if p.Image != "" {
		add("Image", p.Image, "image")
	}
	access := "read-only"
	if p.Workdir.Writable {
		access = "writable"
	}
	add("Workdir", strings.TrimSpace(p.Workdir.Mode+" "+p.Workdir.Source)+" ("+access+")", "workdir", "workdir-mode")
	if cpus, memory := p.Resources.CPUs, p.Resources.Memory; cpus != "" || memory != "" {
		add("Resources", cpus+" CPU, "+memory+" memory", "cpus", "memory")
	}
	grants := func(label string, names, origins []string) {
		if len(names) == 0 {
			add(label, "none", strings.ToLower(label))
			return
		}
		for i, name := range names {
			lines = append(lines, chatui.PreviewLine{Label: label, Value: name, Origin: origins[i]})
		}
	}
	var names, origins []string
	for _, f := range p.Features {
		names, origins = append(names, f.Name), append(origins, strings.Join(f.Origins, ", "))
	}
	grants("Features", names, origins)
	names, origins = nil, nil
	for _, c := range p.Capabilities {
		names, origins = append(names, c.Name), append(origins, strings.Join(c.Origins, ", "))
	}
	grants("Capabilities", names, origins)
	for _, mt := range p.Mounts {
		if mt.Type == agentbox.MountTypeTmpfs {
			add("Mount", tmpfsMountLine(mt.SizeBytes, mt.Target), "mount")
			continue
		}
		mode := "read-write"
		if mt.ReadOnly {
			mode = "read-only"
		}
		add("Mount", mt.Source+" → "+mt.Target+" ("+mode+")", "mount")
	}
	if p.ChatFolders != nil {
		for _, move := range *p.ChatFolders {
			if move.Inode != 0 {
				add("Chat data", fmt.Sprintf("Keep the existing contents of %s in %s.", move.Folder, move.Saved), "")
			}
		}
	}
	if p.Chat != nil {
		if p.Chat.NeedsRoom {
			add("Chat", "Start managed chat first")
		} else {
			add("Chat", "Enroll in room "+p.Chat.Room)
			add("Invitation", p.Chat.Invitation)
		}
	}
	add("Network", p.Network.Mode, "unconfined-network")
	for _, e := range p.Network.Egress {
		var hosts []string
		for _, ep := range e.Endpoints {
			h := ep.Host
			if len(ep.Ports) > 0 {
				var ports []string
				for _, n := range ep.Ports {
					ports = append(ports, strconv.Itoa(n))
				}
				h += ":" + strings.Join(ports, ",")
			}
			if ep.AllowEncodedSlash {
				h += " (encoded slashes allowed)"
			}
			hosts = append(hosts, h)
		}
		value := strings.Join(hosts, " ")
		if e.Policy != "" {
			value = e.Policy + ": " + value
		}
		if len(e.Binaries) > 0 {
			value += " (by " + strings.Join(e.Binaries, ", ") + ")"
		}
		lines = append(lines, chatui.PreviewLine{Label: "Egress", Value: value, Origin: e.Capability})
	}
	for _, entry := range p.Triggers {
		action, err := json.Marshal(entry)
		if err != nil {
			return nil, fmt.Errorf("show trigger %q: %w", entry.Name, err)
		}
		add("Trigger", string(action), "triggers")
	}
	if len(p.Triggers) > 0 {
		add("Trigger authority", standingTriggerGrant)
	}
	add("Space operator", yes(p.Operator), "operator")
	add("Privileged", yes(p.Privileged), "privileged")
	if p.OpenShellHelper != nil {
		add("OpenShell helper", string(*p.OpenShellHelper), "openshell-helper")
	}
	add("Role", p.Role, "role")
	if len(p.AgentExtraArgs) != 0 {
		add("Agent arguments", fmt.Sprintf("%q", p.AgentExtraArgs), "agent-extra-args")
	}
	if p.Template.Variant != "" {
		add("Variant", p.Template.Variant)
	}
	for _, choice := range p.Template.Skipped {
		add("Skipped "+choice.label(), choice.Reason)
	}
	for _, warning := range p.Warnings {
		add("Warning", warning)
	}
	return &chatui.TemplatePreview{Digest: p.Digest, Lines: lines, AutomaticEnrollment: p.Chat != nil, ChatEligible: slices.ContainsFunc(p.Features, func(feature templatePreviewFeature) bool {
		return feature.Name == "yolo.chat.skill"
	})}, nil
}

// manageRoles reads each declared box role for the Team view.
func manageRoles(ctx context.Context, space string) func(chatui.RolesRequest) tea.Cmd {
	return func(req chatui.RolesRequest) tea.Cmd {
		return func() tea.Msg {
			roles := map[string]string{}
			for _, box := range req.Boxes {
				out, err := runManageOutputFn(ctx, []string{"box", "role", "show", box, "--json", "--space", space})
				if err != nil {
					return chatui.RolesMsg{Request: req, Err: err}
				}
				var r struct {
					Role string `json:"role"`
				}
				if err := json.Unmarshal(out, &r); err != nil {
					return chatui.RolesMsg{Request: req, Err: fmt.Errorf("read %s's role: %w", box, err)}
				}
				if r.Role == "" {
					roles[box] = "no role"
				} else {
					roles[box] = "role " + r.Role
				}
			}
			return chatui.RolesMsg{Request: req, Roles: roles}
		}
	}
}
