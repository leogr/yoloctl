// Package accountstate administers native state inside the owning space VM.
package accountstate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path"
	"strings"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmbinary"
)

// GuestAction is the private VM-root action of the yoloctl companion that
// serves one account-storage request (ServeGuest).
const GuestAction = "account-state"

const statusLineStash = "yoloctl-statusline.json"

// Private selected-command seams. A host reaches the space's installed
// companion through the shared VM adapter and sudo; a native process is
// already VM root and starts its own running build directly
// (selfGuestCommand, Linux only), even when the installed one was replaced
// since it started.
var (
	accountStateCommand = vmhost.ShellCommand
	nativeGuestCommand  = selfGuestCommand
)

type Request struct {
	Action  string `json:"action"`
	Account string `json:"account,omitempty"`
	Agent   string `json:"agent,omitempty"`
	Path    string `json:"path,omitempty"`
	Data    []byte `json:"data,omitempty"`
	Mount   string `json:"mount"`
	Root    string `json:"root"`
	ID      string `json:"id"`
	UUID    string `json:"uuid"`
	UID     int    `json:"uid"`
	GID     int    `json:"gid"`
}
type AuthFinding struct {
	Source  string `json:"source"`
	Outcome string `json:"outcome"`
}

type AuthStatusSpec struct {
	Format      string `json:"format"`
	ProfilesDir string `json:"profiles_dir,omitempty"`
}

type Result struct {
	Auth    []AuthFinding `json:"auth,omitempty"`
	UUID    string        `json:"uuid"`
	Present bool          `json:"present"`
	Leaves  []string      `json:"leaves"`
	// Outcome of statusline (enabled/restored/removed/unchanged/absent), or
	// resume-file (present/absent). An empty resume-file result is not absence.
	Outcome             string               `json:"outcome,omitempty"`
	StatusLineFileError *StatusLineFileError `json:"status_line_file_error,omitempty"`
}

// StatusLine is the Data of a statusline action: set Command as the
// statusLine of the JSON settings file at Path (Enable), or restore the one
// it replaced. The file's contents never leave the VM.
type StatusLine struct {
	Enable  bool   `json:"enable"`
	Command string `json:"command"`
}

// StatusLineFileError reports a repairable observation-file refusal without
// sending a path or any file contents from the guest.
type StatusLineFileError struct {
	Saved        bool   `json:"saved,omitempty"`
	EditSettings bool   `json:"edit_settings,omitempty"` // a backup refusal whose repair edits settings
	Reason       string `json:"reason"`
	Repair       string `json:"repair"`
}

func (e *StatusLineFileError) Error() string { return e.Reason + "; " + e.Repair }

func (e *StatusLineFileError) FilePath(settings string) string {
	if e.Saved {
		return path.Join(path.Dir(settings), statusLineStash)
	}
	return settings
}

func Execute(ctx context.Context, space string, req Request) (Result, error) {
	var result Result
	cfg, err := spaceconfig.Load(space)
	if err != nil {
		return result, err
	}
	if req.Account != "" {
		if err := layout.ValidateName("account", req.Account); err != nil {
			return result, err
		}
	}
	if req.Agent != "" {
		if err := layout.ValidateName("agent", req.Agent); err != nil {
			return result, err
		}
	}
	if req.Path != "" && (path.IsAbs(req.Path) || path.Clean(req.Path) != req.Path || req.Path == ".." || strings.HasPrefix(req.Path, "../")) {
		return result, fmt.Errorf("invalid native-state relative path")
	}
	uid, gid := spaceenv.Identity()
	return ExecuteForDisk(ctx, space, cfg.AccountDiskID, cfg.AccountDiskUUID, uid, gid, req)
}

// ExecuteForDisk is the boot-time storage entry point. It does not need to
// read declarations from a filesystem which has not yet been mounted.
// Disk identity comes only from trusted host bootstrap, never a box request.
func ExecuteForDisk(ctx context.Context, space, id, uuid string, uid, gid int, req Request) (Result, error) {
	var result Result
	if _, err := layout.AccountDiskDir(id); err != nil {
		return result, err
	}
	if err := layout.ValidateExistingSpaceName(space); err != nil {
		return result, err
	}
	if req.Account != "" {
		if err := layout.ValidateName("account", req.Account); err != nil {
			return result, err
		}
	}
	if req.Agent != "" {
		if err := layout.ValidateName("agent", req.Agent); err != nil {
			return result, err
		}
	}
	if req.Path != "" && (path.IsAbs(req.Path) || path.Clean(req.Path) != req.Path || req.Path == ".." || strings.HasPrefix(req.Path, "../")) {
		return result, fmt.Errorf("invalid native-state relative path")
	}
	req.ID, req.UUID = id, uuid
	req.Mount = layout.AccountDiskMount(req.ID)
	req.Root, _ = layout.AccountStateRoot()
	req.UID, req.GID = uid, gid
	// The native controller verifies its storage and creates account leaves
	// itself; every other caller and action runs the private guest action.
	var cmd *exec.Cmd
	if spaceenv.Native() {
		// The controller serves only its own space, as its command route
		// requires, before any disk I/O.
		if err := spaceenv.RequireSpace(space); err != nil {
			return Result{}, err
		}
		if nativeAction(req.Action) {
			result, err := executeNative(ctx, req)
			if err == nil {
				return result, nil
			}
			if req.Action == "verify" {
				return Result{}, fmt.Errorf("space %s native account verification: account storage operation failed: %w", space, err)
			}
			return Result{}, fmt.Errorf("space %s native account state: account storage operation failed: %w", space, err)
		}
		cmd = nativeGuestCommand(ctx)
	} else {
		cmd = accountStateCommand(ctx, space, "sudo", vmbinary.Path, "controller-internal", GuestAction)
	}
	body, err := json.Marshal(req)
	if err != nil {
		return result, err
	}
	cmd.Stdin = bytes.NewReader(body)
	if req.Action == "verify" {
		result, err := runAccountVerification(ctx, cmd)
		if err != nil {
			return Result{}, fmt.Errorf("space %s native account verification: %w", space, err)
		}
		return result, nil
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		return result, fmt.Errorf("space %s native account state: %w: %s", space, err, strings.TrimSpace(stderr.String()))
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return result, fmt.Errorf("decode account-state response: %w", err)
	}
	if req.Action == "statusline" && result.StatusLineFileError != nil {
		return Result{}, result.StatusLineFileError
	}
	return result, nil
}
