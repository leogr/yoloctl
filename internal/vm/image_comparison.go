package vm

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/leogr/yoloctl/internal/lima"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmapi"
	"gopkg.in/yaml.v3"
)

// ImageSources supplies the host observations shared by install and upgrade.
// No lookup prepares media or starts the VM.
type ImageSources struct {
	PublishedImage func() (string, error)
	Provisioning   func(string) error
	StackTemplate  func() []byte
}

func HostImageSources() ImageSources {
	return ImageSources{
		PublishedImage: readDefaultImage,
		Provisioning:   lima.CheckOpenShellVM,
		StackTemplate:  func() []byte { return lima.TemplateWithAccountDisk(nil, "", false) },
	}
}

// InstallPrerequisite decides whether to recommend recreation in place of a
// controller update that would fail. An uncertain result suppresses both.
func (s ImageSources) InstallPrerequisite(boot *spaceconfig.Bootstrap) (recreate bool, problem string) {
	if usesImageBundle(boot.VM.Backend) {
		return false, ""
	}
	err := s.Provisioning(boot.Name)
	if errors.Is(err, lima.ErrOpenShellVMTooOld) {
		return true, ""
	}
	if err != nil {
		return false, "could not check this space's Lima OpenShell provisioning: " + err.Error()
	}
	return false, ""
}

// InstallDifference explains an optional replacement. Failure to compare here
// leaves any separate controller advice intact.
func (s ImageSources) InstallDifference(boot *spaceconfig.Bootstrap) (note, problem string) {
	if vmapi.IsLibkrun(boot.VM.Backend) {
		return "", ""
	}
	if usesImageBundle(boot.VM.Backend) {
		switch state, err := s.firecrackerImageState(boot); {
		case err != nil:
			return "", "could not check this space's VM image: " + err.Error()
		case state == vmImageNotPrepared:
			return "install did not change this space's VM image; recreating uses this release's", ""
		case state == vmImageOther:
			return "this space's VM image is not this release's default; install did not change it. Recreating uses this release's", ""
		}
		return "", ""
	}
	state, problem := s.readLimaStackState(boot.Name)
	if problem != "" || state == limaStackMatches || state == limaStackUnpinnedBuild {
		return "", problem
	}
	note = "replaces this space's Lima container stack with this build's pins, after the controller update; recreating starts the VM"
	if state == limaStackUnpinnedSpace {
		note = "this space's stack is unpinned and follows the host's Lima default. " + strings.ToUpper(note[:1]) + note[1:]
	}
	return note, ""
}

// HasChatUpgradeTarget reports whether this build has a replacement
// distribution to compare or install for a prepared room.
func HasChatUpgradeTarget(backend string) bool {
	return !vmapi.IsLibkrun(backend)
}

// UpgradeDifference also checks the VM chat profile. A comparison problem
// gives a note without proposing a replacement.
func (s ImageSources) UpgradeDifference(boot *spaceconfig.Bootstrap) (reason, note string, chatCurrent bool) {
	if vmapi.IsLibkrun(boot.VM.Backend) {
		return "", "", false
	}
	if usesImageBundle(boot.VM.Backend) {
		state, err := s.firecrackerImageState(boot)
		switch {
		case err != nil:
			return "", "could not compare this space's VM image with this build's: " + err.Error(), false
		case state == vmImageCurrent:
			return "", "", true
		}
		reason = "this space's VM image is not this build's default VM image"
		if state == vmImageNotPrepared {
			reason = "this build's default VM image has not been prepared on this host, so this space does not use it"
		}
		return reason, "", false
	}
	const undetectable = "Lima VM template changes other than its OpenShell provisioning, container-stack pins and chat profile are not detectable"
	state, problem := s.readLimaStackState(boot.Name)
	switch {
	case problem != "":
		return "", problem + "; " + strings.ToLower(undetectable[:1]) + undetectable[1:], false
	case state == limaStackDiffers:
		return "this space's Lima container stack is pinned to other versions than this build's", "", false
	case state == limaStackUnpinnedSpace:
		return "this space's Lima container stack is unpinned and follows the host's Lima default, while this build pins it", "", false
	}
	if err := lima.CheckChatVMProfile(boot.Name); errors.Is(err, lima.ErrChatVMProfileDiffers) {
		return err.Error(), "", false
	} else if err != nil {
		return "", "could not compare Lima chat provisioning: " + err.Error() + "; " + undetectable, false
	}
	return "", undetectable, true
}

// imageState compares a Firecracker space's recorded image with this
// build's default selection (the published default for this build's recipe).
type imageState int

const (
	vmImageCurrent     imageState = iota // the space uses this build's default image
	vmImageNotPrepared                   // this build's default image is not prepared on this host
	vmImageOther                         // the space uses another image
)

// firecrackerImageState reads this build's default image read-only: it never
// prepares, downloads or verifies media beyond the published default.
func (s ImageSources) firecrackerImageState(boot *spaceconfig.Bootstrap) (imageState, error) {
	expected, err := s.PublishedImage()
	switch {
	case err == nil && boot.VM.Image == expected:
		return vmImageCurrent, nil
	case errors.Is(err, os.ErrNotExist) || err == nil && expected == "":
		return vmImageNotPrepared, nil
	case err != nil:
		return 0, err
	}
	return vmImageOther, nil
}

// limaStackState compares a Lima space's effective container-stack archives
// with this build's template pins.
type limaStackState int

const (
	limaStackMatches       limaStackState = iota // the effective archives equal this build's pins
	limaStackUnpinnedBuild                       // this build pins no archives: nothing to compare
	limaStackDiffers                             // the space pins other archives
	limaStackUnpinnedSpace                       // the space pins none and follows the host's Lima default
)

// readLimaStackState proves the space's effective archives, or names the
// problem that prevents it (inherited or global Lima configuration, unreadable
// or invalid configuration).
func (s ImageSources) readLimaStackState(space string) (limaStackState, string) {
	desired, err := limaArchives(s.StackTemplate())
	if err != nil {
		return 0, "could not read this build's Lima pins: " + err.Error()
	}
	if len(desired) == 0 {
		return limaStackUnpinnedBuild, ""
	}
	home, err := spaceconfig.LimaHome(space)
	if err != nil {
		return 0, "could not find the Lima home: " + err.Error()
	}
	for _, name := range []string{"default.yaml", "override.yaml"} {
		raw, err := safepath.ReadFile(home, filepath.Join("_config", name), 1<<20)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return 0, "could not read the global Lima configuration: " + err.Error()
		}
		if len(strings.TrimSpace(string(raw))) > 0 {
			return 0, "could not prove this space's Lima stack: a global Lima configuration is present"
		}
	}
	dir, err := InstanceDir(space)
	if err != nil {
		return 0, "could not read this space's Lima configuration: " + err.Error()
	}
	raw, err := safepath.ReadFile(dir, "lima.yaml", 1<<20)
	if err != nil {
		return 0, "could not read this space's Lima configuration: " + err.Error()
	}
	effective, err := limaArchives(raw)
	if err != nil {
		return 0, "could not prove this space's Lima stack: " + err.Error()
	}
	switch {
	case reflect.DeepEqual(desired, effective):
		return limaStackMatches, ""
	case len(effective) == 0:
		return limaStackUnpinnedSpace, ""
	}
	return limaStackDiffers, ""
}

// With no inheritance or global overrides, absent archives prove that Lima
// selects its built-in unpinned stack. Inherited/global configuration is unknown.
func limaArchives(raw []byte) ([]any, error) {
	var node map[string]any
	if err := yaml.Unmarshal(raw, &node); err != nil {
		return nil, err
	}
	if base, ok := node["base"]; ok && base != nil {
		return nil, errors.New("inherited Lima configuration makes archive identity unavailable")
	}
	rawContainerd := node["containerd"]
	if rawContainerd == nil {
		return nil, nil
	}
	containerd, ok := rawContainerd.(map[string]any)
	if !ok {
		return nil, errors.New("invalid Lima containerd configuration")
	}
	rawArchives := containerd["archives"]
	if rawArchives == nil {
		return nil, nil
	}
	archives, ok := rawArchives.([]any)
	if !ok {
		return nil, errors.New("invalid Lima archives configuration")
	}
	return archives, nil
}
