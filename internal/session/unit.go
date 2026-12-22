package session

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"github.com/leogr/yoloctl/internal/vmservice"
	"gopkg.in/yaml.v3"
)

// Management of the holder's supervised service inside the
// space VM, following the yoloctl-port-* pattern (internal/port).

// UnitSpec describes one holder unit to start.
type UnitSpec struct {
	Agentbox string
	Argv     []string // agent command and args

	Term       string // optional; holder defaults apply
	Cols, Rows int    // optional initial PTY size
	RingBytes  int    // optional ring size override
	// TitleTemplate is the EXPANDED box title template for the holder's
	// OSC 0/1/2 rewrite (ExpandBoxTitleTemplate's output). Optional:
	// empty keeps the holder's default "<agentbox>: <title>". Passed as
	// one argv element through the guest service adapter.
	TitleTemplate string
	// TitleStrip is the agent icon the holder strips from the front of
	// agent titles (ExpandBoxTitleTemplate's strip). Optional.
	TitleStrip      string
	HostIntegration bool
	BrowserMount    bool
	ImagePasteMount bool
	HostWorkdir     string // canonical host path; empty for ephemeral boxes
	// Run is the box container run the holder serves; zero when unknown.
	Run RunIdentity
	// LaunchToken, when set, is written into the holder's marker and
	// tombstone so the controller can tell which launch they belong to.
	LaunchToken    string
	LaunchPolicy   string
	Tracked        bool
	PiResumeSpace  string
	CodexListener  *CodexResumeListener
	ModelSelection *ModelSelection
	// StartMain starts the session as the box's main process (route M-b).
	StartMain bool
	// MarkMain marks a privileged box's session as its main session.
	MarkMain bool
	// MainRecord and MainRecordSHA256 name a main start's selected
	// generation (its record.json and the verified record's hash), for the
	// holder's exit-status fallback.
	MainRecord       string
	MainRecordSHA256 string
}

// StartHolderUnit starts the session holder for spec.Agentbox as a
// supervised service on the VM. The fixed unit name is the
// double-spawn guard: both supervisors refuse to start a second
// service with the same name while one is active, so two concurrent
// run/attach calls cannot race two holders (and so two agents) into the
// same box.
//
// Holders never restart automatically. An automatic restart would spawn a
// fresh agent next to the orphaned one — openshell-sandbox has no
// reattach API (spike F2). Holder death must surface as "session lost",
// never self-heal into a duplicate agent.
func StartHolderUnit(ctx context.Context, c *container.Client, spec UnitSpec) error {
	args, err := holderUnitArgs(spec)
	if err != nil {
		return err
	}
	env := []string{"HOME=/root"}
	if spaceenv.Native() {
		env = append(env, spaceenv.ContextEnv+"="+spaceenv.ContextPath)
	}
	return vmservice.Start(ctx, c, vmservice.Unit{Name: UnitName(spec.Agentbox), Description: fmt.Sprintf("yoloctl agent session %s", spec.Agentbox), Args: args, Env: env})
}

// holderUnitArgs is the holder unit's command line for spec.
func holderUnitArgs(spec UnitSpec) ([]string, error) {
	if len(spec.Argv) == 0 {
		return nil, fmt.Errorf("session: holder unit for %s needs an agent argv", spec.Agentbox)
	}
	args := []string{VMBinaryPath, "session-hold", spec.Agentbox}
	if spec.Term != "" {
		args = append(args, "--term", spec.Term)
	}
	if spec.Cols > 0 && spec.Rows > 0 {
		args = append(args, "--cols", fmt.Sprint(spec.Cols), "--rows", fmt.Sprint(spec.Rows))
	}
	if spec.RingBytes > 0 {
		args = append(args, "--ring-bytes", fmt.Sprint(spec.RingBytes))
	}
	if spec.TitleTemplate != "" {
		args = append(args, "--title-template", spec.TitleTemplate)
	}
	if spec.TitleStrip != "" {
		args = append(args, "--title-strip", spec.TitleStrip)
	}
	if spec.LaunchToken != "" {
		if !ValidLaunchToken(spec.LaunchToken) {
			return nil, fmt.Errorf("session: holder unit for %s has an invalid launch token", spec.Agentbox)
		}
		args = append(args, "--launch-token", spec.LaunchToken)
	}
	if !ValidLaunchPolicy(spec.LaunchPolicy, spec.Tracked) {
		return nil, fmt.Errorf("session: holder unit for %s has invalid launch policy evidence", spec.Agentbox)
	}
	if spec.LaunchPolicy != "" {
		args = append(args, "--launch-policy", spec.LaunchPolicy, "--tracked="+fmt.Sprint(spec.Tracked))
	}
	if spec.CodexListener != nil {
		listener, err := json.Marshal(spec.CodexListener)
		if err != nil {
			return nil, err
		}
		args = append(args, "--codex-resume-listener", string(listener))
	}
	if spec.PiResumeSpace != "" {
		args = append(args, "--pi-resume-space", spec.PiResumeSpace)
	}
	if spec.ModelSelection != nil {
		raw, err := json.Marshal(spec.ModelSelection)
		if err != nil {
			return nil, err
		}
		args = append(args, "--model-selection", string(raw))
	}
	if spec.StartMain && spec.MarkMain {
		return nil, fmt.Errorf("session: holder unit for %s has two start modes", spec.Agentbox)
	}
	if spec.StartMain {
		args = append(args, "--start-main")
	}
	if spec.MarkMain {
		args = append(args, "--mark-main")
	}
	if spec.MainRecord != "" || spec.MainRecordSHA256 != "" {
		if !spec.StartMain || !filepath.IsAbs(spec.MainRecord) || filepath.Clean(spec.MainRecord) != spec.MainRecord || !validSHA256Hex(spec.MainRecordSHA256) {
			return nil, fmt.Errorf("session: holder unit for %s has an invalid main record", spec.Agentbox)
		}
		args = append(args, "--main-record", spec.MainRecord, "--main-record-sha256", spec.MainRecordSHA256)
	}
	if spec.HostIntegration {
		args = append(args, "--host-integration")
		if spec.BrowserMount {
			args = append(args, "--browser-mount")
		}
		if spec.ImagePasteMount {
			args = append(args, "--image-paste-mount")
		}
		if spec.HostWorkdir != "" {
			args = append(args, "--host-workdir", spec.HostWorkdir)
		}
		if spec.Run != (RunIdentity{}) {
			if !spec.Run.Valid() {
				return nil, fmt.Errorf("session: holder unit for %s has an invalid container run", spec.Agentbox)
			}
			args = append(args, "--run-container", spec.Run.ContainerID, "--run-pid", fmt.Sprint(spec.Run.PID), "--run-started", spec.Run.StartedAt)
		}
	}
	args = append(args, "--")
	return append(args, spec.Argv...), nil
}

// StopHolderUnit stops the holder unit, idempotently: a unit that is
// already gone is success. Per spike F1 this leaves the agent running —
// agent termination is the container stop that lifecycle commands
// perform alongside.
func StopHolderUnit(ctx context.Context, c *container.Client, agentbox string) error {
	return vmservice.Stop(ctx, c, UnitName(agentbox))
}

// HolderUnitActive reports whether the holder unit is active (the
// session is live). An unavailable probe reads as "not active". A subsequent
// start still goes through the supervisor's authoritative fixed-name exclusion.
func HolderUnitActive(ctx context.Context, c *container.Client, agentbox string) bool {
	out, err := vmservice.State(ctx, c, UnitName(agentbox))
	if err != nil {
		return false
	}
	state := strings.TrimSpace(out)
	return state == "active" || state == "activating"
}

// HolderUnitState reports whether the holder unit is active, and an error
// when the probe cannot tell: a transport or service-manager failure, or a
// state it does not know. Conversation-identity decisions use it instead of
// HolderUnitActive, whose unavailable probe reads as "not active".
func HolderUnitState(ctx context.Context, c *container.Client, agentbox string) (bool, error) {
	out, err := vmservice.State(ctx, c, UnitName(agentbox))
	if err != nil {
		return false, fmt.Errorf("probe session holder of %s: %w", agentbox, err)
	}
	switch state := strings.TrimSpace(out); state {
	case "active", "activating", "reloading", "deactivating":
		return true, nil
	case "inactive", "failed", "unknown":
		return false, nil
	default:
		return false, fmt.Errorf("probe session holder of %s: unknown unit state %q", agentbox, state)
	}
}

// ProbeVMMarker reads the agentbox's session marker off the VM: present
// reports whether it exists, and err is set when existence or contents could
// not be established (a failed probe, or an unreadable or malformed marker),
// never folded into "absent".
func ProbeVMMarker(ctx context.Context, c *container.Client, agentbox string) (m Marker, present bool, err error) {
	out, err := c.ShellOutputQuiet(ctx, "sudo", "sh", "-c", `if [ -e "$1" ]; then echo present; cat -- "$1"; else echo absent; fi`, "sh", MarkerPath(agentbox))
	if err != nil {
		return m, false, fmt.Errorf("probe session marker of %s: %w", agentbox, err)
	}
	head, body, _ := strings.Cut(out, "\n")
	switch head {
	case "absent":
		return m, false, nil
	case "present":
	default:
		return m, false, fmt.Errorf("probe session marker of %s: unexpected answer", agentbox)
	}
	if err := yaml.Unmarshal([]byte(body), &m); err != nil || m.Identity() == "" {
		return m, true, fmt.Errorf("session marker of %s is unreadable or malformed", agentbox)
	}
	return m, true, nil
}

// ReadVMMarker reads and parses the agentbox's session marker off the VM.
// ok is false when there is none or it cannot be read or parsed.
func ReadVMMarker(ctx context.Context, c *container.Client, agentbox string) (Marker, bool) {
	var m Marker
	out, err := c.ShellOutputQuiet(ctx, "sudo", "cat", MarkerPath(agentbox))
	if err != nil {
		return m, false
	}
	if err := yaml.Unmarshal([]byte(out), &m); err != nil {
		return m, false
	}
	return m, true
}

// ReadVMTombstone reads and parses the agentbox's tombstone off the VM.
// ok is false when there is none (or it can't be read/parsed). Quiet probe:
// no tombstone is the common case and cat's complaint about it is not for
// the user.
// ReadVMRefusal reads the holder's startup refusal record in the VM; false
// when it is absent or not a strict record.
func ReadVMRefusal(ctx context.Context, c *container.Client, agentbox string) (Refusal, bool) {
	var r Refusal
	out, err := c.ShellOutputQuiet(ctx, "sudo", "cat", RefusalPath(agentbox))
	if err != nil || strictyaml.Decode([]byte(out), &r) != nil || r.Reason == "" {
		return Refusal{}, false
	}
	return r, true
}

func ReadVMTombstone(ctx context.Context, c *container.Client, agentbox string) (Tombstone, bool) {
	var ts Tombstone
	out, err := c.ShellOutputQuiet(ctx, "sudo", "cat", TombstonePath(agentbox))
	if err != nil {
		return ts, false
	}
	if err := yaml.Unmarshal([]byte(out), &ts); err != nil {
		return ts, false
	}
	return ts, true
}

// ReadVMRecordedExit reads the tombstone only when it records both the exit
// status and its time (a missing or null field is no evidence of either).
func ReadVMRecordedExit(ctx context.Context, c *container.Client, agentbox string) (Tombstone, bool) {
	var raw struct {
		ExitCode        *int            `yaml:"exit_code"`
		ExitedAt        *time.Time      `yaml:"exited_at"`
		LaunchToken     string          `yaml:"launch_token"`
		PiResumeRefusal PiResumeRefusal `yaml:"pi_resume_refusal"`
	}
	out, err := c.ShellOutputQuiet(ctx, "sudo", "cat", TombstonePath(agentbox))
	if err != nil || yaml.Unmarshal([]byte(out), &raw) != nil || raw.ExitCode == nil || raw.ExitedAt == nil || raw.ExitedAt.IsZero() {
		return Tombstone{}, false
	}
	return Tombstone{
		ExitCode: *raw.ExitCode, ExitedAt: *raw.ExitedAt, LaunchToken: raw.LaunchToken,
		PiResumeRefusal: raw.PiResumeRefusal,
	}, true
}

func validSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
