package markdownview_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// The variance record lists every example whose observation differs from
// its expectation, with both, and gives each one exactly one reason. It is
// checked in beside the inputs and compared with every run.
const varianceFile = "variances.json"

// Reason statuses. Only an approved limit may stay in a finished
// candidate (finalProblems); the others name work or a decision still open.
const (
	statusDefect   = "defect"         // a divergence the candidate corrects
	statusPending  = "pending"        // awaits leogr's decision; recorded so it stays visible
	statusProposed = "proposed-limit" // a terminal limit recommended to keep, awaiting approval
	statusLimit    = "limit"          // a terminal limit leogr approved (approval names where)
)

// unclassified holds differences nobody has given a reason yet. It is
// written only by the update mode, and it always fails the test.
const unclassified = "unclassified"

type varianceRecord struct {
	About          string          `json:"about"`
	Surface        string          `json:"surface"`
	Reasons        []reason        `json:"reasons"`
	Normalizations []normalization `json:"normalizations"`
	Variances      []variance      `json:"variances"`
}

type reason struct {
	Reason   string   `json:"reason"`
	Status   string   `json:"status"`
	Summary  string   `json:"summary"`
	Cost     string   `json:"cost"`
	Approval string   `json:"approval"`
	IDs      []string `json:"ids"`
	// Example shows a reason that asks for leogr's decision (pending,
	// proposed or approved) on one of its examples, as a person sees it.
	Example *reasonExample `json:"example,omitempty"`
}

// reasonExample is one example of a reason: its Markdown, the rows the
// terminal shows at exampleWidth, and the published HTML a browser shows.
type reasonExample struct {
	ID       string   `json:"id"`
	Markdown string   `json:"markdown"`
	Terminal []string `json:"terminal"`
	HTML     string   `json:"html"`
}

// exampleWidth is a narrow pane's width, where the limits were checked.
const exampleWidth = 60

// decided reports a status that asks for, or has, leogr's decision.
func decided(status string) bool {
	return status == statusPending || status == statusProposed || status == statusLimit
}

func exampleOf(ex conformanceExample, theme spaceview.Theme) *reasonExample {
	return &reasonExample{ID: ex.ID, Markdown: ex.Markdown, Terminal: terminalRows(ex.Markdown, exampleWidth, theme), HTML: ex.HTML}
}

type variance struct {
	N        int      `json:"n"`
	ID       string   `json:"id"`
	Section  string   `json:"section"`
	Expected []string `json:"expected"`
	Actual   []string `json:"actual"`
}

func readVarianceRecord() (varianceRecord, error) {
	var rec varianceRecord
	data, err := os.ReadFile(filepath.Join(conformanceDir, varianceFile))
	if err != nil {
		return rec, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rec); err != nil {
		return rec, fmt.Errorf("%s: %w", varianceFile, err)
	}
	return rec, nil
}

// write gives the record one reason field per line, its IDs on one line,
// and each variance's lists one entry per line, so a change reads as a
// short diff.
func (rec varianceRecord) write() error {
	var b bytes.Buffer
	str := func(s string) string {
		data, _ := json.Marshal(s)
		return string(data)
	}
	list := func(indent string, items []string) string {
		if len(items) == 0 {
			return "[]"
		}
		var l strings.Builder
		l.WriteString("[\n")
		for i, item := range items {
			l.WriteString(indent + "  " + str(item))
			if i < len(items)-1 {
				l.WriteByte(',')
			}
			l.WriteByte('\n')
		}
		l.WriteString(indent + "]")
		return l.String()
	}
	fmt.Fprintf(&b, "{\n  \"about\": %s,\n  \"surface\": %s,\n  \"reasons\": [\n", str(rec.About), str(rec.Surface))
	for i, r := range rec.Reasons {
		ids, _ := json.Marshal(r.IDs)
		fmt.Fprintf(&b, "    {\n      \"reason\": %s,\n      \"status\": %s,\n      \"summary\": %s,\n      \"cost\": %s,\n      \"approval\": %s,\n      \"ids\": %s",
			str(r.Reason), str(r.Status), str(r.Summary), str(r.Cost), str(r.Approval), ids)
		if e := r.Example; e != nil {
			fmt.Fprintf(&b, ",\n      \"example\": {\n        \"id\": %s,\n        \"markdown\": %s,\n        \"terminal\": %s,\n        \"html\": %s\n      }",
				str(e.ID), str(e.Markdown), list("        ", e.Terminal), str(e.HTML))
		}
		b.WriteString("\n    }")
		if i < len(rec.Reasons)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("  ],\n  \"normalizations\": [\n")
	for i, n := range rec.Normalizations {
		ids, _ := json.Marshal(n.IDs)
		fmt.Fprintf(&b, "    {\n      \"name\": %s,\n      \"summary\": %s,\n      \"ids\": %s\n    }", str(n.Name), str(n.Summary), ids)
		if i < len(rec.Normalizations)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("  ],\n  \"variances\": [\n")
	for i, v := range rec.Variances {
		fmt.Fprintf(&b, "    {\n      \"n\": %d,\n      \"id\": %s,\n      \"section\": %s,\n      \"expected\": %s,\n      \"actual\": %s\n    }",
			v.N, str(v.ID), str(v.Section), list("      ", v.Expected), list("      ", v.Actual))
		if i < len(rec.Variances)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("  ]\n}\n")
	return os.WriteFile(filepath.Join(conformanceDir, varianceFile), b.Bytes(), 0o644)
}

// measured is one example's observation and its expectation, and the
// normalizations that applied to it.
type measured struct {
	example  conformanceExample
	expected []string
	actual   []string
	effects  map[string]bool
}

func (m measured) differs() bool { return !slices.Equal(m.expected, m.actual) }

// check compares the record with this run's measurements. Every problem is
// one line naming the ID and the remedy.
func (rec varianceRecord) check(runs []measured, theme spaceview.Theme) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	known := map[string]measured{}
	for _, m := range runs {
		known[m.example.ID] = m
	}

	reasonOf := map[string]string{}
	for _, r := range rec.Reasons {
		switch r.Status {
		case statusDefect, statusPending, statusProposed:
		case statusLimit:
			if strings.TrimSpace(r.Approval) == "" {
				add("reason %s is an approved limit with no approval reference", r.Reason)
			}
		default:
			add("reason %s has status %q; use defect, pending, proposed-limit or limit", r.Reason, r.Status)
		}
		if r.Reason == unclassified {
			add("%d differences are unclassified: give each a reason in %s (%s)", len(r.IDs), varianceFile, strings.Join(r.IDs, ", "))
		}
		if len(r.IDs) == 0 {
			add("reason %s names no example: remove it", r.Reason)
		}
		if strings.TrimSpace(r.Summary) == "" {
			add("reason %s has no summary", r.Reason)
		}
		for _, id := range r.IDs {
			if prev, dup := reasonOf[id]; dup {
				add("%s is listed under both %s and %s", id, prev, r.Reason)
			}
			reasonOf[id] = r.Reason
			if _, ok := known[id]; !ok {
				add("reason %s names %s, which is not a published example", r.Reason, id)
			}
		}
		switch e := r.Example; {
		case !decided(r.Status) && e != nil:
			add("reason %s is %s and shows an example: only a decision shows one", r.Reason, r.Status)
		case !decided(r.Status):
		case e == nil || !slices.Contains(r.IDs, e.ID):
			add("reason %s shows no example of its own: rewrite it with YOLOCTL_CONFORMANCE_UPDATE=1", r.Reason)
		default:
			if m, ok := known[e.ID]; ok {
				if want := exampleOf(m.example, theme); e.Markdown != want.Markdown || e.HTML != want.HTML || !slices.Equal(e.Terminal, want.Terminal) {
					add("reason %s: its example %s no longer shows as recorded: rewrite it with YOLOCTL_CONFORMANCE_UPDATE=1 and review it", r.Reason, e.ID)
				}
			}
		}
	}
	want := normalizationsFrom(runs)
	if len(rec.Normalizations) != len(want) {
		add("the record lists %d normalizations, the runner applies %d: rewrite them with YOLOCTL_CONFORMANCE_UPDATE=1", len(rec.Normalizations), len(want))
	} else {
		for i, n := range want {
			if got := rec.Normalizations[i]; got.Name != n.Name || got.Summary != n.Summary || !slices.Equal(got.IDs, n.IDs) {
				add("normalization %s affects %d examples, the record lists %d under %s: rewrite them with YOLOCTL_CONFORMANCE_UPDATE=1", n.Name, len(n.IDs), len(got.IDs), got.Name)
			}
		}
	}

	recorded := map[string]variance{}
	for i, v := range rec.Variances {
		if v.N != i+1 {
			add("variance %s is numbered %d, expected %d", v.ID, v.N, i+1)
		}
		if _, dup := recorded[v.ID]; dup {
			add("%s is recorded twice", v.ID)
		}
		recorded[v.ID] = v
		if _, ok := known[v.ID]; !ok {
			add("%s is recorded but is not a published example", v.ID)
		}
	}

	order := 0
	for _, m := range runs {
		id := m.example.ID
		v, isRecorded := recorded[id]
		_, hasReason := reasonOf[id]
		if !m.differs() {
			if isRecorded || hasReason {
				add("%s now matches its expectation: remove its stale variance and reason entry", id)
			}
			continue
		}
		if !isRecorded {
			add("%s differs and is not recorded (unexplained difference)", id)
			continue
		}
		if rec.Variances[order].ID != id {
			add("%s is out of published order in the record", id)
		}
		order++
		if !slices.Equal(v.Expected, m.expected) {
			add("%s: the expectation changed from %q to %q", id, v.Expected, m.expected)
		}
		if !slices.Equal(v.Actual, m.actual) {
			add("%s: the renderer's result changed (unclassified change) from %q to %q", id, v.Actual, m.actual)
		}
		if !hasReason {
			add("%s differs and has no reason", id)
		}
	}
	return problems
}

// finalProblems are the reasons a finished candidate may not keep: every
// status but an approved limit. The candidate's gate runs the test with
// YOLOCTL_CONFORMANCE_FINAL=1; a baseline or a build in progress does not.
func (rec varianceRecord) finalProblems() []string {
	var problems []string
	for _, r := range rec.Reasons {
		if r.Status != statusLimit {
			problems = append(problems, fmt.Sprintf("reason %s is %s with %d examples: a finished candidate keeps only approved limits (%s)", r.Reason, r.Status, len(r.IDs), strings.Join(r.IDs, ", ")))
		}
	}
	return problems
}

// updated is the record rewritten from this run: the variances as
// measured, each reason keeping the examples that still differ, and new
// differences under unclassified. An example held as pending, proposed or
// approved whose result or expectation changed goes to unclassified too:
// what was decided or proposed is no longer what is shown.
func (rec varianceRecord) updated(runs []measured, theme spaceview.Theme) (varianceRecord, []string) {
	var notes []string
	now := map[string]variance{}
	out := varianceRecord{About: rec.About, Surface: rec.Surface, Normalizations: normalizationsFrom(runs)}
	byID := map[string]conformanceExample{}
	for _, m := range runs {
		byID[m.example.ID] = m.example
	}
	for _, m := range runs {
		if m.differs() {
			v := variance{N: len(out.Variances) + 1, ID: m.example.ID, Section: m.example.Section, Expected: m.expected, Actual: m.actual}
			now[v.ID] = v
			out.Variances = append(out.Variances, v)
		}
	}
	reasoned := map[string]bool{}
	old := map[string]variance{}
	for _, v := range rec.Variances {
		old[v.ID] = v
	}
	changed := func(id string) bool {
		prev, ok := old[id]
		return ok && (!slices.Equal(prev.Actual, now[id].Actual) || !slices.Equal(prev.Expected, now[id].Expected))
	}
	for _, r := range rec.Reasons {
		var ids []string
		for _, id := range r.IDs {
			if _, differs := now[id]; !differs {
				notes = append(notes, fmt.Sprintf("%s now matches: removed from %s", id, r.Reason))
				continue
			}
			if r.Status != statusDefect && r.Reason != unclassified && changed(id) {
				notes = append(notes, fmt.Sprintf("%s changed: moved from %s %s to %s for a new review", id, r.Status, r.Reason, unclassified))
				continue
			}
			ids = append(ids, id)
			reasoned[id] = true
		}
		if len(ids) == 0 {
			notes = append(notes, fmt.Sprintf("reason %s names no remaining example: removed", r.Reason))
			continue
		}
		r.IDs = ids
		prev := r.Example
		r.Example = nil
		if decided(r.Status) {
			id := ids[0] // the reviewed example stays while it differs
			if prev != nil && slices.Contains(ids, prev.ID) {
				id = prev.ID
			}
			r.Example = exampleOf(byID[id], theme)
		}
		out.Reasons = append(out.Reasons, r)
	}
	var fresh []string
	for _, v := range out.Variances {
		if reasoned[v.ID] && changed(v.ID) {
			notes = append(notes, fmt.Sprintf("%s changed; it keeps its defect reason: check it", v.ID))
		}
		if !reasoned[v.ID] {
			fresh = append(fresh, v.ID)
		}
	}
	if len(fresh) > 0 {
		i := slices.IndexFunc(out.Reasons, func(r reason) bool { return r.Reason == unclassified })
		if i < 0 {
			out.Reasons = append(out.Reasons, reason{Reason: unclassified, Status: statusDefect, Summary: "Not yet reviewed."})
			i = len(out.Reasons) - 1
		}
		out.Reasons[i].IDs = append(out.Reasons[i].IDs, fresh...)
		notes = append(notes, fmt.Sprintf("%d new differences under %s: %s", len(fresh), unclassified, strings.Join(fresh, ", ")))
	}
	return out, notes
}
