package agentsession

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
)

func TestUnmanagedOverrideShowsOnlyMatchingSavedIdentity(t *testing.T) {
	useConfig(t)
	cfg := &agentbox.Config{Space: "work", Name: "coder", ID: strings.Repeat("d", 32), Account: "main", Agent: "claude"}
	rec := NewRecord(Scope{BoxID: cfg.ID, Account: cfg.Account, Provider: cfg.Agent})
	if err := rec.Allocate(KindAssign, t0); err != nil {
		t.Fatal(err)
	}
	rec.Launch.State = StateClosed
	first := rec.Assigned.ID
	rec.Current = &Current{ID: convA, Source: "clear", At: t0, ReadAt: t0, Generation: 1}
	if err := rec.Allocate(KindResume, t0); err != nil {
		t.Fatal(err)
	}
	rec.Launch.State = StateClosed
	rec.Current = &Current{ID: first, Source: "resume", At: t0, ReadAt: t0, Generation: 2}
	if err := Save(lockFor(t, cfg.Name), rec); err != nil {
		t.Fatal(err)
	}
	describe := func() *Status {
		return DescribeLaunchContext(t.Context(), cfg, claude(), true, strings.Repeat("b", 32), "unmanaged", false)
	}
	st := describe()
	if st.ID != convA || st.AssignedSource != AssignedSwitched || st.Current == nil || st.Current.ID != first ||
		len(st.Previous) != 1 || st.Previous[0].ID != first || st.Launch != nil || st.Resume != nil || st.LiveLaunch() {
		t.Errorf("identity or launch mixed up: %+v", st)
	}
	cfg.ID = strings.Repeat("e", 32)
	if st := describe(); st.ID != "" || st.Current != nil || len(st.Previous) != 0 || st.Launch != nil || st.Observed == nil {
		t.Errorf("replacement inherited an identity or lost its own report: %+v", st)
	}
}
