package vm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/lima"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

// SetupHost selects the process default for untargeted launcher queries.
// Targeted VM and disk commands override it in the child's environment.
// Read-only entry points must leave no directory behind.
func SetupHost(readOnly bool) error {
	if !readOnly {
		return lima.SetupHome()
	}
	home, err := layout.LimaHome()
	if err != nil {
		return err
	}
	return os.Setenv("LIMA_HOME", home)
}

// HostTools contains the versions displayed by the CLI. An unavailable
// launcher has no version. This query is independent of the selected space.
type HostTools struct {
	Limactl string
}

// InspectHostTools reads the third field of limactl's version line.
// The install and version views omit the value when the probe fails.
func InspectHostTools(ctx context.Context) HostTools {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	command := lima.Command(ctx, "--version")
	if home, err := layout.LimaHome(); err == nil {
		command.Env = append(os.Environ(), "LIMA_HOME="+home)
	}
	command.WaitDelay = 100 * time.Millisecond
	out, err := command.Output()
	if err != nil {
		return HostTools{}
	}
	fields := strings.Fields(strings.TrimSpace(string(out)))
	if len(fields) < 3 {
		return HostTools{}
	}
	return HostTools{Limactl: fields[2]}
}

// LegacyMachine holds the rendered settings for the older declaration
// path. Rendering precedes the driver check and never starts a VM.
type LegacyMachine struct {
	template []byte
}

func PrepareLegacy(mounts []Mount, diskID string, format bool) LegacyMachine {
	return LegacyMachine{template: lima.TemplateWithAccountDisk(mounts, diskID, format)}
}

func (m LegacyMachine) Create(ctx context.Context, name string) error {
	d, e := ForSpace(name)
	if e != nil {
		return e
	}
	if d.Kind() != "lima" {
		return errors.New("legacy Lima template cannot configure another VM backend")
	}
	return lima.New().Create(ctx, name, m.template)
}

// LegacyInstanceFiles describes the two files shown by the older space view.
// Use the directory already observed by the caller, including on lookup error.
func LegacyInstanceFiles(dir string) (config, log string) {
	return filepath.Join(dir, "lima.yaml"), filepath.Join(dir, "ha.stdout.log")
}

// LegacyOrphanCommand is advice only. Use the recorded home even when
// the declaration is missing.
func LegacyOrphanCommand(name string, quote func(string) string) (string, error) {
	home, err := spaceconfig.LimaHome(name)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("LIMA_HOME=%s limactl delete %s", quote(home), lima.InstanceName(name)), nil
}

// LegacyShell keeps the original login and command forms. Only a command
// has a separator. Interactive root uses a login shell.
func LegacyShell(ctx context.Context, space string, root bool, remote []string) *exec.Cmd {
	args := []string{"shell", lima.InstanceName(space)}
	var tail []string
	switch {
	case root && len(remote) == 0:
		tail = []string{"sudo", "-i"}
	case root:
		tail = append([]string{"sudo"}, remote...)
	default:
		tail = remote
	}
	if len(tail) > 0 {
		args = append(args, "--")
		args = append(args, tail...)
	}
	return lima.CommandForSpace(ctx, space, args...)
}
