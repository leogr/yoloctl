package chatui

import "testing"

func manageFixture() *ManageSnapshot {
	return &ManageSnapshot{
		Room: "room-1", Generation: 7, Applied: 7,
		Channels: []ManagedChannel{
			{ID: "c-space", Name: "#space", Protected: true, Members: []string{"m-lead", "m-ivy"}, Operators: []string{"m-lead"}},
			{ID: "c-research", Name: "#research", Members: []string{"m-lead", "m-ivy"}, Operators: []string{"m-lead", "m-ivy"}},
			{ID: "c-parser", Name: "#parser", Archived: true, Members: []string{"m-ivy"}},
		},
		Boxes: []ManagedBox{
			{Name: "lead", ID: "d-lead", Member: "m-lead", MemberBox: "d-lead", SpaceOperator: true, Container: true, Running: true},
			{Name: "ivy", ID: "d-ivy", Member: "m-ivy", MemberBox: "d-ivy", Container: true, Running: true},
			{Name: "pip", ID: "d-pip"},
		},
	}
}

// Adding a box runs only what is missing, read from the facts each time:
// a new declaration is enrolled, then added; a resumed add after a done
// enrollment runs only the add; nothing runs once the server applied it.
func TestManageAddRunsOnlyWhatIsMissing(t *testing.T) {
	s := manageFixture()
	step, ok := s.nextAddStep("pip", "#research")
	if !ok || step.Kind != ManageEnroll || step.BoxID != "d-pip" || step.Room != "room-1" || step.Generation != 7 {
		t.Fatalf("a new declaration: %+v %v", step, ok)
	}
	// Enroll succeeded (generation moved), the add did not.
	s.Boxes[2].Member, s.Boxes[2].MemberBox = "m-pip", "d-pip"
	s.Generation, s.Applied = 8, 8
	step, ok = s.nextAddStep("pip", "#research")
	if !ok || step.Kind != ManageAdd || step.ChannelID != "c-research" || step.Generation != 8 {
		t.Fatalf("resumed after enroll: %+v %v", step, ok)
	}
	s.Channels[1].Members = append(s.Channels[1].Members, "m-pip")
	s.Generation = 9 // applied still 8: not proven
	if _, ok := s.nextAddStep("pip", "#research"); ok || s.addProgress("pip", "#research") != addUnapplied {
		t.Fatal("an unproven ACL ran another step or read as done")
	}
	s.Applied = 9
	if _, ok := s.nextAddStep("pip", "#research"); ok || s.addProgress("pip", "#research") != addDone {
		t.Fatal("not done once applied")
	}
}

// A pending recreate saves membership and does not block the add; it is
// never a step the add chooses. A membership naming another declaration,
// an archived channel or a missing box runs nothing.
func TestManageAddRefusesByFacts(t *testing.T) {
	s := manageFixture()
	s.Boxes[2].Member, s.Boxes[2].MemberBox, s.Boxes[2].Container, s.Boxes[2].RecreatePending = "m-pip", "d-pip", true, true
	if step, ok := s.nextAddStep("pip", "#research"); !ok || step.Kind != ManageAdd {
		t.Fatalf("a pending recreate blocked the add or chose itself: %+v", step)
	}
	s.Boxes[2].MemberBox = "d-old"
	for _, tc := range []struct {
		box, channel string
		want         addState
	}{
		{"pip", "#research", addMismatch},
		{"ivy", "#parser", addNoChannel},
		{"nobody", "#research", addMissing},
	} {
		if _, ok := s.nextAddStep(tc.box, tc.channel); ok || s.addProgress(tc.box, tc.channel) != tc.want {
			t.Errorf("%s to %s: %v", tc.box, tc.channel, s.addProgress(tc.box, tc.channel))
		}
	}
}

// A coordinator is a channel operator that holds the space operator
// capability; one half alone is named.
func TestManageCoordinator(t *testing.T) {
	s := manageFixture()
	research := s.channel("#research")
	if ok, half := s.Coordinator(research, "m-lead"); !ok || half != "" {
		t.Fatal("lead", ok, half)
	}
	if ok, half := s.Coordinator(research, "m-ivy"); ok || half != "channel operator without the space operator capability" {
		t.Fatal("ivy", ok, half)
	}
	s.Boxes[1].SpaceOperator = true
	research.Operators = []string{"m-lead"}
	if ok, half := s.Coordinator(research, "m-ivy"); ok || half != "space operator, not a channel operator" {
		t.Fatal("ivy as space operator", ok, half)
	}
}
