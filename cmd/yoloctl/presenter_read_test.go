package main

import (
	"testing"
)

// The named reads are one click on any declared box with an ID, stopped,
// privileged or the chat server, resolved by name as the CLI does (leogr,
// 2026-12-02).
func TestReadChips(t *testing.T) {
	for _, line := range []string{"box logs review", "box logs review --follow", "box show review --json", "box inspect review", "box session review --json", "box diff review"} {
		for name, target := range map[string]runTarget{
			"running":     {Running: true},
			"stopped":     {Reason: runStopped},
			"privileged":  {Running: true, Privileged: true, Reason: runPrivileged},
			"chat server": {Running: true, Server: true, Reason: runServer},
		} {
			target.Name, target.ID = "review", testBoxID
			card := runCard(t, answeredRun(runTargetReply{DiskID: testDisk, Boxes: []runTarget{target}}, nil), line, testDisk)
			if card.Label != "▶ Run · dev/review · 4f2a91c0" {
				t.Errorf("%s on a %s box: %+v", line, name, card)
			}
		}
	}
	// A declared box that never joined chat has no ID: its reads run by
	// name all the same.
	if card := runCard(t, answeredRun(runTargetReply{DiskID: testDisk, Boxes: []runTarget{{Name: "review", Reason: runNoID}}}, nil), "box show review", testDisk); card.Label != "▶ Run · dev/review" {
		t.Fatalf("a read of a box without ID: %+v", card)
	}
}
