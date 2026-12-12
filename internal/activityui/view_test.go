package activityui

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/controller"
)

var update = flag.Bool("update", false, "rewrite the activity goldens (they then need a human review)")

func TestMain(m *testing.M) {
	time.Local = time.UTC // goldens show fixed wall times
	os.Exit(m.Run())
}

var base = time.Date(2026, 12, 1, 14, 12, 0, 0, time.UTC)

func at(clock string) time.Time {
	t, err := time.Parse("15:04:05", clock)
	if err != nil {
		panic(err)
	}
	return time.Date(2026, 12, 1, t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
}

func writes(rs ...controller.Resource) *controller.Scope { return &controller.Scope{Writes: rs} }
func boxRes(name string) controller.Resource {
	return controller.Resource{Kind: controller.ResourceBox, Name: name}
}

func op(id, method, by, state string, started, ended string, mutate func(*Operation)) Operation {
	o := Operation{Receipt: controller.Receipt{ID: id, Method: method, State: state, Started: at(started)}, Source: "receipt"}
	if by != "" {
		o.Principal = controller.Principal{Box: by, Incarnation: "container-1"}
	}
	if ended != "" {
		o.Finished = at(ended)
	}
	if mutate != nil {
		mutate(&o)
	}
	return o
}

// sample has one record of every row the view can draw.
func sample() []Operation {
	return []Operation{
		op("op-failed-before-permission", "box.start", "sol", "complete", "14:11:40", "14:11:41", func(o *Operation) {
			o.Status, o.EffectPhase, o.Scope = 2, controller.EffectWaiting, writes(boxRes("qa-1"))
			o.Explanation = "Finished with exit status 2."
		}),
		op("op-exec", "box.exec", "opus", "complete", "14:10:55", "14:10:57", func(o *Operation) {
			o.EffectPhase, o.Scope = controller.EffectStarted, writes(boxRes("sol5"))
		}),
		op("op-recreate", "box.recreate", "", "complete", "14:06:02", "14:10:04", func(o *Operation) {
			o.EffectPhase, o.Scope = controller.EffectStarted, writes(boxRes("coder"))
		}),
		op("op-image", "image.job", "", "complete", "14:06:01", "14:09:41", func(o *Operation) {
			o.Scope = writes(controller.Resource{Kind: controller.ResourceImages})
			o.Image = &controller.ImagePhase{Stage: "build", JobID: "job-1"}
		}),
		op("op-attach", "box.attach", "", "pending", "14:04:20", "", func(o *Operation) {
			o.EffectPhase, o.Scope = controller.EffectStarted, writes(boxRes("sol5"))
		}),
		op("op-preparing", "box.restart", "opus", "pending", "14:11:50", "", func(o *Operation) {
			o.EffectPhase, o.Target = controller.EffectWaiting, "sol5"
		}),
		op("op-recorded-exit-3", "box.stop", "opus", "recovered", "13:58:41", "13:58:44", func(o *Operation) {
			o.Status, o.EffectPhase, o.Scope = 3, controller.EffectStarted, writes(boxRes("qa-1"))
			o.Completion = &controller.Completion{At: at("13:58:43"), Status: 3}
			o.Recovery = &controller.Recovery{Disposition: controller.DispositionRecordedCompletion, At: at("13:59:00")}
		}),
		op("op-not-applied", "box.recreate", "", "recovered", "13:55:00", "13:55:09", func(o *Operation) {
			o.Status, o.EffectPhase, o.Scope = 2, controller.EffectWaiting, writes(boxRes("qa-2"))
			o.Recovery = &controller.Recovery{Disposition: controller.DispositionNotApplied, At: at("13:55:10")}
		}),
		op("op-applied", "account.secret.set", "", "recovered", "13:51:07", "13:51:08", func(o *Operation) {
			o.Status, o.EffectPhase = 2, controller.EffectStarted
			o.Scope = writes(controller.Resource{Kind: controller.ResourceAccount, Name: "leogr"})
			o.Recovery = &controller.Recovery{Disposition: controller.DispositionApplied, At: at("13:51:20")}
		}),
		op("op-lost", "box.destroy", "", "interrupted", "13:50:00", "13:50:30", func(o *Operation) {
			o.Status, o.EffectPhase, o.Scope = 2, controller.EffectStarted, writes(boxRes("old"))
		}),
		op("op-channel", "chat.channel.add", "yolo-cla", "complete", "13:45:00", "13:45:02", nil),
		op("op-setup", "box.start", "", "setup-complete", "13:40:00", "13:40:05", func(o *Operation) {
			o.SetupComplete, o.Scope = true, writes(boxRes("web"))
		}),
		op("op-acknowledged", "box.stop", "", "acknowledged", "13:30:00", "13:30:01", func(o *Operation) { o.Target = "web" }),
		op("op-abandoned", "image.job", "", "interrupted", "13:20:00", "13:21:00", func(o *Operation) {
			o.Image = &controller.ImagePhase{Stage: "build", PrivateVersion: 1, AbandonedAt: at("13:21:00"), JobID: "job-0"}
		}),
		op("op-not-stored", "box.start", "", "pending", "13:10:00", "", func(o *Operation) { o.NotStored = true; o.State = "complete" }),
	}
}

func frame(ops []Operation, complete bool) FrameMsg {
	return FrameMsg{Frame: controller.ReceiptWatchFrame{Operations: ops, HistoryComplete: complete}}
}

func render(t *testing.T, m Model, width, height int, msgs ...tea.Msg) (Model, string) {
	t.Helper()
	var model tea.Model = m
	model, _ = model.Update(tea.WindowSizeMsg{Width: width, Height: height})
	for _, msg := range msgs {
		model, _ = model.Update(msg)
	}
	out := model.View().Content
	for _, line := range strings.Split(out, "\n") {
		if w := ansi.StringWidth(line); w > width {
			t.Fatalf("line wider than %d (%d): %q", width, w, line)
		}
	}
	return model.(Model), out
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != got {
		t.Fatalf("%s differs:\n--- want\n%s\n--- got\n%s", name, want, got)
	}
}

func key(k string) tea.Msg {
	switch k {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	}
	r := []rune(k)[0]
	return tea.KeyPressMsg{Code: r, Text: k}
}

func typed(text string) []tea.Msg {
	var out []tea.Msg
	for _, r := range text {
		out = append(out, key(string(r)))
	}
	return out
}

func newModel(o Options) Model {
	o.Now = func() time.Time { return base }
	if o.Space == "" {
		o.Space = "yolospace"
	}
	return New(o)
}

func TestGoldenFrames(t *testing.T) {
	host := Options{Host: true}
	for _, width := range []int{60, 80, 120} {
		for _, c := range []struct {
			name string
			opt  Options
			msgs []tea.Msg
		}{
			{"list", host, []tea.Msg{frame(sample(), true)}},
			{"steps", host, []tea.Msg{frame(sample(), true), key("enter")}},
			{"filter-running", host, append(append([]tea.Msg{frame(sample(), true), key("/")}, typed("running")...), key("enter"))},
			{"operation-found", Options{Host: true, Operation: "op-recorded-exit-3"}, []tea.Msg{frame(sample(), true)}},
			{"operation-absent", Options{Host: true, Operation: "op-gone"}, []tea.Msg{frame(sample(), true)}},
			{"operation-absent-history", Options{Host: true, Operation: "op-gone"}, []tea.Msg{frame(sample(), false)}},
			{"operator", Options{}, []tea.Msg{frame(sample(), true), key("enter")}},
			{"lost", host, []tea.Msg{frame(sample(), true), LostMsg{}}},
		} {
			_, got := render(t, newModel(c.opt), width, 30, c.msgs...)
			golden(t, c.name+"-"+strconv.Itoa(width), got)
		}
	}
}

// Every row says only what its record proves.
func TestRowStates(t *testing.T) {
	m := newModel(Options{})
	want := map[string]string{
		"op-failed-before-permission": "✗ failed (exit 2)",
		"op-exec":                     "✓ done · 2 s",
		"op-recreate":                 "✓ done · 4 m 02 s",
		"op-attach":                   "running · 7 m 40 s",
		"op-preparing":                "preparing · 10 s",
		"op-recorded-exit-3":          "✗ failed (exit 3) · recovered",
		"op-not-applied":              "! interrupted · nothing was changed",
		"op-applied":                  "! interrupted · account declaration on disk",
		"op-lost":                     "! interrupted · outcome unknown",
		"op-channel":                  "✓ done · 2 s",
		"op-setup":                    "! interrupted after its setup",
		"op-acknowledged":             "? acknowledged",
		"op-abandoned":                "! abandoned",
		"op-not-stored":               "? not recorded",
	}
	for _, o := range sample() {
		text, _ := m.state(o)
		if w, ok := want[o.ID]; ok && !strings.HasSuffix(text, w) {
			t.Errorf("%s: %q, want %q", o.ID, text, w)
		}
	}
	revoke := op("op-revoke", "chat.revoke", "", "recovered", "13:00:00", "13:00:01", func(o *Operation) {
		o.Verifier = controller.VerifierChatRevoke
		o.Recovery = &controller.Recovery{Disposition: controller.DispositionApplied}
	})
	if text, _ := m.state(revoke); text != "! interrupted · revocation on disk" {
		t.Error(text)
	}
	steps := strings.Join(m.steps(revoke), "\n")
	if !strings.Contains(steps, "whether the running chat server applied it is not established") {
		t.Error(steps)
	}
	lost := strings.Join(m.steps(sample()[9]), "\n")
	if strings.Contains(lost, "exit") && !strings.Contains(lost, "no finish or exit is known") || strings.Contains(lost, "ended:") {
		t.Errorf("an interrupted close with no completion shows a finish: %s", lost)
	}
	failed := strings.Join(m.steps(sample()[0]), "\n")
	for _, w := range []string{"asked by box sol (operator)", "the controller never allowed it to change anything", "ended: failed (exit 2)", "controller: Finished with exit status 2."} {
		if !strings.Contains(failed, w) {
			t.Errorf("failed start steps miss %q:\n%s", w, failed)
		}
	}
	preparing := strings.Join(m.steps(sample()[5]), "\n")
	if !strings.Contains(preparing, "The controller has yet to grant permission for the first change.") || strings.Contains(preparing, "another operation") {
		t.Errorf("preparing names a blocker: %s", preparing)
	}
	if got := on(sample()[5]); got != "sol5" {
		t.Errorf("a recorded target is not shown: %q", got)
	}
	if got := on(sample()[10]); got != "—" {
		t.Errorf("a record with neither scope nor target: %q", got)
	}
}

func TestSelectionFollowsItsOperationWhenRowsReorder(t *testing.T) {
	ops := sample()
	m, _ := render(t, newModel(Options{}), 120, 30, frame(ops, true), key("down"), key("down"))
	chosen := m.selectedID
	// A new operation is admitted: it sorts first and pushes every row down.
	ops = append(ops, op("op-new", "box.start", "", "pending", "14:11:59", "", nil))
	m, out := render(t, m, 120, 30, frame(ops, true), key("enter"))
	if m.selectedID != chosen || !strings.Contains(out, "id "+chosen) {
		t.Fatalf("selection moved from %s to %s", chosen, m.selectedID)
	}
}

func TestKeys(t *testing.T) {
	m, _ := render(t, newModel(Options{}), 120, 30, frame(sample(), true))
	if m.details {
		t.Fatal("steps open before Enter")
	}
	m, _ = render(t, m, 120, 30, key("enter"))
	if !m.details {
		t.Fatal("Enter did not open the steps")
	}
	msgs := append([]tea.Msg{key("/")}, typed("qa-1x")...)
	msgs = append(msgs, key("backspace"), key("enter"))
	m, out := render(t, m, 120, 30, msgs...)
	if m.filter != "qa-1" || m.filtering || len(m.visible()) != 2 || !strings.Contains(out, "/ qa-1 · Esc clears") {
		t.Fatalf("filter %q (%v), %d rows", m.filter, m.filtering, len(m.visible()))
	}
	m, _ = render(t, m, 120, 30, key("esc"))
	if m.filter != "" || len(m.visible()) != len(sample()) {
		t.Fatal("Esc did not clear the filter")
	}
	var model tea.Model = m
	if _, cmd := model.Update(key("q")); cmd == nil {
		t.Fatal("q did not close the view")
	}
	if next, cmd := model.Update(key("esc")); cmd != nil || len(next.(Model).visible()) != len(sample()) {
		t.Fatal("Esc without a filter closed the view or changed it: only q closes it")
	}
	// Keys the trial had are gone: r and Space change nothing.
	for _, k := range []string{"r", " "} {
		next, _ := model.Update(key(k))
		if next.(Model).filter != "" || len(next.(Model).visible()) != len(sample()) {
			t.Fatalf("%q changed the rows", k)
		}
	}
}

func TestLostStreamKeepsTheRowsAndRecovers(t *testing.T) {
	m, out := render(t, newModel(Options{}), 120, 30, frame(sample(), true), LostMsg{})
	if !strings.Contains(out, "the controller is not answering") || !strings.Contains(out, "box start") {
		t.Fatal(out)
	}
	_, out = render(t, m, 120, 30, frame(sample(), true))
	if strings.Contains(out, "not answering") {
		t.Fatal("a new frame did not clear the lost notice")
	}
}

// The frames come from receipts the controller wrote through its real paths
// (internal/controller TestActivityFramesFromRealReceipts).
func TestRowsFromRealControllerFrames(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "controller-frames.json"))
	if err != nil {
		t.Fatal(err)
	}
	var frames map[string]controller.ReceiptWatchFrame
	if err := json.Unmarshal(raw, &frames); err != nil {
		t.Fatal(err)
	}
	m := newModel(Options{Host: true})
	for name, c := range map[string]struct {
		state, on string
		steps     []string
		absent    []string
	}{
		"failed-before-permission": {"✗ failed (exit 2)", "qa-1", []string{"the controller never allowed it to change anything", "ended: failed (exit 2)"}, []string{"image not found"}},
		"complete-kill":            {"✗ failed (exit 3) · recovered", "account personal", []string{"recovered from its completion record"}, []string{"ended:"}},
		"complete-uncertain":       {"! interrupted · outcome unknown", "account personal", []string{"no finish or exit is known"}, []string{"ended:", "exit 143"}},
		"preflight":                {"preparing", "—", []string{"The controller has yet to grant permission for the first change."}, []string{"another operation"}},
		"reused-id":                {"? not recorded", "—", []string{"its result is in the controller log", "an earlier, unrelated use of this ID:", "account import · asked by box earlier-operator"}, []string{"ended:"}},
	} {
		f, ok := frames[name]
		if !ok || len(f.Operations) != 1 {
			t.Fatalf("%s: %+v", name, f)
		}
		o := f.Operations[0]
		if state, _ := m.state(o); !strings.Contains(state, c.state) {
			t.Errorf("%s: STATE %q, want %q", name, state, c.state)
		}
		if got := on(o); got != c.on {
			t.Errorf("%s: ON %q, want %q", name, got, c.on)
		}
		steps := strings.Join(m.steps(o), "\n")
		for _, w := range c.steps {
			if !strings.Contains(steps, w) {
				t.Errorf("%s: steps miss %q:\n%s", name, w, steps)
			}
		}
		bare := o
		bare.Explanation = "" // the controller's own sentence is checked by the controller
		own := strings.Join(m.steps(bare), "\n")
		for _, w := range c.absent {
			if strings.Contains(own, w) {
				t.Errorf("%s: steps say %q:\n%s", name, w, own)
			}
		}
	}
	partial := frames["partial-history"]
	_, out := render(t, newModel(Options{Host: true, Operation: "op-gone"}), 120, 30, FrameMsg{Frame: partial})
	if partial.HistoryComplete || !strings.Contains(out, "is not among the known records; the durable history is unavailable now") {
		t.Fatalf("partial history:\n%s", out)
	}
}

// archyAstra2 (review of e9f8daa2): steps stay on the requested record while it
// is absent, and come back with it.
func TestRequestedStepsStayOnTheirRecord(t *testing.T) {
	own := op("requested-record-0123", "box.start", "", "complete", "10:00:00", "10:01:00", func(o *Operation) { o.Target = "alpha" })
	other := op("unrelated-record-0456", "box.destroy", "", "complete", "11:00:00", "11:01:00", func(o *Operation) { o.Target = "beta" })
	for _, complete := range []bool{false, true} {
		for _, previouslyPresent := range []bool{false, true} {
			t.Run(fmt.Sprintf("complete%t/previouslyPresent%t", complete, previouslyPresent), func(t *testing.T) {
				m := newModel(Options{Host: true, Operation: "requested-record-0123"})
				if previouslyPresent {
					var prior string
					m, prior = render(t, m, 120, 24, frame([]Operation{own, other}, true))
					if !strings.Contains(prior, "Steps of box start alpha") {
						t.Fatal(prior)
					}
				}
				next, screen := render(t, m, 120, 24, frame([]Operation{other}, complete))
				for _, line := range strings.Split(screen, "\n") {
					if strings.Contains(line, "! operation") || strings.Contains(line, "Steps of") || strings.Contains(line, "full record:") {
						t.Log(line)
					}
				}
				if strings.Contains(screen, "Steps of box destroy beta") {
					t.Error("opened a different operation's steps without a selection")
				}
				_, restored := render(t, next, 120, 24, frame([]Operation{other, own}, true))
				if !strings.Contains(restored, "Steps of box start alpha") {
					t.Error("did not return to requested operation when its frame came back")
				}
			})
		}
	}
}

func TestAnAbsentRecordStaysSelectedUntilAKeyPicksAnother(t *testing.T) {
	m, out := render(t, newModel(Options{Host: true, Operation: "op-gone"}), 120, 30, frame(sample(), true), key("enter"))
	if m.details || !strings.Contains(out, "! operation op-gone is not in the controller's list") || strings.Contains(out, "▸") {
		t.Fatalf("closed steps hide the absence or select a row:\n%s", out)
	}
	m, out = render(t, m, 120, 30, key("down"), key("enter"))
	if m.selectedID == "op-gone" || !m.details || !strings.Contains(out, "▸") || !strings.Contains(out, "id "+m.selectedID) {
		t.Fatalf("a key did not pick another record: %s\n%s", m.selectedID, out)
	}
}

// archyAstra (review of 5b946f9e): a shrinking list keeps its rows in view, and
// the earlier record's action and actor are drawn at every width.
func TestAShorterListKeepsItsRowsInView(t *testing.T) {
	var records []Operation
	for i := 0; i < 32; i++ {
		id := fmt.Sprintf("record-%03d", i)
		records = append(records, op(id, "box.start", "", "complete", "10:00:00", "10:01:00", nil))
	}
	records[0].Target = "kept-box"
	for _, selected := range []int{1, 31} {
		t.Run(records[selected].ID, func(t *testing.T) {
			id := records[selected].ID
			m, _ := render(t, newModel(Options{Host: true, Operation: id}), 80, 14, frame(records, true))
			m, screen := render(t, m, 80, 14, frame(records[:1], false))
			if !strings.Contains(screen, "Steps of operation "+id) || strings.Contains(screen, "Steps of box start kept-box") {
				t.Fatalf("the missing selection changed:\n%s", screen)
			}
			if !strings.Contains(screen, "kept-box") {
				t.Fatalf("partial history contains a box start but the table hides it:\n%s", screen)
			}
			_, screen = render(t, m, 80, 14, key("down"))
			if !strings.Contains(screen, "Steps of box start kept-box") {
				t.Fatalf("explicit selection did not open the remaining record:\n%s", screen)
			}
		})
	}
}

func TestTheEarlierRecordIsReadableAtEveryWidth(t *testing.T) {
	raw, err := os.ReadFile("testdata/controller-frames.json")
	if err != nil {
		t.Fatal(err)
	}
	var frames map[string]controller.ReceiptWatchFrame
	if err := json.Unmarshal(raw, &frames); err != nil {
		t.Fatal(err)
	}
	f := frames["reused-id"]
	if len(f.Operations) != 1 || f.Operations[0].Historical == nil {
		t.Fatal("expected current and historical receipts")
	}
	for _, width := range []int{60, 80, 120} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			_, screen := render(t, newModel(Options{Host: true, Operation: f.Operations[0].ID}), width, 30, FrameMsg{Frame: f})
			for _, text := range []string{"account import", "earlier-operator", "not recorded"} {
				if !strings.Contains(screen, text) {
					t.Errorf("missing %q in drawn steps:\n%s", text, screen)
				}
			}
		})
	}
}

// archyFable (review of 5b946f9e): a record from an earlier day shows its day,
// in the table and in its steps; today's keep the time alone.
func TestARecordFromAnEarlierDayShowsItsDay(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	old := op("op-yesterday", "box.recreate", "", "complete", "14:06:02", "14:10:04", func(o *Operation) {
		o.Scope = writes(boxRes("coder"))
	})
	old.Started, old.Finished = old.Started.AddDate(0, 0, -1), old.Finished.AddDate(0, 0, -1)
	today := op("op-today", "box.stop", "", "complete", "14:06:02", "14:06:05", func(o *Operation) {
		o.Started = o.Started.AddDate(0, 0, -1)
		o.Scope = writes(boxRes("web"))
	})
	m, out := render(t, newModel(Options{Host: true, Operation: "op-yesterday"}), 120, 30, frame([]Operation{old, today}, true))
	if !strings.Contains(out, "2026-11-30 14:10  host  box recreate") || !strings.Contains(strings.Join(strings.Fields(out), " "), "14:06:05 host box stop") {
		t.Fatalf("END does not tell the days apart:\n%s", out)
	}
	if steps := strings.Join(m.steps(old), "\n"); !strings.Contains(steps, "2026-11-30 14:06  accepted by the controller") || !strings.Contains(steps, "2026-11-30 14:10  ended: done") {
		t.Fatalf("steps do not tell the day:\n%s", steps)
	}
}

// WHO is the asker. Both headers and every row keep it two spaces before WHAT,
// even where a narrow pane shrinks columns to their headings.
func TestWhoColumnFollowsSectionTime(t *testing.T) {
	for _, width := range []int{120, 80, 60, 44, 36} {
		_, out := render(t, newModel(Options{}), width, 30, frame(sample(), true))
		lines := strings.Split(out, "\n")
		for _, label := range []string{"START", "END"} {
			at := -1
			for i, line := range lines {
				if strings.Join(strings.Fields(line), " ") == label+" WHO WHAT ON STATE" {
					at = i
					break
				}
			}
			if at < 0 {
				t.Fatalf("width %d: no %s WHO WHAT ON STATE header:\n%s", width, label, out)
			}
			whatAt := strings.Index(lines[at], "WHAT") // the header is ASCII
			rows := 0
			for _, line := range lines[at+1:] {
				cells := []rune(line)
				if len(cells) <= whatAt || strings.TrimSpace(line) == "" || strings.HasPrefix(line, "─") {
					break
				}
				if string(cells[whatAt-2:whatAt]) != "  " || cells[whatAt] == ' ' {
					t.Fatalf("width %d: WHO and WHAT are not two spaces apart in %s:\n%s\n%s", width, label, lines[at], line)
				}
				rows++
			}
			if rows == 0 {
				t.Fatalf("width %d: no rows under %s:\n%s", width, label, out)
			}
		}
	}
}

func TestActivitySectionsShowTheirSortTime(t *testing.T) {
	ops := []Operation{
		op("newer-start", "box.stop", "", "complete", "14:08:00", "14:08:05", nil),
		op("running-old", "box.attach", "", "pending", "14:04:20", "", nil),
		op("earlier-start", "box.recreate", "", "complete", "14:06:02", "14:10:04", nil),
		op("unknown-end", "box.destroy", "", "interrupted", "14:01:00", "", nil),
		op("running-new", "box.restart", "", "pending", "14:11:50", "", nil),
		op("recovered", "box.start", "", "recovered", "14:02:00", "", func(o *Operation) {
			o.Recovery = &controller.Recovery{At: at("14:05:00")}
		}),
	}
	_, screen := render(t, newModel(Options{}), 120, 20, frame(ops, true))
	remaining := strings.Join(strings.Fields(screen), " ")
	for _, text := range []string{
		"START WHO WHAT ON STATE",
		"14:11:50 host box restart",
		"14:04:20 host box attach",
		strings.Repeat("─", 120),
		"END WHO WHAT ON STATE",
		"14:10:04 host box recreate",
		"14:08:05 host box stop",
		"14:05:00 host box start",
		"— host box destroy",
	} {
		_, after, found := strings.Cut(remaining, text)
		if !found {
			t.Fatalf("missing or out of order %q:\n%s", text, screen)
		}
		remaining = after
	}
}

func TestActivitySelectionCrossesSectionDividerInShortPane(t *testing.T) {
	ops := sample()
	m, _ := render(t, newModel(Options{}), 60, 8, frame(ops, true), key("down"))
	chosen, ok := m.record()
	if !ok || !running(chosen) {
		t.Fatal("expected to select a running operation")
	}
	chosen.State, chosen.Finished = "complete", at("14:11:58")
	for i := range ops {
		if ops[i].ID == chosen.ID {
			ops[i] = chosen
		}
	}
	m, screen := render(t, m, 60, 8, frame(ops, true))
	if m.selectedID != chosen.ID || !strings.Contains(screen, "▸ 14:11:58") ||
		!strings.Contains(strings.Join(strings.Fields(screen), " "), "END WHO WHAT ON STATE") {
		t.Fatalf("lost the selection or its header when it finished:\n%s", screen)
	}
}
