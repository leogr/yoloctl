package markdownview

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// fixtureCase is one entry of testdata/fixtures/expect.json (see its
// README). The chat and Follow tests read the same file.
type fixtureCase struct {
	File    string `json:"file"`
	Grammar bool   `json:"grammar"`
	Summary string `json:"summary"`
}

// The one-line summary of each real-message shape (plan §5, §6).
func TestFixtureSummaries(t *testing.T) {
	data, err := os.ReadFile("testdata/fixtures/expect.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []fixtureCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.File, func(t *testing.T) {
			if c.Grammar {
				t.Skip("needs the shared grammar (plan §3)")
			}
			raw, err := os.ReadFile(filepath.Join("testdata/fixtures", c.File))
			if err != nil {
				t.Fatal(err)
			}
			text := string(raw)
			marks := ParseChoiceOutcomes(text)
			// No outcome is verified here: a well-formed one shows its note.
			got := Summary(text, SummaryOptions{Outcome: func(n int) (string, bool) {
				for _, m := range marks {
					if m.Occurrence == n {
						return m.Label, true
					}
				}
				return "", false
			}})
			if got != c.Summary {
				t.Errorf("summary %q, want %q", got, c.Summary)
			}
		})
	}
}
