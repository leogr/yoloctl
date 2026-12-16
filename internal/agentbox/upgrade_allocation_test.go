package agentbox

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/container"
)

func TestUpgradeAllocationRevision(t *testing.T) {
	details := &container.Details{
		Name: "test", ID: strings.Repeat("a", 64),
		Labels: map[string]string{LabelKind: KindAgentbox, LabelAgentbox: "test", LabelSpace: "work"},
	}
	for _, test := range []struct {
		stamp string
		older bool
	}{
		{"", true}, {"0", true}, {runtimeRevision, false},
		{"2", false}, {"00", false}, {"-1", false}, {"unknown", false},
	} {
		details.Labels[LabelRuntimeRevision] = test.stamp
		if got := CreatedBeforeRuntimeRevision(details, "work", "test"); got != test.older {
			t.Errorf("revision %q comparison = %v, want %v", test.stamp, got, test.older)
		}
	}
	details.Labels[LabelRuntimeRevision] = "0"
	if CreatedBeforeRuntimeRevision(details, "other", "test") {
		t.Fatal("foreign runtime provided replacement evidence")
	}
}

func TestRecordedRecipeDriftSurvivesPrimaryModeDifference(t *testing.T) {
	cfg := &Config{Name: "test", Space: "work", Privileged: true}
	actual := ActualState{
		Exists: true, Image: "yoloctl/agentbox-composed:previous",
		Runtime: RuntimeEvidence{Mode: RuntimeModeConfined},
		Labels:  map[string]string{labelRuntimeImage: "yoloctl/agentbox-composed:previous"},
	}
	plan := Diff(cfg, actual, "yoloctl/agentbox-composed:current", nil)
	if !plan.NeedsRecreate || !strings.Contains(plan.RecreateReason, "runtime mode") || !strings.Contains(plan.AllocationRecreateReason, "current") {
		t.Fatalf("recorded recipe disappeared behind primary drift: %+v", plan)
	}
	cfg.Privileged = false
	cfg.Resources.CPUs = "2"
	actual.CPUs = "1"
	plan = Diff(cfg, actual, actual.Image, nil)
	if !plan.NeedsRecreate || plan.AllocationRecreateReason != "" {
		t.Fatalf("settings-only drift was classified as build evidence: %+v", plan)
	}
}

func TestInstalledProgramAndSkillEvidenceSurvivesSettingsDrift(t *testing.T) {
	cfg := &Config{Name: "test", Space: "work"}
	cfg.Resources.CPUs = "2"
	actual := ActualState{Exists: true, CPUs: "1", BrowserMountKnown: true}
	plan := Diff(cfg, actual, "", nil)
	if plan.AllocationRecreateReason != "" {
		t.Fatalf("unverified old program set became replacement evidence: %+v", plan)
	}
	for _, test := range []struct {
		actual ActualState
		reason string
	}{
		{ActualState{Exists: true, CPUs: "1", BrowserMountKnown: true, BrowserMountVerified: true}, browserMountRecreateReason},
		{ActualState{Exists: true, CPUs: "1", LegacyDirectSkills: true}, skillMountRecreateReason},
		{ActualState{Exists: true, CPUs: "1", OlderChatAllocation: true}, oldAllocationReason},
	} {
		plan := Diff(cfg, test.actual, "", nil)
		if !strings.HasPrefix(plan.RecreateReason, "cpus:") || plan.AllocationRecreateReason != test.reason {
			t.Fatalf("installed layout evidence disappeared behind settings drift: %+v", plan)
		}
	}
}

func TestOldChatAllocationIsDriftWithoutAnyOtherChange(t *testing.T) {
	cfg := &Config{Name: "test", Space: "work"}
	plan := Diff(cfg, ActualState{Exists: true, ReadOnlyWD: true, OlderChatAllocation: true}, "", nil)
	if !plan.NeedsRecreate || plan.RecreateReason != oldAllocationReason || plan.AllocationRecreateReason != oldAllocationReason {
		t.Fatalf("older chat allocation did not require replacement: %+v", plan)
	}
}

func TestStoppedReplacementRequiresTheAcknowledgedUnstartedContainer(t *testing.T) {
	id := strings.Repeat("a", 64)
	created := &container.Details{ID: id, Status: "created", InactiveTaskFieldsObserved: true}
	if err := VerifyUnstartedCreation(created, id); err != nil {
		t.Fatal(err)
	}
	if err := VerifyUnstartedCreation(created, strings.Repeat("b", 64)); err == nil {
		t.Fatal("accepted a different container")
	}
	created.StartedAt = "2026-12-15T12:00:00Z"
	if err := VerifyUnstartedCreation(created, id); err == nil {
		t.Fatal("accepted an allocation with prior launch history")
	}
}
