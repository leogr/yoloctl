// archyAstra's and archyAstra2's review fixtures for B2b-2b e129fa71, kept as
// regression tests.

package main

import "testing"

func TestPresenterReviewRound2HostWideListInBoundHostFollow(t *testing.T) {
	for _, line := range []string{"space list", "box list --all-spaces", "box list --space dev"} {
		card := runCard(t, stoppedRun(), line, testDisk)
		t.Logf("line %q, label %q, note %q", line, card.Label, card.Note)
		if line == "box list --space dev" {
			if card.Label != "" {
				t.Fatal("the local stopped space should keep Copy")
			}
		} else if card.Label != "⚠ Confirm · every space on this host" {
			t.Errorf("host-wide %q lost Confirm on a bound host file", line)
		}
	}
}
