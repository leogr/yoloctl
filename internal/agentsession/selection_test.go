package agentsession

import (
	"fmt"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/modelcatalog"
)

func TestSelectionIsOneCurrentRead(t *testing.T) {
	const id = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	at := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	o := &Observed{}
	full := func(when time.Time, model, effort, kind string) observe.Observation {
		return observe.Observation{Event: observe.StatusLine, AgentTS: when, ReadAt: when.Add(time.Second),
			SessionID: id, Model: model, Effort: effort, EffortKind: kind, SelectionRead: true}
	}
	apply := func(ob observe.Observation) { applySelection(o, ob, SourceStatusLine, ob.SessionID, id, false) }
	apply(full(at, "opus", "high", ""))
	if !o.CompleteSelection() || o.Model.Value != "opus" || o.Effort.Value != "high" {
		t.Fatalf("complete pair = %+v", o)
	}
	apply(observe.Observation{Event: "Stop", AgentTS: at.Add(time.Second), SessionID: id, Effort: "low"})
	if !o.CompleteSelection() || o.Effort.Value != "high" {
		t.Fatal("partial hook replaced the effort")
	}
	switched := at.Add(2 * time.Second)
	apply(observe.Observation{Event: "PostModelSwitch", AgentTS: switched, SessionID: id, Model: "sonnet"})
	apply(full(at, "opus", "low", ""))
	if o.CompleteSelection() || o.Model != nil || o.Effort != nil {
		t.Fatal("switch or delayed selection kept the old pair")
	}
	apply(full(switched.Add(time.Second), "sonnet", "", observe.EffortDefault))
	view := observedView(o)
	if !o.CompleteSelection() || o.Effort.Value != "" || view.Model.Value != "sonnet" || view.Effort.Value != "default" || view.Effort.Kind != observe.EffortDefault {
		t.Fatalf("absent level = %+v, view = %+v", o.Effort, view)
	}
	apply(full(switched.Add(2*time.Second), "sonnet", "", ""))
	if o.CompleteSelection() || observedView(o).Model != nil {
		t.Fatal("filtered level yielded a current pair")
	}
	conflict := switched.Add(3 * time.Second)
	apply(full(conflict, "opus", "high", ""))
	apply(full(conflict, "sonnet", "low", ""))
	apply(full(conflict, "opus", "high", ""))
	if o.CompleteSelection() || !o.SelectionConflict {
		t.Fatal("equal-time conflicting evidence supplied a pair")
	}
	apply(full(conflict.Add(time.Second), "sonnet", "off", ""))
	if !o.CompleteSelection() || o.Effort.Value != "off" {
		t.Fatal("a later complete read did not restore the pair")
	}
	apply(observe.Observation{Event: "SessionEnd", AgentTS: conflict.Add(2 * time.Second), SessionID: id})
	if !o.CompleteSelection() || o.SelectionEndedAt.IsZero() {
		t.Fatal("end erased the historical pair or failed to withdraw its foreground attribution")
	}
	apply(full(conflict.Add(time.Second), "opus", "high", ""))
	if o.Model.Value != "sonnet" {
		t.Fatal("late report after foreground end replaced the pair")
	}
}

func TestLegacySelectionNeedsSameEvent(t *testing.T) {
	at := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	model := &ObservedValue{Value: "opus", Source: SourceStatusLine, At: at, ReadAt: at}
	effort := &ObservedValue{Value: "high", Source: SourceStatusLine, At: at, ReadAt: at}
	o := &Observed{Model: model, Effort: effort}
	if !o.CompleteSelection() {
		t.Fatal("legacy same-event pair unavailable")
	}
	effort.At = at.Add(time.Second)
	if o.CompleteSelection() || observedView(o).Model != nil {
		t.Fatal("legacy partial reports became a pair")
	}
}

func TestUntrackedSamplePreservesEndAndCompletePair(t *testing.T) {
	at := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	snapshot := observe.LaunchSnapshot{Selection: &observe.Observation{Event: observe.Query, AgentTS: at, ReadAt: at.Add(time.Second), SelectionRead: true, Model: "sol", Effort: "low"}, EndedAt: at.Add(time.Minute)}
	o := sampleLaunch(snapshot, Fold{})
	if !o.CompleteSelection() || o.Model.Session != "" || o.SelectionEndedAt != snapshot.EndedAt || o.Generation != 0 {
		t.Fatalf("stopped sample: %+v", o)
	}
}

func TestPiOriginNeedsPositiveFreshEvidence(t *testing.T) {
	for _, fresh := range []bool{false, true} {
		r := NewRecord(Scope{Account: "main", Provider: "pi"})
		if err := r.Allocate(KindLearn, t0); err != nil {
			t.Fatal(err)
		}
		if err := r.Dispatch(1, r.Launch.Token, "", "", t0); err != nil {
			t.Fatal(err)
		}
		r.FreezeRequest(modelcatalog.Resolution{Model: "provider/model", Key: "provider/model", Effort: "high", Level: "high"})
		if err := r.Bind(r.Launch.Token, "holder", t0); err != nil {
			t.Fatal(err)
		}
		r.Apply(result(1, observe.HealthOK, line(1, 1, "SessionStart", func(o *observe.Observation) { o.SessionID, o.Source, o.PiFresh = convA, "startup", fresh })), Fold{PiSavedIdentity: true})
		if r.Target() != convA || (r.Origin != nil) != fresh {
			t.Fatalf("fresh=%t: target=%s, origin=%+v", fresh, r.Target(), r.Origin)
		}
	}
}

func TestPiSavingTheSelectedConversationKeepsTheSelection(t *testing.T) {
	r := NewRecord(Scope{Account: "main", Provider: "pi"})
	if err := r.Allocate(KindLearn, t0); err != nil {
		t.Fatal(err)
	}
	if err := r.Dispatch(1, r.Launch.Token, "", "", t0); err != nil {
		t.Fatal(err)
	}
	r.FreezeRequest(modelcatalog.Resolution{Model: "provider/picker-model", Key: "provider/picker-model", Effort: "high", Level: "high"})
	if err := r.Bind(r.Launch.Token, "holder", t0); err != nil {
		t.Fatal(err)
	}
	rule := Fold{PiSavedIdentity: true}
	selection := func(off int64, id string) observe.Observation {
		return line(1, off, observe.StatusLine, func(o *observe.Observation) {
			o.SessionID, o.ModelProvider, o.Model, o.Effort, o.SelectionRead = id, "provider", "picker-model", "high", true
		})
	}
	picked := selection(10, convA)
	r.Apply(result(1, observe.HealthOK, picked), rule)
	if r.Assigned != nil || !r.Observed.CompleteSelection() {
		t.Fatal("the unsaved foreground has a selection but no saved ID")
	}
	r.Apply(result(1, observe.HealthOK,
		line(1, 20, "SessionStart", func(o *observe.Observation) { o.SessionID, o.Source, o.PiFresh = convA, "startup", true }),
		line(1, 30, observe.PiSettled, func(o *observe.Observation) {
			o.SessionID, o.TurnModel, o.TurnProvider, o.State = convA, "execution-model", "provider", observe.StateIdle
		}),
	), rule)
	if r.Target() != convA || r.Origin == nil || !r.Observed.CompleteSelection() || r.Observed.Model.Session != convA ||
		r.Observed.Model.Value != "picker-model" || r.Observed.Effort.Value != "high" || !r.Observed.Model.At.Equal(picked.AgentTS) ||
		!r.Observed.Model.ReadAt.Equal(picked.ReadAt) || r.Observed.LastTurn == nil || r.Observed.LastTurn.Value != "execution-model" {
		t.Fatalf("saving the foreground displaced its selection: %+v", r.Observed)
	}
	// An actual switch without a new selection must still withdraw the pair.
	r.Apply(result(1, observe.HealthOK, line(1, 40, "SessionStart", start(convB, "clear"))), rule)
	if r.Target() != convB || r.Observed.CompleteSelection() || r.Observed.LastTurn != nil {
		t.Fatalf("the old foreground survived a switch: %+v", r.Observed)
	}
	// A selection from an unsaved foreground is current before its file appears.
	const convC = "b4972332-6afc-47f3-99e9-e888cda6c41d"
	picked = selection(50, convC)
	r.Apply(result(1, observe.HealthOK, picked), rule)
	r.Apply(result(1, observe.HealthOK, line(1, 60, "SessionStart", start(convC, "clear"))), rule)
	if r.Target() != convC || !r.Observed.CompleteSelection() || r.Observed.Model.Session != convC || !r.Observed.Model.At.Equal(picked.AgentTS) {
		t.Fatalf("saving a later selected foreground replaced the selection: %+v", r.Observed)
	}
}

func TestLegacyStatusLineContradictsCurrentSelection(t *testing.T) {
	r := resuming()
	rule := Fold{StatusLineIdentity: true}
	report := func(off int64, second int, fields string) observe.Observation {
		t.Helper()
		raw := fmt.Sprintf(`{"v":1,"event":"statusline","pid":1,"ts":"2026-12-21T12:00:%02dZ","session_id":"%s","wrapped":false%s}`, second, convA, fields)
		ob, ok := observe.ParseLine([]byte(raw + "\n"))
		if !ok || ob.SelectionRead {
			t.Fatalf("legacy status line rejected: %s", raw)
		}
		ob.Generation, ob.Offset, ob.ReadAt = 3, off, time.Unix(3000, 0).UTC()
		return ob
	}
	r.Apply(result(3, observe.HealthOK, report(10, 10, `,"model":"opus","effort":"high"`)), rule)
	if !r.Observed.CompleteSelection() {
		t.Fatal("legacy complete pair not read")
	}
	r.Apply(result(3, observe.HealthOK,
		report(20, 9, `,"model":"sonnet"`),
		report(30, 11, `,"ctx_size":100000,"ctx_pct":10`),
		report(40, 12, `,"model":"opus"`),
	), rule)
	if !r.Observed.CompleteSelection() || r.Observed.Model.Value != "opus" || r.Observed.Effort.Value != "high" {
		t.Fatal("late or unrelated partial report displaced the pair")
	}
	r.Apply(result(3, observe.HealthOK, report(50, 13, `,"model":"sonnet"`)), rule)
	if r.Observed.CompleteSelection() || r.Observed.Model != nil || r.Observed.Effort != nil {
		t.Fatal("contradictory model left the old pair visible")
	}
	r.Apply(result(3, observe.HealthOK, report(60, 14, `,"model":"sonnet","effort":"low"`)), rule)
	if !r.Observed.CompleteSelection() || r.Observed.Effort.Value != "low" {
		t.Fatal("next complete report did not restore the pair")
	}
	r.Apply(result(3, observe.HealthOK, report(70, 15, `,"effort":"high"`)), rule)
	if r.Observed.CompleteSelection() {
		t.Fatal("contradictory effort left the old pair visible")
	}
}
