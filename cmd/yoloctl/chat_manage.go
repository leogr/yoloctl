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
		return out
	}
	members := func() []string {
		var out []string
		for _, b := range s.Members {
			out = append(out, "--member", b)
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
	case chatui.ManageRecreate:
		argv = []string{"chat", "enroll", s.Box, "--recreate"}
	case chatui.ManageAdd:
		argv = append([]string{"chat", "channel", "add", s.Box, s.Channel}, expect(true)...)
	case chatui.ManageRemove:
		argv = append([]string{"chat", "channel", "remove", s.Box, s.Channel}, expect(true)...)
	case chatui.ManageStart:
		argv = []string{"box", "start", s.Box, "--no-attach"}
	case chatui.ManageDestroy:
		argv = []string{"box", "destroy", s.Box}
	case chatui.ManageCreateBox:
		argv = append(templateArgv(chatui.TemplateRequest{Box: s.Box, Template: s.Template, Account: s.Account}), "--expect-preview", s.Preview)
	default:
		return nil, fmt.Errorf("unknown management step %q", s.Kind)
	}
	return append(argv, "--space", space), nil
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
// exit status) ran nothing; any other failure may have had an effect, so
// its outcome is unknown and the dialog reads the facts before anything
// else.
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
func manageRun(ctx context.Context, space, disk string, read func(context.Context) (*chatui.ManageSnapshot, error)) func(chatui.ManageStep) tea.Cmd {
	return func(step chatui.ManageStep) tea.Cmd {
		return func() tea.Msg {
			argv, err := manageStepArgv(space, step)
			if err != nil {
				return chatui.ManageResultMsg{Step: step, State: chatui.ManageRefused, Err: err}
			}
			var env []string
			if step.Kind == chatui.ManageDestroy {
				claim, err := manageDestroyClaim(space, disk, step)
				if err != nil {
					return chatui.ManageResultMsg{Step: step, State: chatui.ManageRefused, Err: err}
				}
				env = []string{claim, termio.WindowDiskEnv + "=" + disk}
			}
			words, err := runManageStepFn(ctx, argv, env)
			msg := chatui.ManageResultMsg{Step: step, State: manageOutcome(err)}
			if err != nil {
				if words == "" {
					words = err.Error()
				}
				msg.Err = errors.New(words)
			}
			if snap, rerr := read(ctx); rerr == nil {
				msg.Snapshot = snap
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
			out, err := runManageOutputFn(ctx, []string{"box", "template", "list", "--json", "--space", space})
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

// managePreviewJSON is the part of S4's preview JSON the dialog shows. On
// replay onto S4 it gives way to S4's own DTO (sol, 2026-12-02).
type managePreviewJSON struct {
	Digest       string `json:"preview_digest"`
	ManifestOnly bool   `json:"manifest_only"`
	Agent        string `json:"agent"`
	Account      string `json:"account"`
	Image        string `json:"image"`
	Workdir      struct {
		Mode     string `json:"mode"`
		Source   string `json:"source"`
		Writable bool   `json:"writable"`
	} `json:"workdir"`
	Resources struct {
		CPUs   json.RawMessage `json:"cpus"`
		Memory json.RawMessage `json:"memory"`
	} `json:"resources"`
	Features     []previewGrant `json:"features"`
	Capabilities []previewGrant `json:"capabilities"`
	Mounts       []struct {
		Source   string `json:"source"`
		Target   string `json:"target"`
		ReadOnly bool   `json:"read_only"`
	} `json:"mounts"`
	Network struct {
		Mode   string `json:"mode"`
		Egress []struct {
			Capability string `json:"capability"`
			Policy     string `json:"policy"`
			Endpoints  []struct {
				Host              string `json:"host"`
				Ports             []int  `json:"ports"`
				AllowEncodedSlash bool   `json:"allow_encoded_slash"`
			} `json:"endpoints"`
			Binaries []string `json:"binaries"`
		} `json:"egress"`
	} `json:"network"`
	Operator   bool `json:"operator"`
	Privileged bool `json:"privileged"`
	Skill      struct {
		NoTeamSkill     bool `json:"no_team_skill"`
		NoDefaultPrompt bool `json:"no_default_prompt"`
	} `json:"skill"`
	Role struct {
		Mode     string `json:"mode"`
		Snapshot *struct {
			Source string `json:"source"`
			Digest string `json:"digest"`
		} `json:"snapshot"`
	} `json:"role"`
	Origins map[string]json.RawMessage `json:"origins"`
}

type previewGrant struct {
	Name    string   `json:"name"`
	Origins []string `json:"origins"`
}

// templatePreviewLines maps S4's preview to the dialog's lines: every
// setting with its origin, and the privileged and operator status always.
func templatePreviewLines(raw []byte) (*chatui.TemplatePreview, error) {
	var p managePreviewJSON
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
			v, ok := p.Origins[key]
			if !ok {
				continue
			}
			var s string
			var list []string
			switch {
			case json.Unmarshal(v, &s) == nil:
				list = []string{s}
			case json.Unmarshal(v, &list) == nil:
			default:
				list = []string{strings.Trim(string(v), `"`)}
			}
			for _, o := range list {
				if !slices.Contains(out, o) {
					out = append(out, o)
				}
			}
		}
		return strings.Join(out, ", ")
	}
	plain := func(v json.RawMessage) string { return strings.Trim(strings.TrimSpace(string(v)), `"`) }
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
	add("Account", p.Account, "account")
	if p.Image != "" {
		add("Image", p.Image, "image")
	}
	access := "read-only"
	if p.Workdir.Writable {
		access = "writable"
	}
	add("Workdir", strings.TrimSpace(p.Workdir.Mode+" "+p.Workdir.Source)+" ("+access+")", "workdir", "workdir-mode")
	if cpus, memory := plain(p.Resources.CPUs), plain(p.Resources.Memory); cpus != "" || memory != "" {
		add("Resources", cpus+" CPU, "+memory+" memory", "cpus", "memory")
	}
	grants := func(label string, list []previewGrant) {
		if len(list) == 0 {
			add(label, "none", strings.ToLower(label))
			return
		}
		for _, g := range list {
			lines = append(lines, chatui.PreviewLine{Label: label, Value: g.Name, Origin: strings.Join(g.Origins, ", ")})
		}
	}
	grants("Features", p.Features)
	grants("Capabilities", p.Capabilities)
	for _, mt := range p.Mounts {
		mode := "read-write"
		if mt.ReadOnly {
			mode = "read-only"
		}
		add("Mount", mt.Source+" → "+mt.Target+" ("+mode+")", "mount")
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
	add("Space operator", yes(p.Operator), "operator")
	add("Privileged", yes(p.Privileged), "privileged")
	add("Team skill", yes(!p.Skill.NoTeamSkill), "no-team-skill")
	add("Default prompt", yes(!p.Skill.NoDefaultPrompt), "no-default-prompt")
	role := p.Role.Mode
	if s := p.Role.Snapshot; s != nil {
		role = strings.TrimSpace(role + " " + s.Source + " (" + shortBoxID(s.Digest) + ")")
	}
	add("Role", role, "role")
	return &chatui.TemplatePreview{Digest: p.Digest, Lines: lines}, nil
}

// manageRoleShow is the part of S4's `box role show --json` the Team shows.
type manageRoleShow struct {
	Assignment *struct {
		Source string `json:"source"`
		Digest string `json:"digest"`
	} `json:"assignment"`
	Default *struct {
		Source string `json:"source"`
		Digest string `json:"digest"`
	} `json:"default_role"`
}

// manageRoles is the Roles hook: each box's role in channel, the channel's
// assignment or, labelled, the box's default.
func manageRoles(ctx context.Context, space string) func(chatui.RolesRequest) tea.Cmd {
	return func(req chatui.RolesRequest) tea.Cmd {
		channel := req.Channel
		return func() tea.Msg {
			roles := map[string]string{}
			for _, box := range req.Boxes {
				out, err := runManageOutputFn(ctx, []string{"box", "role", "show", box, "--channel", channel, "--json", "--space", space})
				if err != nil {
					return chatui.RolesMsg{Request: req, Err: err}
				}
				var r manageRoleShow
				if err := json.Unmarshal(out, &r); err != nil {
					return chatui.RolesMsg{Request: req, Err: fmt.Errorf("read %s's role: %w", box, err)}
				}
				switch {
				case r.Assignment != nil:
					roles[box] = "role " + r.Assignment.Source
				case r.Default != nil:
					roles[box] = "role " + r.Default.Source + " (box default)"
				default:
					roles[box] = "no role"
				}
			}
			return chatui.RolesMsg{Request: req, Roles: roles}
		}
	}
}
