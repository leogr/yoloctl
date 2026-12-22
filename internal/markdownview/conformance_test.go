package markdownview_test

import (
	"os"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// TestConformance runs every numbered CommonMark 0.31.2 and GFM 0.29-gfm
// example through the shared renderer and compares what a reader sees with
// what the published HTML shows. Each difference must be in the variance
// record with the same expectation and result and one reason; the test
// fails on a missing or duplicate ID, an unexplained or changed
// difference, and a stale entry.
//
// To rewrite the record from the renderer after a deliberate change, run
// with YOLOCTL_CONFORMANCE_UPDATE=1, then review its diff: each new
// difference, and each held one whose result changed, lands under
// "unclassified" and fails until it gets a reason. A finished candidate's
// gate sets YOLOCTL_CONFORMANCE_FINAL=1, which also fails on every reason
// but an approved limit.
func TestConformance(t *testing.T) {
	examples, err := loadConformance()
	if err != nil {
		t.Fatal(err)
	}
	theme := spaceview.NewTheme(true, nil, nil)
	runs := make([]measured, 0, len(examples))
	differ := 0
	for _, ex := range examples {
		spaced := encodedLineFeed.MatchString(ex.Markdown)
		expected, err := expectHTML(ex.HTML, hasHeading, spaced)
		if err != nil {
			t.Fatalf("%s: published HTML: %v", ex.ID, err)
		}
		actual, effects := observe(ex.Markdown, theme)
		if err := exampleEffects(ex, spaced, expected, actual, effects); err != nil {
			t.Fatalf("%s: %v", ex.ID, err)
		}
		m := measured{example: ex, expected: obsStrings(expected), actual: obsStrings(actual), effects: effects}
		if m.differs() {
			differ++
		}
		runs = append(runs, m)
	}
	t.Logf("%d examples, %d differ from the published HTML (exact heading levels: %v, block indexes: %v)", len(runs), differ, hasHeading, hasBlockIndex)

	rec, err := readVarianceRecord()
	if os.Getenv("YOLOCTL_CONFORMANCE_UPDATE") != "" {
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		var notes []string
		rec, notes = rec.updated(runs, theme)
		for _, note := range notes {
			t.Log(note)
		}
		if err := rec.write(); err != nil {
			t.Fatal(err)
		}
		t.Logf("rewrote %s/%s", conformanceDir, varianceFile)
	} else if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, r := range rec.Reasons {
		counts[r.Status] += len(r.IDs)
	}
	t.Logf("by status: %d defect, %d pending, %d proposed-limit, %d limit", counts[statusDefect], counts[statusPending], counts[statusProposed], counts[statusLimit])
	problems := rec.check(runs, theme)
	if os.Getenv("YOLOCTL_CONFORMANCE_FINAL") != "" {
		problems = append(problems, rec.finalProblems()...)
	}
	if len(problems) > 0 {
		t.Errorf("%d problems with %s/%s:\n%s", len(problems), conformanceDir, varianceFile, strings.Join(problems, "\n"))
	}
}
