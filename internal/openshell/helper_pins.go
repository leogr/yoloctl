package openshell

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"

	helperinputs "github.com/leogr/yoloctl"
)

// HelperPins is independent of the CLI bundle and OpenShell's Rust pair. The
// helper never embeds this document: native activation binds its external RO
// copy to the controller's compiled qualification and exact selected binary.
type HelperPins struct {
	Protocol          string                `json:"protocol"`
	Inputs            helperinputs.Identity `json:"inputs"`
	GoVersion         string                `json:"go_version"`
	SourceProofSHA256 string                `json:"source_proof_sha256"`
	BuildProofSHA256  map[string]string     `json:"build_proof_sha256"`
	Platforms         map[string]Artifact   `json:"platforms"`
}

func (p HelperPins) validate() error {
	if p.Protocol != HelperProtocol || p.Inputs.Schema != helperinputs.Schema || !lowerHex(p.Inputs.SourceSHA256, 32) ||
		!regexp.MustCompile(`^go[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(p.GoVersion) {
		return errors.New("separate static OpenShell helper qualification is incomplete")
	}
	var modules []string
	for _, module := range p.Inputs.Modules {
		if module.Path == "" || !strings.HasPrefix(module.Version, "v") || !strings.HasPrefix(module.Sum, "h1:") {
			return errors.New("incomplete compiled helper module identity")
		}
		modules = append(modules, module.Path)
	}
	if !slices.IsSorted(modules) || len(modules) == 0 || len(slices.Compact(slices.Clone(modules))) != len(modules) {
		return errors.New("helper module identity is not canonical")
	}
	expectedModules, err := helperinputs.ModulePaths()
	if err != nil {
		return err
	}
	if !slices.Equal(modules, expectedModules) {
		return errors.New("helper module inventory differs from its compiled recipe")
	}
	return validateHelperArtifacts(p.SourceProofSHA256, p.BuildProofSHA256, p.Platforms)
}

func (p RustHelperPins) validate() error {
	if p.Protocol != HelperProtocol || p.Inputs.Schema != 1 || !lowerHex(p.Inputs.SourceSHA256, 32) ||
		!lowerHex(p.Inputs.DependenciesSHA256, 32) || p.RustcVersion == "" {
		return errors.New("incomplete Rust helper producer identity")
	}
	return validateHelperArtifacts(p.SourceProofSHA256, p.BuildProofSHA256, p.Platforms)
}

func validateHelperArtifacts(sourceProof string, buildProofs map[string]string, platforms map[string]Artifact) error {
	if !lowerHex(sourceProof, 32) || len(platforms) != 2 || len(buildProofs) != 2 {
		return errors.New("separate static OpenShell helper qualification is incomplete")
	}
	for _, arch := range []string{"amd64", "arm64"} {
		artifact, ok := platforms[arch]
		if !ok || artifact.Member != HelperMember || !lowerHex(buildProofs[arch], 32) {
			return errors.New("helper architecture/build qualification is incomplete")
		}
		if err := artifact.validateHashes(); err != nil {
			return err
		}
		if _, err := embeddedArchiveName(artifact.URL); err != nil {
			return errors.New("helper artifact must name an embedded release archive")
		}
	}
	if platforms["amd64"].URL == platforms["arm64"].URL {
		return errors.New("helper architectures must have separate immutable archives")
	}
	return nil
}

func (r QualifiedRelease) Helper(arch string) (Artifact, error) {
	if r.Identity() == "" {
		return Artifact{}, errors.New("separate OpenShell helper is not qualified")
	}
	var artifact Artifact
	var ok bool
	if r.rustHelper != nil {
		artifact, ok = r.rustHelper.Platforms[arch]
	} else {
		artifact, ok = r.goHelper.Platforms[arch]
	}
	if !ok {
		return Artifact{}, errors.New("separate OpenShell helper architecture is not qualified")
	}
	return artifact, nil
}

// ValidateHelperSource is required during non-destructive preparation, before
// replacement of an old container. It never asks a valid dynamic development
// CLI to become static and never compiles a helper on the host or in the VM.
func (r QualifiedRelease) ValidateHelperSource() error {
	earlier, err := r.EarlierHelper()
	if err != nil {
		return err
	}
	if earlier {
		return errors.New("separate OpenShell helper does not match this compiled source/dependency identity; qualify and publish matching helper bytes before replacing the box")
	}
	return nil
}

var compiledGoHelperInputs = sync.OnceValues(helperinputs.Current)

// EarlierHelper compares the selected producer's source and dependencies with
// this build. A change to compiler version alone does not require recreation.
func (r QualifiedRelease) EarlierHelper() (bool, error) {
	if r.rustHelper != nil {
		if r.rustHelper.current == nil {
			return false, errors.New("compiled Rust helper inputs unavailable")
		}
		current, err := r.rustHelper.current()
		if err != nil {
			return false, err
		}
		return r.rustHelper.Inputs != current, nil
	}
	if r.goHelper == nil {
		return false, errors.New("separate OpenShell helper qualification is unavailable")
	}
	current, err := compiledGoHelperInputs()
	if err != nil {
		return false, err
	}
	old := r.goHelper.Inputs
	return old.Schema != current.Schema || old.SourceSHA256 != current.SourceSHA256 || !slices.Equal(old.Modules, current.Modules), nil
}

// checkExistingBoxHelper replaces ValidateHelperSource for a box that already
// exists (snapshot, its next generation, generation artifacts). That box keeps
// the helper it was created with, installed and pinned by hash; only new
// creates/installs need helper bytes matching this binary's sources. A box
// made by an earlier build gets one notice, never a refusal (old-path
// parity: existing boxes keep their recorded runtime until recreated).
func (r QualifiedRelease) checkExistingBoxHelper(box string) error {
	earlier, err := r.EarlierHelper()
	if err != nil {
		return err
	}
	if earlier {
		existingHelperNotice(box)
	}
	return nil
}

// checkHelperSourceFor is the strict ValidateHelperSource for a new box
// (empty name) and checkExistingBoxHelper for an existing one.
func (r QualifiedRelease) checkHelperSourceFor(existingBox string) error {
	if existingBox == "" {
		return r.ValidateHelperSource()
	}
	return r.checkExistingBoxHelper(existingBox)
}

// existingHelperNotice reports, once per box, a box running a helper from an
// earlier build; tests replace it.
var existingHelperNotice = func() func(string) {
	var mu sync.Mutex
	seen := map[string]bool{}
	return func(box string) {
		mu.Lock()
		defer mu.Unlock()
		if seen[box] || len(seen) > 1024 {
			return
		}
		seen[box] = true
		slog.Log(context.Background(), slog.Level(2), fmt.Sprintf("box %s runs the OpenShell helper of an earlier yoloctl build; recreate it to use this build's helper", box), slog.String("actor", "box"), slog.String("executor", "openshell"))
	}
}()
