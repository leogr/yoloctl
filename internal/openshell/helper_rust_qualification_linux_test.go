package openshell

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	rustinputs "github.com/leogr/yoloctl/helpers/openshell-rust"
)

// A synthetic Rust helper replaces the helper in the existing qualification
// fixture. The common pins use the production controller's field order.
func TestRustQualification(t *testing.T) {
	peer := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if peer == "" {
		t.Skip("requires the Rust library test executable")
	}
	identity, err := rustinputs.Current()
	if err != nil {
		t.Fatal(err)
	}
	encode := func(v any) []byte {
		t.Helper()
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for _, name := range []string{"complete", "outer-digest", "subject", "tree-chain", "helper-digest", "producer-input", "compiler", "absent-architecture", "mixed-helper", "nonrelease-profile"} {
		t.Run(name, func(t *testing.T) {
			doc := releaseFixture(t)
			old := doc.Pins.Helper
			pins := RustHelperPins{Protocol: old.Protocol, Inputs: RustHelperInputs(identity), RustcVersion: "rustc fixture",
				SourceProofSHA256: old.SourceProofSHA256, BuildProofSHA256: old.BuildProofSHA256, Platforms: old.Platforms}
			arch := runtime.GOARCH
			helperDigest := pins.Platforms[arch].BinarySHA256
			other := "amd64"
			if arch == other {
				other = "arm64"
			}
			facts := rustProducer{Inputs: pins.Inputs, RustcVersion: pins.RustcVersion, Target: map[string]string{"amd64": "x86_64-unknown-linux-musl", "arm64": "aarch64-unknown-linux-musl"}[arch], Profile: "release", OptLevel: "3", Debug: "false"}
			switch name {
			case "tree-chain":
				doc.Pins.Patches[1].ParentTree = strings.Repeat("3", 40)
			case "helper-digest":
				helperDigest = strings.Repeat("7", 64)
			case "producer-input":
				facts.Inputs.DependenciesSHA256 = strings.Repeat("1", 64)
			case "compiler":
				facts.RustcVersion = "different compiler"
			case "absent-architecture":
				delete(pins.Platforms, other)
			case "nonrelease-profile":
				facts.Profile = "debug"
			}
			subject := encode(RustReleasePins{ReleaseSourcePins: doc.Pins.ReleaseSourcePins, Helper: pins})
			if name == "mixed-helper" {
				var mixed map[string]any
				if err := json.Unmarshal(subject, &mixed); err != nil {
					t.Fatal(err)
				}
				mixed["helper"].(map[string]any)["go_version"] = "go1.27.4"
				subject = encode(mixed)
			}
			doc.Qualification.SubjectSHA256 = sha256Hex(subject)
			if name == "subject" {
				doc.Qualification.SubjectSHA256 = strings.Repeat("0", 64)
			}
			manifest := encode(struct {
				Pins          json.RawMessage     `json:"pins"`
				Qualification QualificationRecord `json:"qualification"`
			}{subject, doc.Qualification})
			selected := sha256Hex(manifest)
			if name == "outer-digest" {
				selected = strings.Repeat("1", 64)
			}
			family, err := QualificationFamily(manifest, selected)
			// The separate launch and ELF checks below bind the selected binary
			// and its producer. These values do not change the manifest itself.
			validManifest := name == "complete" || name == "helper-digest" || name == "producer-input" || name == "compiler" || name == "nonrelease-profile"
			if validManifest != (err == nil) || validManifest && family != "rust" {
				t.Fatalf("qualification family = %q, error = %v", family, err)
			}
			dir := t.TempDir()
			for file, data := range map[string][]byte{"manifest.json": manifest, "selected-manifest": []byte(selected), "selected-helper": []byte(helperDigest),
				"producer": append([]byte("yoloctl-openshell-helper\nrelease-abort\n"), encode(facts)...)} {
				if err := os.WriteFile(filepath.Join(dir, file), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			raw := rustLibraryFixture(t, peer, dir, "qualification::tests::controller_qualification", "")
			if name != "complete" {
				if raw != "null" {
					t.Fatal("Rust accepted an inconsistent release", name)
				}
				return
			}
			var got struct {
				Qualification, Helper, Rego string
				Platform                    PlatformArtifacts
			}
			if err := json.Unmarshal([]byte(raw), &got); err != nil {
				t.Fatal(err)
			}
			if got.Qualification != selected || got.Helper != helperDigest || got.Rego != doc.Pins.RegoSHA256 || got.Platform != doc.Pins.Platforms[arch] {
				t.Fatal("wrong selected release")
			}
		})
	}
}
