package openshell

import (
	"os"
	"testing"
)

func TestOperatorRegistrationRootAbsenceDoesNotRelaxSSHNamesOrAcceptPaths(t *testing.T) {
	_, anchor, observe := publicSSHColdFixture(t, publicSSHColdStamp())
	opens := 0
	open := func() (*os.File, error) { opens++; return anchor.open() }
	if got, err := snapshotPublicSSHDirectoryAbsence(t.Context(), open, "operators", os.Geteuid(), os.Getegid(), publicSSHCurrentOK, publicSSHCurrentOK, observe); err == nil || got != nil || opens != 0 {
		t.Fatal("operator-root support relaxed SSH reserved box refusal", err)
	}
	for _, child := range []string{"", ".", "..", "../operators", "/operators", "operators/other", "sessions", "controller", "operator"} {
		if got, err := snapshotFixedPublicDirectoryAbsence(t.Context(), open, child, os.Geteuid(), os.Getegid(), publicSSHCurrentOK, publicSSHCurrentOK, observe); err == nil || got != nil || opens != 0 {
			t.Fatal("fixed-child core accepted invalid/reserved path", child, err)
		}
	}
}
