package spacearchive

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"path"
	"strings"
	"testing"
)

// largeState is above the 16 GiB that export and import once refused.
const largeState = int64(17 << 30)

func TestManifestAcceptsLargeParts(t *testing.T) {
	_, boot := fixture(t)
	sum := strings.Repeat("0", 64)
	m := Manifest{Version: boxDataArchiveVersion, Bootstrap: *boot, StateSize: largeState, StateSHA256: sum, HostDefinitions: &Part{Size: largeState, SHA256: sum}}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	m.StateSize = 0
	if err := m.Validate(); err == nil {
		t.Fatal("accepted an empty state")
	}
}

// Each stream ends after the header of a large file, so an accepted size
// shows as its missing content.
func TestImportAcceptsALargeFile(t *testing.T) {
	disk, boot, room := chatFixture(t)
	var clean bytes.Buffer
	if err := WriteState(t.Context(), &clean, disk, boot); err != nil {
		t.Fatal(err)
	}
	for _, leaf := range []string{"accounts/trial/claude", "box-data/coder/home", path.Join("chat", room.ID, "data")} {
		in := tar.NewReader(bytes.NewReader(clean.Bytes()))
		var state bytes.Buffer
		out := tar.NewWriter(&state)
		declarations, err := in.Next()
		if err != nil {
			t.Fatal(err)
		}
		if err := out.WriteHeader(declarations); err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(out, in); err != nil {
			t.Fatal(err)
		}
		for _, h := range []tar.Header{
			{Name: path.Dir(leaf), Typeflag: tar.TypeDir, Mode: 0700},
			{Name: leaf, Typeflag: tar.TypeDir, Mode: 0700},
			{Name: leaf + "/large", Typeflag: tar.TypeReg, Mode: 0600, Size: largeState},
		} {
			if err := out.WriteHeader(&h); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := inspectState(t.Context(), &state, boot, nil); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("%s: %v", leaf, err)
		}
	}
}

func TestRestoreAcceptsALargeState(t *testing.T) {
	_, boot := fixture(t)
	err := RestoreState(t.Context(), strings.NewReader(""), t.TempDir(), boot, strings.Repeat("0", 64), largeState)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("want the missing content, got %v", err)
	}
}
