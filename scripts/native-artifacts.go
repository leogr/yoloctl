//go:build ignore

// Native-box artifacts the yoloctl build embeds (internal/nativeartifacts).
//
//	go run ./scripts/native-artifacts.go reproduce
//	go run ./scripts/native-artifacts.go reproduce-rust
//	go run ./scripts/native-artifacts.go qualify INPUTS ARCHIVE_DIR EVIDENCE_DIR
//
// reproduce builds every architecture twice into separate private outputs,
// the second with a fresh build cache, compares bytes and descriptors, prints
// the recipe/toolchain/source/binary results as JSON and removes its outputs.
//
// qualify prepares a build that can run native boxes: it copies the built
// OpenShell sandbox/supervisor archives named in INPUTS from ARCHIVE_DIR into
// the embed directory after checking their archive and binary hashes, builds
// and packs both helper families for each architecture, and validates each
// qualification before writing the Go and Rust selections in separate directories.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	helperinputs "github.com/leogr/yoloctl"
	rustinputs "github.com/leogr/yoloctl/helpers/openshell-rust"
	"github.com/leogr/yoloctl/internal/openshell"
)

// helperBuild records one helper build: its bytes and what produced them.
type helperBuild struct {
	Schema       int    `json:"schema"`
	Name         string `json:"name"`
	Arch         string `json:"arch"`
	BinarySHA256 string `json:"binary_sha256"`
	SourceSHA256 string `json:"source_sha256"`
	RecipeSHA256 string `json:"recipe_sha256"`
	Toolchain    string `json:"toolchain"`
}

type recipe struct {
	Schema        int      `json:"schema"`
	Command       string   `json:"command"`
	GOOS          string   `json:"goos"`
	CGOEnabled    string   `json:"cgo_enabled"`
	Architectures []string `json:"architectures"`
	Flags         []string `json:"flags"`
	Modules       []string `json:"modules"`
}

func main() {
	var err error
	switch {
	case len(os.Args) == 2 && os.Args[1] == "reproduce":
		err = reproduce()
	case len(os.Args) == 2 && os.Args[1] == "reproduce-rust":
		err = reproduceRust()
	case len(os.Args) == 5 && os.Args[1] == "qualify":
		err = qualify(os.Args[2], os.Args[3], os.Args[4])
	default:
		err = fmt.Errorf("usage: native-artifacts reproduce | reproduce-rust | qualify INPUTS ARCHIVE_DIR EVIDENCE_DIR")
	}
	if err != nil {
		fail(err)
	}
}

func reproduce() error {
	temporary, err := os.MkdirTemp("", "yoloctl-native-reproduce-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(temporary) }()
	first, second, cache := filepath.Join(temporary, "first"), filepath.Join(temporary, "second"), filepath.Join(temporary, "cache")
	for _, dir := range []string{first, second, cache} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			return err
		}
	}
	a, err := buildHelper(first, nil)
	if err != nil {
		return err
	}
	// The second build cannot reuse the first one's compiled packages.
	b, err := buildHelper(second, []string{"GOCACHE=" + cache})
	if err != nil {
		return err
	}
	result := map[string]any{"name": "openshell-helper"}
	archs := map[string]any{}
	for i, d := range a {
		x, err := os.ReadFile(filepath.Join(first, d.Name+"-linux-"+d.Arch))
		if err != nil {
			return err
		}
		y, err := os.ReadFile(filepath.Join(second, d.Name+"-linux-"+d.Arch))
		if err != nil {
			return err
		}
		if !slices.Equal(x, y) || d != b[i] {
			return fmt.Errorf("helper linux/%s is not reproducible: %s vs %s", d.Arch, d.BinarySHA256, b[i].BinarySHA256)
		}
		archs[d.Arch] = map[string]string{"binary_sha256": d.BinarySHA256}
		result["source_sha256"], result["recipe_sha256"], result["toolchain"] = d.SourceSHA256, d.RecipeSHA256, d.Toolchain
	}
	result["architectures"], result["reproducible"] = archs, true
	out, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(out))
	return nil
}

// The descriptor is the per-architecture build evidence used by qualification.
// The archive basename identifies the family. Its only member has the same
// projected name in both families.
type rustHelperBuild struct {
	Arch            string                     `json:"arch"`
	RustcVersion    string                     `json:"rustc_version"`
	Inputs          openshell.RustHelperInputs `json:"inputs"`
	Artifact        openshell.Artifact         `json:"artifact"`
	binary, archive []byte
}

func buildRustHelpers() ([]rustHelperBuild, error) {
	work, err := os.MkdirTemp("", "yoloctl-rust-helper-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(work) }()
	builder := exec.Command("python3", "helpers/openshell-rust/build-release.py", work)
	builder.Stderr = os.Stderr
	output, err := builder.Output()
	if err != nil {
		return nil, fmt.Errorf("build Rust helpers: %w", err)
	}
	compiler := strings.TrimSpace(string(output))
	identity, err := rustinputs.Current()
	if err != nil {
		return nil, err
	}
	pins := openshell.RustHelperPins{Inputs: openshell.RustHelperInputs(identity), RustcVersion: compiler}
	var builds []rustHelperBuild
	for _, platform := range []struct{ arch, target string }{
		{"amd64", "x86_64-unknown-linux-musl"}, {"arm64", "aarch64-unknown-linux-musl"},
	} {
		binary, err := os.ReadFile(filepath.Join(work, "target", platform.target, "release", openshell.HelperMember))
		if err != nil {
			return nil, err
		}
		if err := openshell.CheckRustHelperProducer(bytes.NewReader(binary), pins, platform.arch); err != nil {
			return nil, fmt.Errorf("inspect Rust helper linux/%s: %w", platform.arch, err)
		}
		archive, err := packArchive(openshell.HelperMember, binary)
		if err != nil {
			return nil, err
		}
		artifact := openshell.Artifact{URL: openshell.EmbeddedArchivePrefix + "openshell-helper-rust-" + platform.arch + ".tar.gz",
			ArchiveSHA256: sum(archive), BinarySHA256: sum(binary), Member: openshell.HelperMember}
		builds = append(builds, rustHelperBuild{Arch: platform.arch, RustcVersion: compiler, Inputs: pins.Inputs,
			Artifact: artifact, binary: binary, archive: archive})
	}
	return builds, nil
}

func reproduceRust() error {
	first, err := buildRustHelpers()
	if err != nil {
		return err
	}
	second, err := buildRustHelpers()
	if err != nil {
		return err
	}
	for i, built := range first {
		other := second[i]
		if !bytes.Equal(built.binary, other.binary) || !bytes.Equal(built.archive, other.archive) {
			return fmt.Errorf("Rust helper linux/%s did not reproduce: binary %s vs %s, archive %s vs %s", built.Arch,
				built.Artifact.BinarySHA256, other.Artifact.BinarySHA256, built.Artifact.ArchiveSHA256, other.Artifact.ArchiveSHA256)
		}
		if err := openshell.VerifyArchive(bytes.NewReader(built.archive), built.Artifact, io.Discard); err != nil {
			return fmt.Errorf("Rust helper archive linux/%s: %w", built.Arch, err)
		}
	}
	descriptor, err := json.MarshalIndent(first, "", "  ")
	if err != nil {
		return err
	}
	other, err := json.MarshalIndent(second, "", "  ")
	if err != nil {
		return err
	}
	if !bytes.Equal(descriptor, other) {
		return fmt.Errorf("Rust helper build descriptors differ")
	}
	fmt.Println(string(descriptor))
	return nil
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "native-artifacts:", err)
	os.Exit(1)
}

func sum(raw []byte) string {
	s := sha256.Sum256(raw)
	return hex.EncodeToString(s[:])
}

func buildHelper(dir string, env []string) ([]helperBuild, error) {
	rawRecipe, err := os.ReadFile("helpers/openshell-go/_src/scripts/openshell-helper-recipe.json")
	if err != nil {
		return nil, err
	}
	var r recipe
	var built []helperBuild
	if err := json.Unmarshal(rawRecipe, &r); err != nil {
		return nil, err
	}
	if r.Schema != 1 || r.GOOS != "linux" || r.CGOEnabled != "0" || r.Command == "" {
		return nil, fmt.Errorf("unsupported helper recipe")
	}
	// The identity of this checkout, as the consuming CLI will compile it.
	current, err := helperinputs.Current()
	if err != nil {
		return nil, err
	}
	for _, arch := range r.Architectures {
		base := filepath.Join(dir, "openshell-helper"+"-linux-"+arch)
		staged := base + ".tmp"
		args := append([]string{"build"}, r.Flags...)
		args = append(args, "-o", staged, "./"+r.Command)
		cmd := exec.Command("python3", append([]string{"scripts/openshell_go_source.py", "go"}, args...)...)
		// Both shipping Go executables record GOEXPERIMENT=nodwarf5 in their build info.
		cmd.Env = append(append(os.Environ(), "GOOS="+r.GOOS, "GOARCH="+arch, "CGO_ENABLED="+r.CGOEnabled, "GOFLAGS=", "GOEXPERIMENT=nodwarf5"), env...)
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("build helper linux/%s: %w", arch, err)
		}
		binary, err := os.ReadFile(staged)
		if err != nil {
			return nil, err
		}
		info, err := buildinfo.ReadFile(staged)
		if err != nil {
			return nil, fmt.Errorf("helper linux/%s build info: %w", arch, err)
		}
		// The accepted producer check: static ELF, architecture, command path,
		// recipe settings and module versions of the actual bytes.
		file, err := os.Open(staged)
		if err != nil {
			return nil, err
		}
		goVersion := openshell.HelperGoVersion(info.GoVersion)
		err = openshell.CheckHelperProducer(file, openshell.HelperPins{Inputs: current, GoVersion: goVersion}, arch)
		_ = file.Close()
		if err != nil {
			return nil, fmt.Errorf("helper linux/%s: %w", arch, err)
		}
		d := helperBuild{
			Schema: 1, Name: "openshell-helper", Arch: arch,
			BinarySHA256: sum(binary), SourceSHA256: current.SourceSHA256, RecipeSHA256: sum(rawRecipe), Toolchain: goVersion,
		}
		built = append(built, d)
		descriptor, err := json.MarshalIndent(d, "", "  ")
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(base+".json.tmp", append(descriptor, '\n'), 0o644); err != nil {
			return nil, err
		}
		// Publish the binary before its descriptor: a reader that sees the
		// descriptor sees the bytes it describes.
		if err := os.Rename(staged, base); err != nil {
			return nil, err
		}
		if err := os.Rename(base+".json.tmp", base+".json"); err != nil {
			return nil, err
		}
	}
	return built, nil
}

// embedDir is where every yoloctl binary embeds its qualified archives.
const embedDir = "internal/nativeartifacts/embedded"

type archiveInput struct {
	Archive       string `json:"archive"`
	ArchiveSHA256 string `json:"archive_sha256"`
	BinarySHA256  string `json:"binary_sha256"`
}

// platformInput is one architecture's pair; its loader contracts are read
// from the actual binaries, never typed in.
type platformInput struct {
	Boundary   archiveInput `json:"boundary"`
	Supervisor archiveInput `json:"supervisor"`
}

// qualifyInputs are the facts of the built OpenShell pair a build qualifies.
// Proofs name real evidence files whose sha256 the manifest records, and the
// Rego is the verified pair's policy, checked in under third_party/openshell.
type qualifyInputs struct {
	Revision   string `json:"revision"`
	ForkCommit string `json:"fork_commit"`
	ForkTree   string `json:"fork_tree"`
	// The fork's second patch is identified by its recorded sha256; the
	// named record (e.g. the signed source pin) must contain that value.
	Patch2SHA256 string `json:"patch2_sha256"`
	Patch2Record string `json:"patch2_record"`
	// A local build with patches after the second names the second patch's
	// tree and each later patch; their hashes must be in the same record.
	Patch2Tree   string                   `json:"patch2_tree,omitempty"`
	ExtraPatches []extraPatch             `json:"extra_patches,omitempty"`
	SourceProof  string                   `json:"source_proof"`
	BuildProofs  map[string]string        `json:"build_proofs"`
	Rego         string                   `json:"rego"`
	Platforms    map[string]platformInput `json:"platforms"`
}

type extraPatch struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Tree   string `json:"tree"`
}

// evidenceDir resolves the evidence and record paths named in the inputs.
var evidenceDir = "."

// evidence is the sha256 of a named, existing evidence file.
func evidence(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("an evidence file must be named")
	}
	raw, err := os.ReadFile(filepath.Join(evidenceDir, path))
	if err != nil {
		return "", fmt.Errorf("evidence %s: %w", path, err)
	}
	return sum(raw), nil
}

// bindToSourcePins refuses inputs that describe another source than the one
// this checkout builds: the upstream in third_party/openshell/pins.json must be
// the source constants' upstream, and the inputs must name exactly its ordered
// patch chain (hashes and result trees), its final tree and its Rego file.
// Otherwise the version and upstream identity taken from the constants could
// be paired with archives built from different sources.
func bindToSourcePins(in qualifyInputs, fixed map[string]string) error {
	raw, err := os.ReadFile("third_party/openshell/pins.json")
	if err != nil {
		return err
	}
	var pins struct {
		Upstream struct {
			Commit string `json:"commit"`
			Tree   string `json:"tree"`
		} `json:"upstream"`
		Patches []struct {
			File       string `json:"file"`
			SHA256     string `json:"sha256"`
			ResultTree string `json:"result_tree"`
		} `json:"patches"`
		Rego struct {
			File string `json:"file"`
		} `json:"rego"`
	}
	if err := json.Unmarshal(raw, &pins); err != nil {
		return fmt.Errorf("third_party/openshell/pins.json: %w", err)
	}
	differs := func(what string) error {
		return fmt.Errorf("inputs describe another OpenShell source than third_party/openshell/pins.json (%s); qualify the local build with make build", what)
	}
	if pins.Upstream.Commit != fixed["qualifiedUpstreamCommit"] || pins.Upstream.Tree != fixed["qualifiedUpstreamTree"] {
		return fmt.Errorf("third_party/openshell/pins.json and internal/openshell/release.go name different upstream sources")
	}
	if len(pins.Patches) < 2 || pins.Patches[0].SHA256 != fixed["qualifiedPatch1SHA256"] || pins.Patches[0].ResultTree != fixed["qualifiedPatch1Tree"] {
		return fmt.Errorf("third_party/openshell/pins.json and internal/openshell/release.go name different first patches")
	}
	if len(in.ExtraPatches) != len(pins.Patches)-2 {
		return differs("patch count")
	}
	if in.Patch2SHA256 != pins.Patches[1].SHA256 || (len(in.ExtraPatches) > 0 && in.Patch2Tree != pins.Patches[1].ResultTree) {
		return differs("second patch")
	}
	for i, p := range in.ExtraPatches {
		want := pins.Patches[i+2]
		if p.SHA256 != want.SHA256 || p.Tree != want.ResultTree || !strings.HasSuffix(want.File, "-"+p.Name) {
			return differs("patch " + p.Name)
		}
	}
	if in.ForkTree != pins.Patches[len(pins.Patches)-1].ResultTree {
		return differs("final tree")
	}
	if filepath.Clean(in.Rego) != "third_party/openshell/"+pins.Rego.File {
		return differs("Rego file")
	}
	return nil
}

// sourceConstant reads a fixed qualification constant from the Go source, so
// the manifest carries the values the loader itself validates against.
func sourceConstant(name string) (string, error) {
	raw, err := os.ReadFile("internal/openshell/release.go")
	if err != nil {
		return "", err
	}
	m := regexp.MustCompile(`\b` + name + `\s*=\s*"([^"]+)"`).FindSubmatch(raw)
	if m == nil {
		return "", fmt.Errorf("missing source constant %s", name)
	}
	return string(m[1]), nil
}

func qualify(inputsPath, archiveDir, evidenceRoot string) error {
	evidenceDir = evidenceRoot
	raw, err := os.ReadFile(inputsPath)
	if err != nil {
		return err
	}
	var in qualifyInputs
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		return fmt.Errorf("%s: %w", inputsPath, err)
	}
	fixed := map[string]string{}
	for _, name := range []string{"qualifiedVersion", "qualifiedUpstreamCommit", "qualifiedUpstreamTree", "qualifiedPatch1Tree", "qualifiedPatch1SHA256", "protocolFixtureVersion"} {
		if fixed[name], err = sourceConstant(name); err != nil {
			return err
		}
	}
	if err := bindToSourcePins(in, fixed); err != nil {
		return fmt.Errorf("%s: %w", inputsPath, err)
	}
	if clean := filepath.Clean(in.Rego); filepath.IsAbs(clean) || !strings.HasPrefix(clean, "third_party/openshell/") {
		return fmt.Errorf("rego %q must be a checked-in file under third_party/openshell/", in.Rego)
	}
	rego, err := os.ReadFile(in.Rego)
	if err != nil {
		return err
	}
	record, err := os.ReadFile(filepath.Join(evidenceDir, in.Patch2Record))
	if err != nil {
		return fmt.Errorf("patch2 record: %w", err)
	}
	if len(in.Patch2SHA256) != 64 || !bytes.Contains(record, []byte(in.Patch2SHA256)) {
		return fmt.Errorf("patch2_sha256 is not recorded in %s", in.Patch2Record)
	}
	sourceProof, err := evidence(in.SourceProof)
	if err != nil {
		return err
	}
	buildProofs := map[string]string{}
	for arch, path := range in.BuildProofs {
		if buildProofs[arch], err = evidence(path); err != nil {
			return err
		}
	}
	fixture, err := os.ReadFile("third_party/openshell/bootstrap-fixture.json")
	if err != nil {
		return err
	}
	patches, err := patchChain(in, fixed, record)
	if err != nil {
		return err
	}
	common := openshell.ReleaseSourcePins{
		Version: fixed["qualifiedVersion"], UpstreamCommit: fixed["qualifiedUpstreamCommit"], UpstreamTree: fixed["qualifiedUpstreamTree"],
		ForkCommit: in.ForkCommit, ForkTree: in.ForkTree,
		Patches:   patches,
		Platforms: map[string]openshell.PlatformArtifacts{}, RegoSHA256: sum(rego), BootstrapSchema: openshell.BootstrapSchema,
		ProtocolFixtureVersion: fixed["protocolFixtureVersion"], ProtocolFixtureSHA256: sum(fixture),
	}
	// OpenShell pair: copy each built archive in only after its archive and
	// member binary hashes match the inputs.
	for arch, p := range in.Platforms {
		var pair openshell.PlatformArtifacts
		for _, role := range []struct {
			in     archiveInput
			member string
			out    *openshell.Artifact
			loader *string
		}{{p.Boundary, "openshell-sandbox", &pair.Boundary, &pair.BoundaryLoader}, {p.Supervisor, "openshell-supervisor", &pair.Supervisor, &pair.SupervisorLoader}} {
			artifact := openshell.Artifact{URL: openshell.EmbeddedArchivePrefix + role.in.Archive, ArchiveSHA256: role.in.ArchiveSHA256, BinarySHA256: role.in.BinarySHA256, Member: role.member}
			archive, err := os.ReadFile(filepath.Join(archiveDir, filepath.Base(role.in.Archive)))
			if err != nil {
				return err
			}
			var binary bytes.Buffer
			if err := openshell.VerifyArchive(bytes.NewReader(archive), artifact, &binary); err != nil {
				return fmt.Errorf("%s: %w", role.in.Archive, err)
			}
			// The same ELF contract the installer checks on the installed file.
			if *role.loader, err = openshell.ELFContract(bytes.NewReader(binary.Bytes()), arch); err != nil {
				return fmt.Errorf("%s: %w", role.in.Archive, err)
			}
			if err := writeEmbedded(role.in.Archive, archive); err != nil {
				return err
			}
			*role.out = artifact
		}
		common.Platforms[arch] = pair
	}
	// Helper: this checkout's static helper for both architectures, packed as
	// the single-member archive the installer verifies.
	temporary, err := os.MkdirTemp("", "yoloctl-native-qualify-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(temporary) }()
	built, err := buildHelper(temporary, nil)
	if err != nil {
		return err
	}
	current, err := helperinputs.Current()
	if err != nil {
		return err
	}
	reproduction, err := json.Marshal(built)
	if err != nil {
		return err
	}
	goHelper := openshell.HelperPins{Protocol: openshell.HelperProtocol, Inputs: current, GoVersion: built[0].Toolchain,
		SourceProofSHA256: sum(reproduction), BuildProofSHA256: map[string]string{}, Platforms: map[string]openshell.Artifact{}}
	for _, d := range built {
		binary, err := os.ReadFile(filepath.Join(temporary, d.Name+"-linux-"+d.Arch))
		if err != nil {
			return err
		}
		archive, err := packArchive(openshell.HelperMember, binary)
		if err != nil {
			return err
		}
		name := "yoloctl-openshell-helper-linux-" + d.Arch + ".tar.gz"
		if err := writeEmbedded(name, archive); err != nil {
			return err
		}
		descriptor, err := json.Marshal(d)
		if err != nil {
			return err
		}
		goHelper.BuildProofSHA256[d.Arch] = sum(descriptor)
		goHelper.Platforms[d.Arch] = openshell.Artifact{URL: openshell.EmbeddedArchivePrefix + name, ArchiveSHA256: sum(archive), BinarySHA256: d.BinarySHA256, Member: openshell.HelperMember}
	}
	rustBuilds, err := buildRustHelpers()
	if err != nil {
		return err
	}
	rustEvidence, err := json.Marshal(rustBuilds)
	if err != nil {
		return err
	}
	rustHelper := openshell.RustHelperPins{Protocol: openshell.HelperProtocol, Inputs: rustBuilds[0].Inputs,
		RustcVersion: rustBuilds[0].RustcVersion, SourceProofSHA256: sum(rustEvidence),
		BuildProofSHA256: map[string]string{}, Platforms: map[string]openshell.Artifact{}}
	for _, built := range rustBuilds {
		if err := writeEmbedded(strings.TrimPrefix(built.Artifact.URL, openshell.EmbeddedArchivePrefix), built.archive); err != nil {
			return err
		}
		raw, err := json.Marshal(built)
		if err != nil {
			return err
		}
		rustHelper.BuildProofSHA256[built.Arch] = sum(raw)
		rustHelper.Platforms[built.Arch] = built.Artifact
	}
	evidence := openshell.QualificationRecord{Revision: in.Revision, SourceProofSHA256: sourceProof, BuildProofSHA256: buildProofs}
	if err := publishSelection("rust", openshell.RustReleasePins{ReleaseSourcePins: common, Helper: rustHelper}, evidence, rego); err != nil {
		return err
	}
	return publishSelection("go", openshell.ReleasePins{ReleaseSourcePins: common, Helper: goHelper}, evidence, rego)
}

func publishSelection[H any](family string, pins openshell.ReleaseSubject[H], evidence openshell.QualificationRecord, rego []byte) error {
	subject, err := json.Marshal(pins)
	if err != nil {
		return err
	}
	evidence.SubjectSHA256 = sum(subject)
	manifest, err := json.Marshal(struct {
		Pins          openshell.ReleaseSubject[H]   `json:"pins"`
		Qualification openshell.QualificationRecord `json:"qualification"`
	}{pins, evidence})
	if err != nil {
		return err
	}
	digest := sum(manifest)
	actual, err := openshell.QualificationFamily(manifest, digest)
	if err != nil {
		return fmt.Errorf("assembled manifest is not a valid qualification: %w", err)
	}
	if actual != family {
		return fmt.Errorf("assembled %s helper for %s selection", actual, family)
	}
	return writeSelection(family, manifest, digest, rego)
}

func writeEmbedded(name string, raw []byte) error {
	path := filepath.Join(embedDir, name)
	if err := os.WriteFile(path+".tmp", raw, 0o644); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// packArchive is a deterministic gzip tar holding exactly one regular file.
func packArchive(member string, binary []byte) ([]byte, error) {
	var out bytes.Buffer
	gz, err := gzip.NewWriterLevel(&out, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: member, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(binary)), ModTime: time.Unix(0, 0), Format: tar.FormatUSTAR}); err != nil {
		return nil, err
	}
	if _, err := tw.Write(binary); err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Each helper has a separate embedded selection. Keep the existing directory
// for Go builds and recorded Go manifests. Each file is replaced atomically.
func writeSelection(family string, manifest []byte, digest string, rego []byte) error {
	dir := filepath.Join(embedDir, "selection")
	if family == "rust" {
		dir = filepath.Join(embedDir, "selection-rust")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, f := range []struct {
		name string
		raw  []byte
	}{{"manifest.json", manifest}, {"manifest.sha256", []byte(digest)}, {"sandbox-policy.rego", rego}} {
		temporary := filepath.Join(dir, "."+f.name+".tmp")
		if err := os.WriteFile(temporary, f.raw, 0o644); err != nil {
			return err
		}
		if err := os.Rename(temporary, filepath.Join(dir, f.name)); err != nil {
			return err
		}
	}
	return nil
}

// patchChain is the ordered qualified patch stack: the fixed first patch, the
// second, then any later patches, each parented on the previous tree and the
// last ending at the fork tree. Every later patch hash is in the record.
func patchChain(in qualifyInputs, fixed map[string]string, record []byte) ([]openshell.SourcePatch, error) {
	patches := []openshell.SourcePatch{
		{Name: "unmediated-network.patch", SHA256: fixed["qualifiedPatch1SHA256"], ParentTree: fixed["qualifiedUpstreamTree"], Tree: fixed["qualifiedPatch1Tree"]},
	}
	if len(in.ExtraPatches) == 0 {
		return append(patches, openshell.SourcePatch{Name: "workspace-read-only.patch", SHA256: in.Patch2SHA256, ParentTree: fixed["qualifiedPatch1Tree"], Tree: in.ForkTree}), nil
	}
	if in.Patch2Tree == "" {
		return nil, fmt.Errorf("extra_patches require patch2_tree")
	}
	patches = append(patches, openshell.SourcePatch{Name: "workspace-read-only.patch", SHA256: in.Patch2SHA256, ParentTree: fixed["qualifiedPatch1Tree"], Tree: in.Patch2Tree})
	for _, p := range in.ExtraPatches {
		if len(p.SHA256) != 64 || !bytes.Contains(record, []byte(p.SHA256)) {
			return nil, fmt.Errorf("patch %s sha256 is not recorded in %s", p.Name, in.Patch2Record)
		}
		patches = append(patches, openshell.SourcePatch{Name: p.Name, SHA256: p.SHA256, ParentTree: patches[len(patches)-1].Tree, Tree: p.Tree})
	}
	if patches[len(patches)-1].Tree != in.ForkTree {
		return nil, fmt.Errorf("last patch tree %s differs from fork_tree %s", patches[len(patches)-1].Tree, in.ForkTree)
	}
	return patches, nil
}
