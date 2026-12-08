package openshell

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Ordinary private filesystem seams ONLY. The fictional manifest is never
// installed/fetched, and no Current Configure/root/native admission is faked.
func nativeHistoricalReleaseFixture(t *testing.T) (string, containerOrigin, []byte) {
	t.Helper()
	d := releaseFixture(t)
	raw, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	release, err := LoadQualifiedRelease(raw, sha256Hex(raw))
	if err != nil {
		t.Fatal(err)
	}
	helper, err := release.Helper(runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	return nativeHistoricalReleaseFixtureFor(t, raw, helper.BinarySHA256)
}
func nativeHistoricalReleaseFixtureFor(t *testing.T, raw []byte, helperSHA256 string) (string, containerOrigin, []byte) {
	t.Helper()
	origin := containerOrigin{Space: "fixture", DiskID: "disk-id", DiskUUID: "disk-uuid", Box: "selected", Incarnation: strings.Repeat("a", 32), Qualification: sha256Hex(raw), HelperSHA256: helperSHA256}
	root := t.TempDir()
	nativeHistoricalReleaseWriteFixture(t, root, origin, raw)
	// Restore only owned fixture permissions for normal TempDir cleanup.
	t.Cleanup(func() {
		for _, base := range []string{root, root + "-saved"} {
			for _, leaf := range []string{origin.Qualification, origin.Qualification + "-saved"} {
				_ = os.Chmod(filepath.Join(base, leaf), 0700)
			}
			_ = os.Chmod(base, 0700)
		}
	})
	return root, origin, raw
}
func nativeHistoricalReleaseWriteFixture(t *testing.T, root string, origin containerOrigin, raw []byte) {
	t.Helper()
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	q := filepath.Join(root, origin.Qualification)
	if err := os.Mkdir(q, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(q, "qualification.json"), raw, 0444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(q, 0555); err != nil {
		t.Fatal(err)
	}
}
func TestNativeHistoricalReleaseExactManifestFieldsWithoutReformatting(t *testing.T) {
	_, origin, raw := nativeHistoricalReleaseFixture(t)
	compact, err := json.Marshal(releaseFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, encoding := range [][]byte{raw, compact} {
		selected := origin
		selected.Qualification = sha256Hex(encoding)
		if _, err := validateNativeHistoricalManifest(encoding, selected); err != nil {
			t.Fatal("valid reviewed encoding rejected", err)
		}
	}
	for _, pair := range [][2]string{{`"pins":`, `"Pins":`}, {`"helper":`, `"Helper":`}, {`"protocol":"2"`, `"Protocol":"2"`}, {`"member":`, `"Member":`}} {
		changed := []byte(strings.Replace(string(compact), pair[0], pair[1], 1))
		if string(changed) == string(compact) {
			t.Fatal("alias fixture did not change")
		}
		selected := origin
		selected.Qualification = sha256Hex(changed)
		if _, err := validateNativeHistoricalManifest(changed, selected); err == nil {
			t.Fatal("case alias accepted")
		}
	}
	for _, changed := range [][]byte{append(append([]byte(nil), raw...), []byte(" {}")...), []byte("null"), []byte(`{"pins":null}`)} {
		selected := origin
		selected.Qualification = sha256Hex(changed)
		if _, err := validateNativeHistoricalManifest(changed, selected); err == nil {
			t.Fatal("incomplete/trailing/null manifest accepted")
		}
	}
}
