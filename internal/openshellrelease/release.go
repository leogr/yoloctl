// Package openshellrelease selects the controller's compiled native OpenShell
// release. It stays outside the separately built helper's dependency closure:
// that helper must not embed a manifest containing its own binary hash.
package openshellrelease

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/leogr/yoloctl/assets"
	rustinputs "github.com/leogr/yoloctl/helpers/openshell-rust"
	"github.com/leogr/yoloctl/internal/nativeartifacts"
	"github.com/leogr/yoloctl/internal/openshell"
)

// ErrUnavailable means this build has no complete production native selection.
// A native request must return it before effects, without choosing a fixture,
// changing its expected hash or silently using the legacy runtime.
var ErrUnavailable = errors.New("this yoloctl was built without its native OpenShell selection; run make build")

// EarlierHelper compares the verified release with its own compiled family.
func EarlierHelper(release openshell.QualifiedRelease) (bool, error) { return release.EarlierHelper() }

func compiledRustInputs() (openshell.RustHelperInputs, error) {
	inputs, err := rustinputs.Current()
	return openshell.RustHelperInputs(inputs), err
}

// LoadRecorded resolves the inspected box independently of today's embedded
// catalogs. Source comparison is deferred until a caller asks about drift.
func LoadRecorded(manifest []byte, recordedHash string) (openshell.QualifiedRelease, error) {
	return openshell.LoadRecordedRelease(manifest, recordedHash, compiledRustInputs)
}

// Load accepts no caller-selected trust material and performs no I/O or runtime
// mutation. New-create/replacement callers use this before holder/box effects;
// historical-runtime readers keep their separately recorded qualification.
func Load() (openshell.QualifiedRelease, []byte, error) {
	return LoadForFamily("go")
}

// LoadForFamily reads the requested built-in selection before an allocation.
func LoadForFamily(family string) (openshell.QualifiedRelease, []byte, error) {
	read := nativeartifacts.Selection
	switch family {
	case "go":
	case "rust":
		read = nativeartifacts.RustSelection
	default:
		return openshell.QualifiedRelease{}, nil, fmt.Errorf("unknown OpenShell helper family %q", family)
	}
	manifest, reviewedHash, rego, err := read()
	if err != nil {
		return openshell.QualifiedRelease{}, nil, err
	}
	if family == "go" && len(manifest) == 0 && reviewedHash == "" && len(rego) == 0 {
		manifest, reviewedHash, rego = assets.NativeOpenShellQualification()
	}
	return loadSelection(family, manifest, reviewedHash, rego, openshell.QualifiedRelease.ValidateHelperSource)
}

// The injected source checker is private and permits ordinary unit fixtures to
// test ordering/refusal without qualifying their fictional helper. Production
// always supplies the real compiled-source/dependency validator above.
func loadSelection(family string, manifest []byte, reviewedHash string, rego []byte, sourceCheck func(openshell.QualifiedRelease) error) (openshell.QualifiedRelease, []byte, error) {
	if len(manifest) == 0 || reviewedHash == "" || len(rego) == 0 {
		return openshell.QualifiedRelease{}, nil, ErrUnavailable
	}
	if len(rego) > 1<<20 || sourceCheck == nil {
		return openshell.QualifiedRelease{}, nil, errors.New("incomplete or oversized native OpenShell release selection")
	}
	release, err := openshell.LoadSelectedRelease(manifest, reviewedHash, family, compiledRustInputs)
	if err != nil {
		return openshell.QualifiedRelease{}, nil, err
	}
	pairedRego := bytes.Clone(rego)
	digest := sha256.Sum256(pairedRego)
	if hex.EncodeToString(digest[:]) != release.RegoSHA256() {
		return openshell.QualifiedRelease{}, nil, errors.New("compiled native OpenShell Rego differs from its reviewed qualification")
	}
	if err := sourceCheck(release); err != nil {
		return openshell.QualifiedRelease{}, nil, fmt.Errorf("compiled native OpenShell helper qualification: %w", err)
	}
	return release, pairedRego, nil
}
