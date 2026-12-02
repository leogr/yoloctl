package admit

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestReviewedFixturesAreAdmittedAndOthersRejected(t *testing.T) {
	for dir, want := range map[string]bool{"fixtures": true, "rejected": false} {
		files, err := filepath.Glob("../testdata/" + dir + "/*.mmd")
		if err != nil || len(files) == 0 {
			t.Fatal(dir, err)
		}
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if d := Check(string(b)); d.Admitted() != want || d.Kind == Unknown && want {
				t.Errorf("%s: %+v", f, d)
			}
		}
	}
}

func TestAcceptAndRejectTable(t *testing.T) {
	for _, tc := range []struct {
		source string
		reason string // "" = admitted
	}{
		// a block with no message inside it: the renderer frames it around the
		// next message, after its end, or draws no frame (archyFable, step C)
		{"sequenceDiagram\nalt a\nNote over A: only\nend\nA->>B: go", "line 4: the block opened on line 2 has no message inside it; add one or remove the block"},
		{"sequenceDiagram\nA->>B: m1\nloop z\nNote over A: idle\nend\nA->>B: go", "line 5: the block opened on line 3 has no message inside it; add one or remove the block"},
		{"sequenceDiagram\nA->>B: go\nopt quiet\nNote over A,B: nothing to do\nend\nB->>A: ok", "line 5: the block opened on line 3 has no message inside it; add one or remove the block"},
		{"sequenceDiagram\nalt a\nend\nA->>B: go", "line 3: the block opened on line 2 has no message inside it; add one or remove the block"},
		{"sequenceDiagram\nloop x\nalt y\nend\nA->>B: m\nend", "line 4: the block opened on line 3 has no message inside it; add one or remove the block"},
		{"sequenceDiagram\nloop x;alt y;end;A->>B: m;end", "line 2: the block opened on line 2 has no message inside it; add one or remove the block"},
		{"sequenceDiagram\nloop x\nalt y\nA->>B: m\nend\nend", ""}, // the outer block holds the inner one's message
		{"sequenceDiagram\nloop x\nA->>A: self\nend", ""},
		// note placement (deep QA D1/D2): every placement is admitted, as the
		// renderer draws notes and blocks in statement order and widens each
		// frame to its notes (renderer patch 13)
		{"sequenceDiagram\nA->>B: m\nalt x\nA->>B: n\nend\nNote right of B: after", ""},
		{"sequenceDiagram\nA->>B: m\nalt x\nA->>B: n\nend\nNote over A,B: after", ""},
		{"sequenceDiagram\nA->>B: m\nalt x\nNote over A,B: first\nA->>B: n\nend", ""},
		{"sequenceDiagram\nalt x\nA->>B: n\nelse y\nNote over A,B: n\nA->>B: o\nend", ""},
		{"sequenceDiagram\nloop x\nalt y\nA->>B: n\nend\nA->>B: o\nend\nNote over A: after", ""},
		{"sequenceDiagram\nalt x\nA->>B: n\nend\nB->>A: o\nNote right of B: fine", ""},
		{"sequenceDiagram\nNote over A: first\nA->>B: m", ""},
		{"sequenceDiagram\nA->>B: m\nNote right of B: one\nNote left of A: two", ""},
		{"sequenceDiagram\nalt x\nA->>B: n\nNote left of A: l\nend", ""},
		{"sequenceDiagram\nalt x\nA->>B: n\nNote right of B: r\nend", ""},
		// interior side notes stay: the frame is A–D
		{"sequenceDiagram\nparticipant A\nparticipant B\nparticipant C\nparticipant D\nalt x\nA->>D: n\nB->>C: m\nNote right of B: hi\nNote left of C: ho\nend", ""},
		{"sequenceDiagram\nparticipant A\nparticipant B\nparticipant C\nalt x\nB->>C: n\nNote left of A: l\nend", ""},
		{"sequenceDiagram\nparticipant A\nparticipant B\nparticipant C\nalt x\nB->>C: n\nNote over A: o\nend", ""},
		{"sequenceDiagram\nparticipant A\nparticipant B\nparticipant C\nalt x\nB->>C: n\nNote over B,C: o\nend", ""},
		// a block's span includes its nested blocks' messages, before and after the note
		{"sequenceDiagram\nparticipant A\nparticipant B\nparticipant C\nloop x\nA->>B: n\nNote over C: o\nalt y\nB->>C: m\nend\nend", ""},
		{"sequenceDiagram\nparticipant A\nparticipant B\nparticipant C\nloop x\nA->>C: n\nalt y\nA->>B: m\nNote over C: o\nend\nend", ""},
		// flowchart
		{"graph TD\nA-->B", ""},
		{"flowchart TB\n  A[x] --> B{y} --> C(z)", ""},
		{"flowchart LR\nA[\"quoted ] [ ok\"] --> B", ""},
		{"flowchart LR\nA -- label text --> B", ""},
		{"flowchart LR\nA -->|why| B\nA -.-> C\nA ==> D\nA --- E", ""},
		{"flowchart LR\n%% comment\nA & B --> C & D;", ""},
		{"flowchart LR\nsubgraph one\nA\nend\nsubgraph two words\nB\nend\nsubgraph t[Three]\nC\nend", ""},
		// quoted edge labels: one Mermaid string, drawn as that text unquoted
		{"flowchart LR\nA -- \"x\" --> B", ""},
		{"flowchart LR\nA -->|\"x\"| B\nA -.->|\"y\"| C\nA ==>|\"z\"| D\nA ---|\"w\"| E", ""},
		{"flowchart TD\nA -->|\"x\"| B -- \"two words\" --> C & D", ""},
		{"flowchart LR\nA --  \"x\"  --> B\nA-- \"y\"-->C\nA -->|\"z\"|D", ""},
		{"flowchart LR\nA -->|\"a (b) [c] {d} | e --> f -.-> g; %% ❯\"| B", ""},
		{"flowchart LR\nA -- \"a (b) [c] {d}; %% ❯ -- -> == e.g.\" --> B", ""},
		{"flowchart LR\nA -->|\"say #34;hi#34;\"| B\nA -- \"say #34;hi#34;\" --> C", ""}, // #34; is Mermaid's quote
		// other entity codes: Mermaid draws their character, the renderer the code
		{"flowchart LR\nA -->|\"file #2, R&D, C#; # x; #\"| B\nA -- \"issue #12 and #x\" --> C", ""},
		{"flowchart LR\nA -->|\"say #quot;ok#quot;\"| B", "line 2: entity code #quot; is not supported (only #34;)"},
		{"flowchart LR\nA -- \"say #quot;ok#quot;\" --> B", "line 2: entity code #quot; is not supported (only #34;)"},
		{"flowchart LR\nA -->|\"ready #9829;\"| B", "line 2: entity code #9829; is not supported (only #34;)"},
		{"flowchart LR\nA -- \"rev #35;2\" --> B", "line 2: entity code #35; is not supported (only #34;)"},
		{"flowchart LR\nA -->|\"#34;#034;\"| B", "line 2: entity code #034; is not supported (only #34;)"},
		{"flowchart LR\nA -->|\"a ##34;quot; #_x;\"| B", "line 2: entity code #_x; is not supported (only #34;)"},
		{"flowchart LR\nA -->|\"x| B", "line 2: unsupported edge label"},
		{"flowchart LR\nA -->|x\"| B", "line 2: unsupported edge label"},
		{"flowchart LR\nA -- \"x --> B", "line 2: unsupported edge label"},
		{"flowchart LR\nA -- x\" --> B", "line 2: unsupported edge label"},
		{"flowchart LR\nA -->|\"a \\\"b\\\" c\"| B", "line 2: unsupported edge label"}, // no backslash escape in Mermaid
		{"flowchart LR\nA -- \"a \"b\" c\" --> B", "line 2: unsupported edge label"},
		{"flowchart LR\nA -->|\"x\" y| B", "line 2: unsupported edge label"},
		{"flowchart LR\nA -->|y \"x\"| B", "line 2: unsupported edge label"},
		{"flowchart LR\nA -- \"x\" y --> B", "line 2: unsupported edge label"},
		{"flowchart LR\nA -- y \"x\" --> B", "line 2: unsupported edge label"},
		{"flowchart LR\nA -->| \"x\" | B", "line 2: unsupported edge label"},
		{"flowchart LR\nA --> |\"x\"| B", "line 2: an edge label must follow its arrow without a space"}, // drawn as a node "|"x"| B"
		{"flowchart LR\nA -->|\"x\" | B", "line 2: unsupported edge label"},
		{"flowchart LR\nA -->|\"\"| B", "line 2: unsupported edge label"},
		{"flowchart LR\nA -- \" \" --> B", "line 2: unsupported edge label"},
		// spaces inside the quotes: drawn where the unquoted label is trimmed
		{"flowchart LR\nA -->|\" x\"| B", "line 2: a quoted edge label cannot start or end with a space"},
		{"flowchart LR\nA -->|\"x \"| B", "line 2: a quoted edge label cannot start or end with a space"},
		{"flowchart LR\nA -- \" x \" --> B", "line 2: a quoted edge label cannot start or end with a space"},
		{"flowchart LR\nA -->|\"\u00a0x\"| B", "line 2: a quoted edge label cannot start or end with a space"},
		{"flowchart LR\nA -- \"x\u3000\" --> B", "line 2: a quoted edge label cannot start or end with a space"},
		{"flowchart LR\nA -->|\"`**md**`\"| B", "line 2: unsupported edge label"}, // a Markdown string
		{"flowchart LR\nA -- \"`md`\" --> B", "line 2: unsupported edge label"},
		// the renderer ends `-- … -->` at its first -->, and reads | or a dotted
		// mark in it as the edge's: these labels need |"…"|
		{"flowchart LR\nA -- \"a --> b\" --> B", "line 2: unsupported edge label"},
		{"flowchart LR\nA -- \"a | b\" --> B", "line 2: unsupported edge label"},
		{"flowchart LR\nA -- \"a -.-> b\" --> B", "line 2: unsupported edge label"},
		{"flowchart LR\nA -- \"v1.-rc\" --> B", "line 2: unsupported edge label"},
		{"flowchart LR\nA -- \"x\" --- B", "line 2: unsupported edge label"},
		{"flowchart LR\nA -- \"x\" -.-> B", "line 2: unsupported edge label"},
		{"flowchart LR\nA -- \"x\" -->> B", "line 2: unsupported edge"},
		{"flowchart LR\nA -- \"x\" -->o B", "line 2: unsupported edge"},
		// shapes the pinned renderer misdraws, refused so they show as source
		{"flowchart LR\nA --> |x| B", "line 2: an edge label must follow its arrow without a space"}, // drawn as a node "|x| B"
		{"flowchart LR\nA ---  |x| B", "line 2: an edge label must follow its arrow without a space"},
		{"flowchart LR\nA -->|a;b| B", `line 2: a ";" in an edge label needs quotes`}, // the statement ends at ;
		{"flowchart LR\nA -- a;b --> B", `line 2: a ";" in an edge label needs quotes`},
		{"flowchart LR\nA -->|say #34;hi#34;| B", `line 2: a ";" in an edge label needs quotes`},
		{"flowchart LR\nA -->|\"a;b\"| B\nA -- \"a;b\" --> C", ""},          // quoted, it draws
		{"flowchart LR\nA -- a-.b --> B", "line 2: unsupported edge label"}, // drawn dotted
		{"flowchart LR\nA -- v1.-rc --> B", "line 2: unsupported edge label"},
		{"flowchart LR\nA -->|a-.b| B\nA -- a.b --> C\nA -- a- b --> D", ""},
		{"flowchart LR\nA[x #quot;y#quot;] --> B", "line 2: entity code #quot; is not supported (only #34;)"},
		{"flowchart LR\nA[\"x #9829;\"] --> B", "line 2: entity code #9829; is not supported (only #34;)"},
		{"flowchart LR\nA{a #35; b} --> B", "line 2: entity code #35; is not supported (only #34;)"},
		{"flowchart LR\nA[say #34;hi#34;] --> B[\"file #2, C#\"]", ""},
		{"flowchart LR\nA[\"`**md**`\"] --> B", "line 2: Markdown node text is not supported"},
		{"flowchart LR\nA[`code`] --> B", ""}, // unquoted backticks are text in Mermaid too
		{"flowchart LR\nsubgraph s[say #34;hi#34;]\nA\nend", "line 2: entity code #34; is not supported in a subgraph title"},
		{"flowchart LR\nsubgraph two words #quot;x\nA\nend", "line 2: entity code #quot; is not supported in a subgraph title"},
		{"flowchart LR\nsubgraph two words #quot;\nA\nend", "line 2: entity code #quot; is not supported in a subgraph title"}, // its ; ends the line
		{"flowchart LR\nsubgraph two words;x\nA\nend", ""},                                                                     // Mermaid also ends the title at ;
		{"flowchart LR\nsubgraph s[t;u]\nA\nend", ""},
		{"flowchart LR\nA[a;b] --> B[\"c;d\"]", ""}, // ; inside brackets draws
		{"sequenceDiagram\nA->>B: say #quot;hi#quot;", "line 2: entity code #quot; is not supported in a sequence diagram"},
		{"sequenceDiagram\nA->>B: say #34;hi#34;", "line 2: entity code #34; is not supported in a sequence diagram"},
		{"sequenceDiagram\nparticipant A as x #9829;", "line 2: entity code #9829; is not supported in a sequence diagram"},
		{"sequenceDiagram\nA->>B: ticket 2", ""},
		// Mermaid ends a sequence statement at each ";" (before any "#"); the
		// renderer gets one statement per line, each checked at its own line.
		{"sequenceDiagram\nA->>B: x;B->>A: y", ""},
		{"sequenceDiagram\nA->>B: m\nNote over A: a;B->>A: yes", ""}, // a note, then a message
		{"sequenceDiagram;A->>B: hi", ""},                            // on the header line
		{"sequenceDiagram ; A->>B: x ; B->>A: y ;", ""},
		{"sequenceDiagram;\nA->>B: hi", ""},
		{"sequenceDiagram\n;\nA->>B: hi", ""},
		{"sequenceDiagram\nA->>B: hi;", ""}, // at a line's end
		{"sequenceDiagram\nA->>B: hi;;", ""},
		{"sequenceDiagram\nparticipant A;", ""},
		{"sequenceDiagram\nA->>B: hi\nactivate A;", ""},
		{"sequenceDiagram\nalt x\nA->>B: hi\nend;", ""},
		{"sequenceDiagram\nalt x;A->>B: m;else y;A->>B: n;end", ""},
		{"sequenceDiagram\nA->>B: hi; # c", "line 2: unsupported statement"}, // as a line that starts with "#": the renderer fails on it
		{"sequenceDiagram\nA->>B: x;B->>A: y # c", ""},                       // the first ; comes before the #
		{"sequenceDiagram\nA->>B: hi; %% c; B->>A: in the comment", ""},
		{"sequenceDiagram\nA->>B: hi;%%{init}%%", ""},
		{"sequenceDiagram\nA->>B: x;b", "line 2: unsupported statement"},
		{"sequenceDiagram\nalt x;y\nA->>B: m\nend", "line 2: unsupported statement"},
		{"sequenceDiagram\nalt x\nA->>B: m\nelse y;z\nA->>B: n\nend", "line 4: unsupported statement"},
		{"sequenceDiagram\nparticipant A as Al;ice", "line 2: unsupported statement"},
		{"sequenceDiagram\nA->>B: hi;A-xB: no", "line 2: unsupported arrow"},
		{"sequenceDiagram;sequenceDiagram", "line 1: unsupported statement"},
		{"sequenceDiagram\nA->>B: m\nalt x;Note over A,B: n;A->>B: o;end", ""},
		{"sequenceDiagram\nalt x;A->>B: m", "block without end"},
		{"sequenceDiagram\nA->>B: a#59;b", "line 2: entity code #59; is not supported in a sequence diagram"},
		{"sequenceDiagram;A->>B: #quot;", "line 1: entity code #quot; is not supported in a sequence diagram"},
		{"sequenceDiagram\nA->>B: build; %% example #59;", ""}, // the comment is not drawn (archyAstra)
		{"sequenceDiagram\nA->>B: build\n%% example #59;", ""},
		{"sequenceDiagram\nA->>B: build; B->>A: #59;", "line 2: entity code #59; is not supported in a sequence diagram"},
		{"sequenceDiagram\nA->>B: a #x %% #59;", "line 2: entity code #59; is not supported in a sequence diagram"}, // after "#", drawn as text
		{"sequenceDiagram\nA->>B: file #2, C#; B->>A: still text", ""},                                              // after the first "#", a ";" stays text
		{"sequenceDiagram\nA->>B: file #2, C#\nA->>B: hi # c;B->>A: next\n%% c;", ""},                               // "#" drawn as text: a known difference
		{"flowchart LR\nsubgraph \"Two\"\nB\nend", "line 2: quoted subgraph titles are not supported"},
		{"flowchart LR\nsubgraph t[\"Three\"]\nB\nend", "line 2: quoted subgraph titles are not supported"},
		{"flowchart LR\n\tA --> B", "contains control characters"}, // TAB: the renderer's protocol refuses it
		{"flowchart RL\nA-->B", "direction RL is not supported"},
		{"flowchart BT\nA-->B", "direction BT is not supported"},
		{"flowchart\nA-->B", "flowchart needs one direction (TD, TB or LR)"},
		{"flowchart LR\nA([stadium])", "line 2: unsupported node shape"},
		{"flowchart LR\nA[(db)]", "line 2: unsupported node shape"},
		{"flowchart LR\nA((c))", "line 2: unsupported node shape"},
		{"flowchart LR\nA[[sub]]", "line 2: unsupported node shape"},
		{"flowchart LR\nA{{hex}}", "line 2: unsupported node shape"},
		{"flowchart LR\nA>flag]", "line 2: unsupported node style or shape"},
		{"flowchart LR\nA:::hot --> B", "line 2: unsupported node style or shape"},
		{"flowchart LR\nA --o B", "line 2: unsupported edge"},
		{"flowchart LR\nA --x B", "line 2: unsupported edge"},
		{"flowchart LR\nA <--> B", "line 2: unsupported edge"},
		{"flowchart LR\nA ---> B", "line 2: unsupported edge"},
		{"flowchart LR\nstyle A fill:#f00", "line 2: style is not supported"},
		{"flowchart LR\nclick A call()", "line 2: click is not supported"},
		{"flowchart LR\nsubgraph x\nA", "subgraph without end"},
		{"flowchart LR\nend", "line 2: end without subgraph"},
		// sequence
		{"sequenceDiagram\nA->>B: hi\nB-->>A: ok\nA->B: x\nB-->A: y", ""},
		{"sequenceDiagram\nparticipant A as Alice\nactor B\nA->>+B: go\nB-->>-A: done", ""},
		{"sequenceDiagram\nNote left of A: x\nNote right of A: y\nNote over A,B: z", ""},
		{"sequenceDiagram\nalt a\nA->>B: x\nelse b\nA->>B: y\nend\nloop l\nA->>B: z\nend", ""},
		{"sequenceDiagram\nactivate A\ndeactivate A\nautonumber", ""},
		{"sequenceDiagram\nA-xB: lost", "line 2: unsupported arrow"},
		{"sequenceDiagram\nA--xB: lost", "line 2: unsupported arrow"},
		{"sequenceDiagram\nA-)B: async", "line 2: unsupported arrow"},
		{"sequenceDiagram\nA->>B", "line 2: message needs a text"},
		{"sequenceDiagram\nNote over A,B,C: x", "line 2: unsupported note"},
		{"sequenceDiagram\nNote left of A,B: x", "line 2: unsupported note"},
		{"sequenceDiagram\nelse x", "line 2: else outside a block"},
		{"sequenceDiagram\nloop x\nA->>B: y", "block without end"},
		{"sequenceDiagram\nrect rgb(0,0,0)\nend", "line 2: unsupported statement"},
		{"sequenceDiagram\nbox Aqua\nend", "line 2: unsupported statement"},
		// general
		{"classDiagram\nclass A", "only flowchart and sequence diagrams are drawn"},
		{"%% only a comment", "empty diagram"},
		{";", "empty diagram"},
		{"  ;  \n%% x\n ; ", "empty diagram"},
		{"", "empty diagram"},
		{"flowchart TD;\nA-->B;", ""},

		{"graph TD\nA[\x1b[31mred] --> B", "contains control characters"},
		{"graph TD\r\nA --> B", "contains control characters"},
		{"graph TD\nA[\xff] --> B", "not valid UTF-8"},
	} {
		d := Check(tc.source)
		if d.Reason != tc.reason {
			t.Errorf("%q: got %q, want %q", tc.source, d.Reason, tc.reason)
		}
	}
}

// Admission sets no size, count, label-length or nesting limit: the
// worker's memory and time limits bound what a diagram may cost.
func TestAdmissionSetsNoSizeLimits(t *testing.T) {
	var big strings.Builder
	big.WriteString("flowchart TD\n")
	for i := range 3000 { // well over 8 KiB
		fmt.Fprintf(&big, "N%d --> N%d\n", i, i+1)
	}
	var seq strings.Builder
	seq.WriteString("sequenceDiagram\n")
	for i := range 300 {
		fmt.Fprintf(&seq, "P%d->>P%d: %s\n", i%40, (i+1)%40, strings.Repeat("x", 3))
	}
	for _, source := range []string{
		big.String(),
		seq.String(),
		"flowchart TD\n" + strings.Repeat("a", 500) + " --> B[" + strings.Repeat("long ", 100) + "]",
		"sequenceDiagram\nparticipant " + strings.Repeat("p", 500) + "\n" + strings.Repeat("loop x\n", 8) + "A->>B: m\n" + strings.Repeat("end\n", 8),
	} {
		if d := Check(source); !d.Admitted() {
			t.Errorf("size or count refused: %q", d.Reason)
		}
	}
}

// Validation never rewrites: shapes and actors stay in the source the
// renderer receives (Check has no output besides its decision).
func TestValidationKeepsTheSourceUnchanged(t *testing.T) {
	source := "sequenceDiagram\n    actor U as User\n    U->>A: hi\n"
	before := strings.Clone(source)
	if d := Check(source); !d.Admitted() || source != before {
		t.Fatal(d)
	}
}

// Admission never panics, is deterministic, and admits only a known kind of
// valid UTF-8 source without control characters other than LF.
func FuzzAdmission(f *testing.F) {
	for _, seed := range []string{
		"flowchart LR\n A --> B\n", "graph TD\n A{x} -- y --> B(z)\n subgraph s[t]\n C\n end\n",
		"sequenceDiagram\n actor A as U\n A->>+B: hi\n alt x\n Note over A,B: n\n else y\n end\n",
		";", "%%\n", "flowchart LR\n A[\"a\"] -.->|l| B & C ==> D\n", "sequenceDiagram\n A-xB: no\n", "\xff",
		"flowchart LR\n A -->|\"a | b\"| B -- \"c d\" --> C\n",
		"sequenceDiagram;A->>B: x;Note over A: a;B->>A: y # c;d\n alt x;A->>B: m;end;\n",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, source string) {
		d := Check(source)
		if again := Check(source); again != d {
			t.Fatalf("not deterministic: %+v then %+v", d, again)
		}
		if !d.Admitted() {
			return
		}
		if d.Kind == Unknown || !utf8.ValidString(source) {
			t.Fatalf("admitted %+v for %q", d, source)
		}
		for _, r := range source {
			if r != '\n' && unicode.IsControl(r) {
				t.Fatalf("admitted a control character in %q", source)
			}
		}
		// What the renderer gets is admitted the same way, has no statement
		// separator left, and is rewritten only once.
		drawn := RendererSource(source)
		if again := Check(drawn); again != d {
			t.Fatalf("renderer source %q: %+v, source %q: %+v", drawn, again, source, d)
		}
		if d.Kind == Sequence {
			for _, line := range strings.Split(drawn, "\n") {
				if raw := strings.TrimSpace(line); !strings.HasPrefix(raw, "%%") && splitsStatements(raw) {
					t.Fatalf("renderer source %q keeps a separator in %q", drawn, line)
				}
			}
		}
		if again := RendererSource(drawn); again != drawn {
			t.Fatalf("rewritten twice: %q then %q", drawn, again)
		}
	})
}

// The renderer gets one sequence statement per line, as Mermaid reads the
// ";" (PLAN #13 item 3). Other lines and other diagrams stay byte for byte.
func TestRendererSourceSplitsSequenceStatements(t *testing.T) {
	for _, tc := range []struct{ source, want string }{
		{"sequenceDiagram\nA->>B: x;B->>A: y", "sequenceDiagram\nA->>B: x\nB->>A: y"},
		{"sequenceDiagram\nA->>B: m\nNote over A: a;B->>A: yes", "sequenceDiagram\nA->>B: m\nNote over A: a\nB->>A: yes"},
		{"sequenceDiagram;A->>B: hi", "sequenceDiagram\nA->>B: hi"},
		{"%% top;\n\nsequenceDiagram ; A->>B: hi ;", "%% top;\n\nsequenceDiagram\nA->>B: hi"},
		{"sequenceDiagram\n  Note over A: a;B->>A: yes\n  end;", "sequenceDiagram\n  Note over A: a\n  B->>A: yes\n  end"},
		{"sequenceDiagram\n;\nA->>B: hi;;", "sequenceDiagram\n\nA->>B: hi"},
		{"sequenceDiagram\nA->>B: hi; %% c; B->>A: in the comment", "sequenceDiagram\nA->>B: hi"},
		{"sequenceDiagram\nA->>B: x;B->>A: y # c;z", "sequenceDiagram\nA->>B: x\nB->>A: y # c;z"},
		// No separator: the same string.
		{"sequenceDiagram\nA->>B: hi # c;B->>A: next\n%% c;\n", "sequenceDiagram\nA->>B: hi # c;B->>A: next\n%% c;\n"},
		{"sequenceDiagram\n    A->>B: hi  \n", "sequenceDiagram\n    A->>B: hi  \n"},
		{"flowchart LR\nA-->B;\nB-->C; C-->D", "flowchart LR\nA-->B;\nB-->C; C-->D"},
		{"graph TD;A-->B", "graph TD;A-->B"},
		{"", ""},
	} {
		if got := RendererSource(tc.source); got != tc.want {
			t.Errorf("RendererSource(%q) = %q, want %q", tc.source, got, tc.want)
		}
	}
}

// Admission is one pass over the statements, also for deep nesting: a
// large nested sequence is checked in time linear in its size.
func BenchmarkCheckNestedSequence(b *testing.B) {
	var src strings.Builder
	src.WriteString("sequenceDiagram\nparticipant A\nparticipant B\n")
	for range 2000 {
		src.WriteString("loop x\nA->>B: m\n")
	}
	for range 20000 {
		src.WriteString("A->>B: m\n")
	}
	for range 2000 {
		src.WriteString("end\n")
	}
	source := src.String()
	b.SetBytes(int64(len(source)))
	for b.Loop() {
		if d := Check(source); !d.Admitted() {
			b.Fatal(d.Reason)
		}
	}
}

func TestTopDownSourceChangesOnlyTheHeader(t *testing.T) {
	source := "\n %% diagram LR\n;\n  graph   LR; \nA[LR] -->|RL| B\n"
	want := "\n %% diagram LR\n;\n  graph   TD; \nA[LR] -->|RL| B\n"
	if got, ok := TopDownSource(source); !ok || got != want {
		t.Fatalf("fitting source = %q, want %q", got, want)
	}
	for _, header := range []string{"flowchart RL", "flowchart TD", "flowchart TB", "sequenceDiagram", "%% graph LR", ""} {
		if _, ok := TopDownSource(header + "\nA[LR] --> B"); ok {
			t.Errorf("%q must not be fitted", header)
		}
	}
}
