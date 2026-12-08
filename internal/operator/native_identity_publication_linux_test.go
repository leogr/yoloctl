package operator

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestNativeIdentityPublicationRaceNeverAdoptsConcurrentMatchingBytes(t *testing.T) {
	directory := identityFixtureRoot(t)
	identity := taggedNativeIdentity(Endpoint{Box: "box", Incarnation: strings.Repeat("b", 32)})
	raw, _ := json.Marshal(identity)
	called := 0
	err := prepareRegistrationIdentityWithPublisher(directory, identity, false, func(fd int, from, to string) error {
		called++
		// A competing original publisher wins after initial absence. The
		// actual no-replace rename must retain that winner and refuse adoption.
		if err := os.WriteFile(filepath.Join(directory, "identity.json"), raw, 0o644); err != nil {
			return err
		}
		return renameLegacyIdentityNoReplace(fd, from, to)
	})
	if !errors.Is(err, os.ErrExist) || called != 1 {
		t.Fatal("concurrent matching identity was adopted/retried", err, called)
	}
	entries, readErr := os.ReadDir(directory)
	if readErr != nil || len(entries) != 1 || entries[0].Name() != "identity.json" {
		t.Fatal("original temporary leaf not retired", entries, readErr)
	}
	actual, _ := os.ReadFile(filepath.Join(directory, "identity.json"))
	if !bytes.Equal(actual, raw) {
		t.Fatal("winner changed")
	}
}

func TestNativeIdentityPublicationRefusesLegacyInputAndLinksBeforeRename(t *testing.T) {
	identity := taggedNativeIdentity(Endpoint{Box: "box", Incarnation: strings.Repeat("b", 32)})
	for _, kind := range []string{"symlink", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			directory := identityFixtureRoot(t)
			outside := filepath.Join(identityFixtureRoot(t), "original")
			if err := os.WriteFile(outside, []byte("retained"), 0o644); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(directory, "identity.json")
			link := os.Symlink
			if kind == "hardlink" {
				link = os.Link
			}
			if err := link(outside, path); err != nil {
				t.Fatal(err)
			}
			called := false
			err := prepareRegistrationIdentityWithPublisher(directory, identity, false, func(int, string, string) error { called = true; return unix.EIO })
			if err == nil || called {
				t.Fatal("foreign linked identity reached publication")
			}
			old, _ := os.ReadFile(outside)
			if string(old) != "retained" {
				t.Fatal("foreign file changed")
			}
		})
	}
}
