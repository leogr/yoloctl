package openshell

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/leogr/yoloctl/internal/layout"
)

const (
	qualifiedVersion        = "0.1.13"
	qualifiedUpstreamCommit = "18fae6bd0f145b6dcff94069478f2f5163e4f3de"
	qualifiedUpstreamTree   = "95dd0711a3eca9bd382dcaff623a978ba57632ca"
	qualifiedPatch1Tree     = "60bc353d99efd807f3a51eabf9f8f403ca97830b"
	qualifiedPatch1SHA256   = "04a67bd98ff78f6a2945a7c40e5505757cfe81e0f6f7308987f2a8d6d1c998d2"
	// Optional third patch restoring the workload calls v0.0.72 allowed, and
	// optional fourth restoring process-group signals.
	qualifiedPatch3Name    = "v0072-syscall-parity.patch"
	qualifiedPatch4Name    = "v0072-process-group-signals.patch"
	qualifiedPatch5Name    = "main-raw-input.patch"
	qualifiedPatch6Name    = "main-attachments-ended.patch"
	qualifiedPatch7Name    = "main-output-backpressure.patch"
	qualifiedPatch8Name    = "cargo-ca-bundle.patch"
	qualifiedPatch9Name    = "dns-mapping-refresh.patch"
	readinessSSHLogsPatch  = "readiness-ssh-logs.patch"
	missingSignalLogsPatch = "missing-signal-target-logs.patch"
	protocolFixtureVersion = "workspace-read-only-v2"
)

type SourcePatch struct {
	Name       string `json:"name"`
	SHA256     string `json:"sha256"`
	ParentTree string `json:"parent_tree"`
	Tree       string `json:"tree"`
}

type PlatformArtifacts struct {
	Boundary   Artifact `json:"boundary"`
	Supervisor Artifact `json:"supervisor"`
	// Loader records the qualified ELF/libc contract, including static linkage
	// when used. It is evidence to check against custom bases, not a fallback.
	BoundaryLoader   string `json:"boundary_loader"`
	SupervisorLoader string `json:"supervisor_loader"`
}

// ReleaseSourcePins binds the reviewed OpenShell pair shared by both helpers.
type ReleaseSourcePins struct {
	Version                string                       `json:"version"`
	UpstreamCommit         string                       `json:"upstream_commit"`
	UpstreamTree           string                       `json:"upstream_tree"`
	ForkCommit             string                       `json:"fork_commit"`
	ForkTree               string                       `json:"fork_tree"`
	Patches                []SourcePatch                `json:"patches"`
	Platforms              map[string]PlatformArtifacts `json:"platforms"`
	RegoSHA256             string                       `json:"rego_sha256"`
	BootstrapSchema        int                          `json:"bootstrap_schema"`
	ProtocolFixtureVersion string                       `json:"protocol_fixture_version"`
	ProtocolFixtureSHA256  string                       `json:"protocol_fixture_sha256"`
}

// ReleaseSubject preserves the reviewed JSON field order, including the
// family-specific helper evidence after the common source and platform pins.
type ReleaseSubject[H any] struct {
	ReleaseSourcePins
	Helper H `json:"helper"`
}

type ReleasePins = ReleaseSubject[HelperPins]
type RustReleasePins = ReleaseSubject[RustHelperPins]

// QualificationRecord pins previously reviewed evidence. A subject digest is
// not proof by itself: source reconstruction and two-build evidence must be
// independently verified before this record and its outer hash are selected.
type QualificationRecord struct {
	Revision          string            `json:"revision"`
	SubjectSHA256     string            `json:"subject_sha256"`
	SourceProofSHA256 string            `json:"source_proof_sha256"`
	BuildProofSHA256  map[string]string `json:"build_proof_sha256"`
}

type releaseDocument = manifestOf[HelperPins]

type manifestOf[H any] struct {
	Pins          ReleaseSubject[H]   `json:"pins"`
	Qualification QualificationRecord `json:"qualification"`
}

// QualifiedRelease is opaque so a runtime cannot turn arbitrary caller pins
// into a qualified release by setting a boolean. Its zero value is unusable.
type QualifiedRelease struct {
	pins           ReleaseSourcePins
	goHelper       *HelperPins
	rustHelper     *qualifiedRustHelper
	manifestSHA256 string
	manifest       []byte
}

type qualifiedRustHelper struct {
	RustHelperPins
	current func() (RustHelperInputs, error)
}

func (r QualifiedRelease) Identity() string { return r.manifestSHA256 }

func (r QualifiedRelease) RegoSHA256() string { return r.pins.RegoSHA256 }

func (r QualifiedRelease) HelperFamily() string {
	if r.rustHelper != nil {
		return "rust"
	}
	if r.goHelper != nil {
		return "go"
	}
	return ""
}

// LoadQualifiedRelease verifies the complete checked-in manifest against the
// binary's independently selected hash, then its qualification subject. Check
// mode and runtime never fill missing fields or bless a modified subject.
func LoadQualifiedRelease(raw []byte, reviewedSHA256 string) (QualifiedRelease, error) {
	if err := checkManifestBytes(raw, reviewedSHA256); err != nil {
		return QualifiedRelease{}, err
	}
	document, err := decodeManifest[HelperPins](raw, []sourceRelease{currentRelease})
	if err != nil {
		return QualifiedRelease{}, err
	}
	return goRelease(raw, reviewedSHA256, document), nil
}

// LoadRecordedRelease resolves the family from an existing box's hash-bound
// manifest. Earlier releases retain their own source rules. Reading a
// recorded manifest needs no current selection or compiled Rust inputs. The
// inspector supplies rustSource for later drift checks. The origin reader
// uses only the recorded pins.
func LoadRecordedRelease(raw []byte, reviewedSHA256 string, rustSource func() (RustHelperInputs, error)) (QualifiedRelease, error) {
	if err := checkManifestBytes(raw, reviewedSHA256); err != nil {
		return QualifiedRelease{}, err
	}
	family, err := manifestHelperFamily(raw)
	if err != nil {
		return QualifiedRelease{}, err
	}
	if family == "go" {
		document, err := decodeExactManifest[HelperPins](raw, existingBoxReleases())
		if err != nil {
			return QualifiedRelease{}, err
		}
		return goRelease(raw, reviewedSHA256, document), nil
	}
	return readRustRelease(raw, reviewedSHA256, existingBoxReleases(), rustSource)
}

func goRelease(raw []byte, reviewedSHA256 string, document releaseDocument) QualifiedRelease {
	return QualifiedRelease{pins: document.Pins.ReleaseSourcePins, goHelper: &document.Pins.Helper,
		manifestSHA256: reviewedSHA256, manifest: bytes.Clone(raw)}
}

func readRustRelease(raw []byte, reviewedSHA256 string, sources []sourceRelease, current func() (RustHelperInputs, error)) (QualifiedRelease, error) {
	document, err := decodeExactManifest[RustHelperPins](raw, sources)
	if err != nil {
		return QualifiedRelease{}, err
	}
	return QualifiedRelease{pins: document.Pins.ReleaseSourcePins, rustHelper: &qualifiedRustHelper{document.Pins.Helper, current},
		manifestSHA256: reviewedSHA256, manifest: bytes.Clone(raw)}, nil
}

// LoadSelectedRelease verifies the exact shape of the helper requested by the
// controller. Only the Rust selection needs the separately compiled crate inputs.
func LoadSelectedRelease(raw []byte, reviewedSHA256, family string, rustSource func() (RustHelperInputs, error)) (QualifiedRelease, error) {
	if err := checkManifestBytes(raw, reviewedSHA256); err != nil {
		return QualifiedRelease{}, err
	}
	switch family {
	case "go":
		document, err := decodeExactManifest[HelperPins](raw, []sourceRelease{currentRelease})
		if err != nil {
			return QualifiedRelease{}, err
		}
		return goRelease(raw, reviewedSHA256, document), nil
	case "rust":
		release, err := readRustRelease(raw, reviewedSHA256, []sourceRelease{currentRelease}, rustSource)
		if err != nil {
			return QualifiedRelease{}, err
		}
		if rustSource == nil {
			return QualifiedRelease{}, errors.New("compiled Rust helper inputs unavailable")
		}
		compiled, err := rustSource()
		if err != nil {
			return QualifiedRelease{}, err
		}
		release.rustHelper.current = func() (RustHelperInputs, error) { return compiled, nil }
		return release, nil
	default:
		return QualifiedRelease{}, fmt.Errorf("unknown OpenShell helper family %q", family)
	}
}

// QualificationFamily identifies the helper in a current qualification. Release
// tooling compares the result with the intended selection before publication.
func QualificationFamily(raw []byte, reviewedSHA256 string) (string, error) {
	if err := checkManifestBytes(raw, reviewedSHA256); err != nil {
		return "", err
	}
	family, err := manifestHelperFamily(raw)
	if err != nil {
		return "", err
	}
	if family == "go" {
		return validatedFamily[HelperPins](raw, family)
	}
	return validatedFamily[RustHelperPins](raw, family)
}

// manifestHelperFamily selects the decoder. Only the typed validation of the
// complete document can qualify the family identified by the discriminator.
func manifestHelperFamily(raw []byte) (string, error) {
	var shape struct {
		Pins struct {
			Helper map[string]json.RawMessage `json:"helper"`
		} `json:"pins"`
	}
	if err := json.Unmarshal(raw, &shape); err != nil {
		return "", err
	}
	_, goVersion := shape.Pins.Helper["go_version"]
	_, rustcVersion := shape.Pins.Helper["rustc_version"]
	if goVersion == rustcVersion {
		return "", errors.New("OpenShell qualification must select one helper family")
	}
	if goVersion {
		return "go", nil
	}
	return "rust", nil
}

func validatedFamily[H interface{ validate() error }](raw []byte, family string) (string, error) {
	if _, err := decodeExactManifest[H](raw, []sourceRelease{currentRelease}); err != nil {
		return "", err
	}
	return family, nil
}

func decodeExactManifest[H interface{ validate() error }](raw []byte, sources []sourceRelease) (manifestOf[H], error) {
	if err := checkManifestFields(raw, reflect.TypeFor[manifestOf[H]](), 0); err != nil {
		return manifestOf[H]{}, err
	}
	return decodeManifest[H](raw, sources)
}

func checkManifestBytes(raw []byte, reviewedSHA256 string) error {
	if len(raw) > 1<<20 || !lowerHex(reviewedSHA256, 32) || sha256Hex(raw) != reviewedSHA256 {
		return errors.New("OpenShell manifest differs from the reviewed qualification")
	}
	return checkJSONKeys(raw)
}

func decodeManifest[H interface{ validate() error }](raw []byte, sources []sourceRelease) (manifestOf[H], error) {
	var document manifestOf[H]
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return manifestOf[H]{}, fmt.Errorf("OpenShell manifest: %w", err)
	}
	if err := validateQualification(document, sources); err != nil {
		return manifestOf[H]{}, err
	}
	return document, nil
}

// sourceRelease is one OpenShell source this build can read: its version, the
// pinned upstream, the fixed first patch, the ordered patch names (the first
// two always present, then any contiguous prefix of the rest), and the
// bootstrap schema and protocol fixture its launches used.
type sourceRelease struct {
	version, upstreamCommit, upstreamTree string
	patch1Tree, patch1SHA256              string
	patchNames                            []string
	bootstrapSchema                       int
	protocolFixtureVersion                string
}

// currentRelease is the only source new boxes and helper installs accept.
var currentRelease = sourceRelease{
	version: qualifiedVersion, upstreamCommit: qualifiedUpstreamCommit, upstreamTree: qualifiedUpstreamTree,
	patch1Tree: qualifiedPatch1Tree, patch1SHA256: qualifiedPatch1SHA256,
	patchNames: []string{
		"unmediated-network.patch", "workspace-read-only.patch",
		qualifiedPatch3Name, qualifiedPatch4Name, qualifiedPatch5Name,
		qualifiedPatch6Name, qualifiedPatch7Name, qualifiedPatch8Name,
		readinessSSHLogsPatch,
	},
	bootstrapSchema: BootstrapSchema, protocolFixtureVersion: protocolFixtureVersion,
}

// recordedReleases are earlier sources that existing boxes may have recorded.
// A box keeps the runtime it was created with until it is recreated, so the
// build reads it, and stops, starts and restarts it, under that box's own
// source rules. They are never offered to a new box or helper install.
var recordedReleases = []sourceRelease{{
	// OpenShell 0.1.6 (upstream ac7f615c): releases v0.1.0–v0.3.0 recorded
	// four patches, v0.4.x nine. Patch 9 is upstream's #5650, part of v0.1.10.
	version: "0.1.6", upstreamCommit: "ac7f615cd12d5cc49cb16eb1f5f10ffeb1e90f47", upstreamTree: "c9c1f358cd6f68445c88b65a5e4983a5213e6bab",
	patch1Tree: "c7c8c2847caee9c477f23fc76242298f1ac2eff5", patch1SHA256: "3a1b73769d14d5d17af7d1a867db530870fbbcaf5f2b75e9a8328442d0c8e034",
	patchNames: []string{
		"unmediated-network.patch", "workspace-read-only.patch",
		qualifiedPatch3Name, qualifiedPatch4Name, qualifiedPatch5Name,
		qualifiedPatch6Name, qualifiedPatch7Name, qualifiedPatch8Name,
		qualifiedPatch9Name,
	},
	bootstrapSchema: 2, protocolFixtureVersion: "workspace-read-only-v1",
}, {
	// OpenShell 0.1.10 (upstream 152c59d3): v0.5.0 and later builds recorded
	// eight to ten patches. Upstream's #6276, part of v0.1.13, replaces patch 10.
	version: "0.1.10", upstreamCommit: "152c59d3178039e3fbb4a5595f9fff7216a6be92", upstreamTree: "7b67b7ce2816789aff4d334e1c4a9a0d7a7c1c9a",
	patch1Tree: "46bcd43d1ee03890d995f6605b5986d07818730c", patch1SHA256: "3c5a5700f4ec525b53c7584d5c78d01df3196595707a614609cb3c69f4cee1fa",
	patchNames: []string{
		"unmediated-network.patch", "workspace-read-only.patch",
		qualifiedPatch3Name, qualifiedPatch4Name, qualifiedPatch5Name,
		qualifiedPatch6Name, qualifiedPatch7Name, qualifiedPatch8Name,
		readinessSSHLogsPatch, missingSignalLogsPatch,
	},
	bootstrapSchema: 2, protocolFixtureVersion: "workspace-read-only-v2",
}}

// existingBoxReleases are the sources a box made by this or an earlier build
// may have recorded, whichever helper it uses.
func existingBoxReleases() []sourceRelease {
	return append([]sourceRelease{currentRelease}, recordedReleases...)
}

func (p ReleaseSourcePins) matches(r sourceRelease) bool {
	return p.Version == r.version && p.UpstreamCommit == r.upstreamCommit && p.UpstreamTree == r.upstreamTree &&
		p.BootstrapSchema == r.bootstrapSchema && p.ProtocolFixtureVersion == r.protocolFixtureVersion
}

// patchStack accepts the first two patches and a contiguous prefix of the
// later patches. Each patch follows the previous tree and the last ends at the
// fork tree.
func (p ReleaseSourcePins) patchStack(r sourceRelease) bool {
	if len(p.Patches) < 2 || len(p.Patches) > len(r.patchNames) {
		return false
	}
	if p.Patches[0].SHA256 != r.patch1SHA256 || p.Patches[0].ParentTree != p.UpstreamTree || p.Patches[0].Tree != r.patch1Tree {
		return false
	}
	for i, patch := range p.Patches {
		if patch.Name != r.patchNames[i] || !lowerHex(patch.SHA256, 32) || !lowerHex(patch.Tree, 20) {
			return false
		}
		if i > 0 && patch.ParentTree != p.Patches[i-1].Tree {
			return false
		}
	}
	return p.Patches[len(p.Patches)-1].Tree == p.ForkTree
}

// Manifest returns the exact reviewed bytes for a read-only runtime projection.
// Callers cannot mutate the retained qualification or reconstruct another JSON
// encoding that merely describes the same pins.
func (r QualifiedRelease) Manifest() []byte { return bytes.Clone(r.manifest) }

func sha256Hex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func validateQualification[H interface{ validate() error }](document manifestOf[H], sources []sourceRelease) error {
	p, q := document.Pins, document.Qualification
	subject, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if !lowerHex(q.SubjectSHA256, 32) || sha256Hex(subject) != q.SubjectSHA256 {
		return errors.New("OpenShell pins changed without a matching reviewed qualification record")
	}
	if err := layout.ValidateName("qualification", q.Revision); err != nil {
		return err
	}
	if !lowerHex(q.SourceProofSHA256, 32) || len(q.BuildProofSHA256) != 2 || len(p.Platforms) != 2 {
		return errors.New("OpenShell source/platform qualification is incomplete")
	}
	var source *sourceRelease
	for i := range sources {
		if p.matches(sources[i]) {
			source = &sources[i]
			break
		}
	}
	if source == nil || !lowerHex(p.ForkCommit, 20) || !lowerHex(p.ForkTree, 20) ||
		!lowerHex(p.ProtocolFixtureSHA256, 32) || !lowerHex(p.RegoSHA256, 32) {
		return errors.New("unqualified OpenShell source, bootstrap or protocol fixture version")
	}
	if !p.patchStack(*source) {
		return errors.New("unqualified or reordered OpenShell patch stack")
	}
	if err := p.Helper.validate(); err != nil {
		return err
	}
	for _, arch := range []string{"amd64", "arm64"} {
		platform, ok := p.Platforms[arch]
		if !ok || !lowerHex(q.BuildProofSHA256[arch], 32) || platform.BoundaryLoader == "" || platform.SupervisorLoader == "" {
			return errors.New("OpenShell architecture or loader qualification is incomplete")
		}
		if platform.Boundary.Member != "openshell-sandbox" || platform.Supervisor.Member != "openshell-supervisor" || platform.Boundary.URL == platform.Supervisor.URL {
			return errors.New("OpenShell supervisor/boundary pair is missing or mixed")
		}
		for _, artifact := range []Artifact{platform.Boundary, platform.Supervisor} {
			if err := artifact.validateHashes(); err != nil {
				return err
			}
			if _, err := embeddedArchiveName(artifact.URL); err != nil {
				return errors.New("OpenShell artifact must name an embedded release archive")
			}
		}
	}
	return nil
}

// Platform returns a copy of the validated, immutable pin pair. The selected
// architecture never falls back to another platform or to a legacy binary.
func (r QualifiedRelease) Platform(arch string) (PlatformArtifacts, error) {
	if r.manifestSHA256 == "" {
		return PlatformArtifacts{}, errors.New("OpenShell release is not qualified")
	}
	p, ok := r.pins.Platforms[arch]
	if !ok {
		return PlatformArtifacts{}, fmt.Errorf("OpenShell architecture %q is not qualified", arch)
	}
	return p, nil
}
