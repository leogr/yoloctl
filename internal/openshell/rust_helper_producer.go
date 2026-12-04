package openshell

import (
	"bytes"
	"debug/elf"
	"encoding/json"
	"errors"
	"io"
)

// RustHelperInputs is the source and lock identity used for Rust family drift.
// Compiler or output changes are separately bound by the release.
type RustHelperInputs struct {
	Schema             uint32 `json:"schema"`
	SourceSHA256       string `json:"source_sha256"`
	DependenciesSHA256 string `json:"dependencies_sha256"`
}

type RustHelperPins struct {
	Protocol          string              `json:"protocol"`
	Inputs            RustHelperInputs    `json:"inputs"`
	RustcVersion      string              `json:"rustc_version"`
	SourceProofSHA256 string              `json:"source_proof_sha256"`
	BuildProofSHA256  map[string]string   `json:"build_proof_sha256"`
	Platforms         map[string]Artifact `json:"platforms"`
}

type rustProducer struct {
	Inputs       RustHelperInputs `json:"inputs"`
	RustcVersion string           `json:"rustc_version"`
	Target       string           `json:"target"`
	Profile      string           `json:"profile"`
	OptLevel     string           `json:"opt_level"`
	Debug        string           `json:"debug"`
}

// CheckRustHelperProducer inspects the final ELF. The caller separately verifies
// the hash of the selected executable and its reviewed release evidence.
func CheckRustHelperProducer(reader io.ReaderAt, pins RustHelperPins, arch string) error {
	loader, err := ELFContract(reader, arch)
	if err != nil {
		return err
	}
	if loader != "static" {
		return errors.New("expected a static Rust helper executable")
	}
	file, err := elf.NewFile(reader)
	if err != nil {
		return err
	}
	section := file.Section(".yoloctl.producer")
	if section == nil {
		return errors.New("missing Rust helper producer section")
	}
	raw, err := section.Data()
	if err != nil {
		return err
	}
	raw, ok := bytes.CutPrefix(raw, []byte("yoloctl-openshell-helper\nrelease-abort\n"))
	if !ok {
		return errors.New("wrong Rust command or compilation mode")
	}
	if err := checkJSONKeys(raw); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var facts rustProducer
	if err := decoder.Decode(&facts); err != nil {
		return err
	}
	target := map[string]string{"amd64": "x86_64-unknown-linux-musl", "arm64": "aarch64-unknown-linux-musl"}[arch]
	if facts.Inputs.Schema != 1 || !lowerHex(facts.Inputs.SourceSHA256, 32) || !lowerHex(facts.Inputs.DependenciesSHA256, 32) ||
		facts.Inputs != pins.Inputs || facts.RustcVersion == "" || facts.RustcVersion != pins.RustcVersion || facts.Target != target ||
		facts.Profile != "release" || facts.OptLevel != "3" || facts.Debug != "false" {
		return errors.New("compiled Rust helper differs from qualification")
	}
	return nil
}
