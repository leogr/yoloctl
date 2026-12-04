package openshell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	rustinputs "github.com/leogr/yoloctl/helpers/openshell-rust"
	"github.com/leogr/yoloctl/internal/nativeartifacts"
)

func rustInstallInputs() (RustHelperInputs, error) {
	cur, err := rustinputs.Current()
	return RustHelperInputs(cur), err
}

func fetchPublishedHelper(_ context.Context, url string) (io.ReadCloser, error) {
	name, err := embeddedArchiveName(url)
	if err != nil {
		return nil, err
	}
	raw, err := nativeartifacts.ReleaseArchive(name)
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(raw)), nil
}

// Exercise the same installation transaction for both qualified architectures
// without executing them. Ordinary source builds have no embedded release.
func TestPublishedHelperInstallation(t *testing.T) {
	for _, family := range []string{"go", "rust"} {
		t.Run(family, func(t *testing.T) {
			read := nativeartifacts.Selection
			if family == "rust" {
				read = nativeartifacts.RustSelection
			}
			raw, hash, _, err := read()
			if err != nil {
				t.Fatal(err)
			}
			if len(raw) == 0 && hash == "" {
				t.Skip("requires make native-embed")
			}
			release, err := LoadSelectedRelease(raw, hash, family, rustInstallInputs)
			if err != nil {
				t.Fatal(err)
			}
			// Compute the expected legacy or Rust receipt from the public pins.
			var doc struct {
				Pins struct {
					Helper struct {
						Inputs       json.RawMessage `json:"inputs"`
						Protocol     string          `json:"protocol"`
						GoVersion    string          `json:"go_version"`
						RustcVersion string          `json:"rustc_version"`
					} `json:"helper"`
				} `json:"pins"`
			}
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			for _, arch := range []string{"amd64", "arm64"} {
				t.Run(arch, func(t *testing.T) {
					root := helperTestRoot(t, release)
					install := func(fetch ArtifactFetcher) error {
						return installHelperAt(t.Context(), root, release, arch, fetch, os.Geteuid(), os.Getegid())
					}
					if err := install(fetchPublishedHelper); err != nil {
						t.Fatal(err)
					}
					artifact, err := release.Helper(arch)
					if err != nil {
						t.Fatal(err)
					}
					dir := filepath.Join(root.Name(), artifact.BinarySHA256)
					file := filepath.Join(dir, HelperMember)
					before, err := os.Stat(file)
					if err != nil {
						t.Fatal(err)
					}
					rawReceipt, err := os.ReadFile(filepath.Join(dir, "helper.json"))
					if err != nil {
						t.Fatal(err)
					}
					want, err := json.Marshal(struct {
						Architecture string          `json:"architecture"`
						BinarySHA256 string          `json:"binary_sha256"`
						Protocol     string          `json:"protocol"`
						Inputs       json.RawMessage `json:"inputs"`
						GoVersion    string          `json:"go_version,omitempty"`
						RustcVersion string          `json:"rustc_version,omitempty"`
					}{arch, artifact.BinarySHA256, doc.Pins.Helper.Protocol, doc.Pins.Helper.Inputs, doc.Pins.Helper.GoVersion, doc.Pins.Helper.RustcVersion})
					if err != nil || !bytes.Equal(rawReceipt, want) {
						t.Fatalf("wrong installed %s helper receipt: %v", family, err)
					}
					noFetch := func(context.Context, string) (io.ReadCloser, error) {
						t.Error("fetched archive during reuse")
						return nil, errors.New("unexpected fetch")
					}
					if err := install(noFetch); err != nil {
						t.Fatal(err)
					}
					after, err := os.Stat(file)
					if err != nil || !os.SameFile(before, after) {
						t.Fatal("replaced installed helper", err)
					}
					receipt := filepath.Join(dir, "helper.json")
					if err := os.Chmod(receipt, 0644); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(receipt, append(rawReceipt, '\n'), 0444); err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(receipt, 0444); err != nil {
						t.Fatal(err)
					}
					if err := install(noFetch); err == nil {
						t.Fatal("accepted altered receipt")
					}
				})
			}
		})
	}
}

func TestPublishedRustHelperRejectsDifferentProducer(t *testing.T) {
	raw, hash, _, err := nativeartifacts.RustSelection()
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 && hash == "" {
		t.Skip("requires make native-embed")
	}
	original, err := LoadSelectedRelease(raw, hash, "rust", rustInstallInputs)
	if err != nil {
		t.Fatal(err)
	}
	var doc manifestOf[RustHelperPins]
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc.Pins.Helper.RustcVersion += " fixture mismatch"
	pins, err := json.Marshal(doc.Pins)
	if err != nil {
		t.Fatal(err)
	}
	doc.Qualification.SubjectSHA256 = sha256Hex(pins)
	raw, err = json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	r, err := LoadSelectedRelease(raw, sha256Hex(raw), "rust", rustInstallInputs)
	if err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			root := helperTestRoot(t, r)
			if err := installHelperAt(t.Context(), root, r, arch, fetchPublishedHelper, os.Geteuid(), os.Getegid()); err == nil {
				t.Fatal("published conflicting producer")
			}
			left, err := os.ReadDir(root.Name())
			if err != nil || len(left) != 0 {
				t.Fatal("failed publication left files", left, err)
			}
			// A receipt matching the new pins is insufficient on reuse: the
			// installed executable must also carry that qualified compiler.
			if err := installHelperAt(t.Context(), root, original, arch, fetchPublishedHelper, os.Geteuid(), os.Getegid()); err != nil {
				t.Fatal(err)
			}
			artifact, err := original.Helper(arch)
			if err != nil {
				t.Fatal(err)
			}
			receipt := filepath.Join(root.Name(), artifact.BinarySHA256, "helper.json")
			updated, err := r.helperRecord(arch, artifact.BinarySHA256)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(receipt, 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(receipt, updated, 0444); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(receipt, 0444); err != nil {
				t.Fatal(err)
			}
			if err := installHelperAt(t.Context(), root, r, arch, func(context.Context, string) (io.ReadCloser, error) {
				t.Error("attempted to refetch an installed helper")
				return nil, errors.New("unexpected fetch")
			}, os.Geteuid(), os.Getegid()); err == nil {
				t.Fatal("reused an ELF with a conflicting producer")
			}
		})
	}
}
