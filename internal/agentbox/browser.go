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
	return fmt.Sprintf("This VM's copy of the box programs is damaged. %s yoloctl space recreate %s. It removes the files stored only in the space's containers, its images, ephemeral workdirs and sessions, and every box then needs a start. Cause: %s", run, e.Space, e.Cause)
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

// ChatRelayAvailable checks only the inspected chat server's mount. A box
// from before program sets has no mount; a conflicting mount is an error.
func ChatRelayAvailable(details *container.Details) (bool, error) {
	return chatServerProgram(details, browserbridge.HasRelay)
}

// PrepareChatRelay8 verifies the immutable set that native creation mounts.
// Installation uses the same content-addressed selection as addBrowserMount.
func PrepareChatRelay8(ctx context.Context, space string) (bool, error) {
	source, err := prepareBrowserMount(ctx, &Config{Space: space})
	if err != nil || source == "" {
		return false, err
	}
	return browserbridge.HasRelay8(source)
}

// ChatRelay8Available requires an observed mount list and the verified set
// bound by the exact container. A verified older set reports false.
func ChatRelay8Available(details *container.Details) (bool, error) {
	if details == nil || !details.MountsObserved {
		return false, errors.New("chat server mounts are unavailable; inspect the box and retry")
	}
	return chatServerProgram(details, browserbridge.HasRelay8)
}

// RequireChatRelay8 keeps a saved 8 MiB room from starting with a reader
// that cannot fetch all of its files.
func RequireChatRelay8(space, name string, details *container.Details) error {
	ok, err := ChatRelay8Available(details)
	var damage browserbridge.DamagedCurrentSet
	if errors.As(err, &damage) {
		return ProgramSetDamage{Space: space, Cause: damage}
	}
	if err != nil {
		return fmt.Errorf("cannot verify the chat artifact relay: %w; inspect the box and retry", err)
	}
	if !ok {
		if err := DamagedProgramSet(space); err != nil {
			return err
		}
		return fmt.Errorf("the chat server's bound relay lacks 8 MiB reads; run yoloctl box recreate %s --space %s --no-attach", name, space)
	}
	return nil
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

// ChatClientLaunchAvailable is read like ChatRelayAvailable: a chat server
// whose bound set predates the launcher must be recreated before chat opens.
func ChatClientLaunchAvailable(details *container.Details) (bool, error) {
	return chatServerProgram(details, browserbridge.HasChatClientLaunch)
}

func chatServerProgram(details *container.Details, has func(string) (bool, error)) (bool, error) {
	if details == nil {
		return false, fmt.Errorf("chat server inspection unavailable")
	}
	source := browserMountSource(details)
	if source != "" {
		return has(source)
	}
	for _, mount := range details.Mounts {
		if chatTargetsOverlap(path.Clean(mount.Destination), browserbridge.Mount) {
			return false, fmt.Errorf("invalid chat server program mount")
		}
	}
	return false, nil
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
