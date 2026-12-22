package controller

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func bootOrphan(t *testing.T, s *Server, id, disk, boot string) {
	t.Helper()
	err := s.Receipts.SaveImageOrphan(Receipt{ID: id, DiskID: disk, Image: &ImagePhase{
		PrivateVersion: 1, JobID: id, SolveRef: id, PreparedRef: "yoloctl/prepared/" + id, Stage: "build",
		StableInput: strings.Repeat("1", 64), Attempt: strings.Repeat("2", 64), Incarnation: boot,
		AbandonedAt: time.Now().UTC(), Residual: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
}

func orphanIDs(t *testing.T, s *Server) []string {
	t.Helper()
	facts, err := s.Receipts.ImageOrphans()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, fact := range facts {
		ids = append(ids, fact.Phase.JobID)
	}
	slices.Sort(ids)
	return ids
}

// An abandoned build ends with its VM start. Its record is removed then, and
// the operation status no longer says that it may still use CPU or memory.
func TestImageOrphansEndWithTheirVMStart(t *testing.T) {
	s := storeServer(t)
	earlier, now := strings.Repeat("e", 64), strings.Repeat("f", 64)
	const ended, live, foreign, unknown = "00000000000000000000000000000001", "00000000000000000000000000000002", "00000000000000000000000000000003", "00000000000000000000000000000004"
	bootOrphan(t, s, ended, s.DiskID, earlier)

	summary := func() string {
		s.mu.Lock()
		defer s.mu.Unlock()
		_, text, err := s.receiptList(true)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	const warning = "abandoned image attempt(s) may still use CPU, memory or disk"
	// A controller restart in the same VM start keeps the record.
	if err := s.RemoveEndedImageOrphans(earlier); err != nil || !strings.Contains(summary(), "1 "+warning) {
		t.Fatalf("same VM start: %v %q", err, summary())
	}
	if err := s.RemoveEndedImageOrphans(now); err != nil || strings.Contains(summary(), warning) {
		t.Fatalf("next VM start: %v %q", err, summary())
	}
	if _, err := s.Receipts.Recover(); err != nil || len(orphanIDs(t, s)) != 0 {
		t.Fatalf("recovery after the removal: %v %q", err, orphanIDs(t, s))
	}

	bootOrphan(t, s, ended, s.DiskID, earlier)
	bootOrphan(t, s, live, s.DiskID, now)
	bootOrphan(t, s, foreign, strings.Repeat("9", 32), earlier)
	bootOrphan(t, s, unknown, s.DiskID, "vm-incarnation")
	all := []string{ended, live, foreign, unknown}
	if err := s.RemoveEndedImageOrphans("vm-incarnation"); err == nil || !slices.Equal(orphanIDs(t, s), all) {
		t.Fatalf("an unverified boot removed records: %v %q", err, orphanIDs(t, s))
	}
	// A record that cannot be read stays an error, and nothing is removed.
	stray := filepath.Join(s.Receipts.Dir, "image-orphans", "unreadable.json")
	if err := os.WriteFile(stray, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveEndedImageOrphans(now); err == nil {
		t.Fatal("an unreadable record was passed over")
	}
	if err := os.Remove(stray); err != nil {
		t.Fatal(err)
	}
	if got := orphanIDs(t, s); !slices.Equal(got, all) {
		t.Fatalf("records after the refusal: %q", got)
	}
	if err := s.RemoveEndedImageOrphans(now); err != nil || !slices.Equal(orphanIDs(t, s), all[1:]) {
		t.Fatalf("kept %q, want %q: %v", orphanIDs(t, s), all[1:], err)
	}
}
