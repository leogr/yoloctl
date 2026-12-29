package agentbox

import (
	"context"
	"errors"
	"fmt"
	"path"

	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// browserMountRecreateReason covers every member of the read-only box
// program set.
const browserMountRecreateReason = "the read-only box program set (browser peers, agent reporter, and image-paste helper) is missing or out of date"

// ValidateBrowserDeclaration leaves old declarations readable and editable;
// the launch and replacement preflights reject their occupied target.
func ValidateBrowserDeclaration(c *Config) error {
	if c != nil {
		for _, mount := range c.Mounts {
			if chatTargetsOverlap(path.Clean(mount.Target), browserbridge.Mount) {
				return fmt.Errorf("mount target %s overlaps the managed browser mount at %s; move or remove it with yoloctl box edit %s --space %s before recreating the box",
					mount.Target, browserbridge.Mount, c.Name, c.Space)
			}
		}
	}
	return nil
}

func prepareBrowserMount(ctx context.Context, c *Config) (string, error) {
	if err := ValidateBrowserDeclaration(c); err != nil {
		return "", err
	}
	source, err := installBrowserPeersFn(ctx)
	if damaged := (browserbridge.DamagedCurrentSet{}); errors.As(err, &damaged) {
		return "", ProgramSetDamage{Space: c.Space, Cause: damaged}
	}
	return source, err
}

// DamagedProgramSet runs the installer's own check of this VM's copy of the box
// programs, installing nothing, and returns the refusal that names the space
// recreation, or nil. It is nil also outside the native root controller, for
// an absent copy, which a box create installs, and for a read that failed.
// Ask it only where a box is about to need a new container or a box recreate
// is about to be advised, and at most once per resolution.
func DamagedProgramSet(space string) error {
	if damaged := (browserbridge.DamagedCurrentSet{}); errors.As(currentSetDamageFn(), &damaged) {
		return ProgramSetDamage{Space: space, Cause: damaged}
	}
	return nil
}

// currentSetDamageFn is the read-only check; tests replace it.
var currentSetDamageFn = browserbridge.CurrentSetDamage

// installBrowserPeersFn installs this build's program set in the VM; tests
// replace it.
var installBrowserPeersFn = func(ctx context.Context) (string, error) {
	if !spaceenv.Native() {
		return "", nil
	}
	return browserbridge.Install(ctx)
}

// ProgramSetDamage is the one sentence for a damaged copy of the box programs:
// no box command puts it right, and a new VM root disk has none. Action, when
// set, names what the person asked for ("open chat").
type ProgramSetDamage struct {
	Space  string
	Action string
	Cause  error
}

func (e ProgramSetDamage) Error() string {
	run := "Run"
	if e.Action != "" {
		run = "To " + e.Action + ", run"
	}
	return fmt.Sprintf("This VM's copy of the box programs is damaged. %s yoloctl space recreate %s on the host. Accounts, conversations, box settings and host workdirs stay. Running sessions stop. Ephemeral workdirs, container images, each box’s .cache, files in memory (tmpfs) and files stored only in containers are lost. Every box then needs a start. Cause: %s", run, e.Space, e.Cause)
}

func (e ProgramSetDamage) Unwrap() error { return e.Cause }

func addBrowserMount(ctx context.Context, c *Config, opts *container.RunOptions) error {
	source, err := prepareBrowserMount(ctx, c)
	if err != nil || source == "" {
		return err
	}
	opts.Mounts = append(opts.Mounts, container.Mount{Source: source, Destination: browserbridge.Mount, ReadOnly: true})
	return nil
}

// HostPrograms lists the host integration programs available to a holder.
type HostPrograms struct {
	Browser    bool
	ImagePaste bool
}

// HostProgramsReady verifies the box's bound programs and checks their
// compatibility with the current holder.
func HostProgramsReady(details *container.Details) HostPrograms {
	browser, imagePaste := browserbridge.Compatible(browserMountSource(details))
	return HostPrograms{Browser: browser, ImagePaste: imagePaste}
}

// CodexResumeListenerAvailable checks the exact container's read-only program set.
func CodexResumeListenerAvailable(details *container.Details) (bool, error) {
	if details == nil || !details.MountsObserved {
		return false, errors.New("the container runtime did not report the box's mounts")
	}
	source, err := inspectedProgramSource(details)
	if err != nil || source == "" {
		return false, err
	}
	return browserbridge.HasCodexResumeListener(source)
}

func browserMountSource(details *container.Details) string {
	source, _ := inspectedProgramSource(details)
	return source
}

// ErrProgramMountConflict is observed evidence that a container's mounts are
// not the managed program set yoloctl binds. Recreation binds it again; a
// declaration that still overlaps it names its own remedy then.
var ErrProgramMountConflict = errors.New("an unexpected mount overlaps the managed program set")

func inspectedProgramSource(details *container.Details) (string, error) {
	if details == nil {
		return "", fmt.Errorf("box program mounts are unavailable")
	}
	var source string
	for _, mount := range details.Mounts {
		target := path.Clean(mount.Destination)
		if chatTargetsOverlap(target, browserbridge.Mount) {
			if source != "" || mount.Destination != browserbridge.Mount ||
				!mount.ReadOnly || !browserbridge.IsSource(mount.Source) {
				return "", fmt.Errorf("%w at %s", ErrProgramMountConflict, mount.Destination)
			}
			source = mount.Source
		}
	}
	return source, nil
}

// OlderProgramSet reports whether the container binds another build's box
// programs, which only a recreation replaces. Anything unknown is false.
func OlderProgramSet(details *container.Details) bool {
	return olderProgramSet(details, browserbridge.Source())
}

func olderProgramSet(details *container.Details, current string) bool {
	if details == nil || !details.MountsObserved || current == "" {
		return false
	}
	bound := browserMountSource(details)
	return bound != "" && bound != current
}

// NativeReleaseInstallerReady distinguishes pre-set boxes from failed set
// verification. False without an error is evidence: an observed mount list
// without the managed set, or a verified set whose receipt has no installer.
// A mount list inspect did not report is an error, never that evidence.
func NativeReleaseInstallerReady(details *container.Details) (bool, error) {
	if details != nil && !details.MountsObserved {
		return false, errors.New("the container runtime did not report the box's mounts")
	}
	source, err := inspectedProgramSource(details)
	if err != nil || source == "" {
		return false, err
	}
	return browserbridge.BoundNativeReleaseInstaller(source)
}

// A legacy declaration may itself have bound this destination. Only mounts
// from the controller's installation root are excluded from user drift.
func isManagedBrowserMount(m container.DetailMount) bool {
	return m.Destination == browserbridge.Mount && browserbridge.IsSource(m.Source)
}

func browserRecreateError(c *Config) error {
	if err := ValidateBrowserDeclaration(c); err != nil {
		return err
	}
	return fmt.Errorf("box %q needs recreation because %s. Apply with yoloctl box recreate %s --space %s. Recreation removes files stored only in the container",
		c.Name, browserMountRecreateReason, c.Name, c.Space)
}
