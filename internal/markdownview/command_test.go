package markdownview

import (
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

func fence(body string) string { return "```yoloctl\n" + body + "\n```\n" }

func TestCommandFencesReadsOnePaletteLine(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string
	}{
		{fence("box exec review -- git status --short"), []string{"box", "exec", "review", "--", "git", "status", "--short"}},
		{fence("yoloctl box exec review -- git status --short"), []string{"box", "exec", "review", "--", "git", "status", "--short"}},
		{fence("box exec review -- yoloctl version"), []string{"box", "exec", "review", "--", "yoloctl", "version"}},
		{fence("  follow   --space dev  --  progress.md  "), []string{"follow", "--space", "dev", "--", "progress.md"}},
		{fence("\n\nspace list\n"), []string{"space", "list"}},
		{"Intro\n\n" + fence("chat channel delete --space dev #release --yes"), []string{"chat", "channel", "delete", "--space", "dev", "#release", "--yes"}},
		{"```yoloctl\r\nbox list\r\n```\r\n", []string{"box", "list"}},
	} {
		got := CommandFences(c.text)
		if len(got) != 1 || !slices.Equal(got[0].Argv, c.want) {
			t.Fatalf("%q: %+v", c.text, got)
		}
	}
}

func TestCommandFencesLeaveOtherFencesAsCode(t *testing.T) {
	for name, text := range map[string]string{
		"prefix only":     fence("yoloctl"),
		"empty":           "```yoloctl\n```\n",
		"two lines":       fence("box list\nspace list"),
		"unclosed":        "```yoloctl\nbox list\n",
		"other info":      "```sh\nbox list\n```\n",
		"info with words": "```yoloctl run\nbox list\n```\n",
		"in a list":       "- step\n\n  ```yoloctl\n  box list\n  ```\n",
		"in a quote":      "> ```yoloctl\n> box list\n> ```\n",
		"double quote":    fence(`box exec review -- sh -c "a b"`),
		"single quote":    fence(`follow 'release notes.md'`),
		"backtick":        fence("box exec review -- echo `id`"),
		"backslash":       fence(`follow release\ notes.md`),
		"dollar":          fence("box exec review -- echo $HOME"),
		"pipe":            fence("box list | head"),
		"semicolon":       fence("box list; space list"),
		"and":             fence("box list && space list"),
		"redirect out":    fence("box list > out"),
		"redirect in":     fence("box exec review < in"),
	} {
		if got := CommandFences(text); len(got) != 0 {
			t.Fatalf("%s: %+v", name, got)
		}
	}
}

// Characters a person cannot see, or that the drawing would drop or move,
// keep the fence as code, in the command and after its --.
func TestCommandFencesRefuseInvisibleCharacters(t *testing.T) {
	for name, r := range map[string]string{
		"tab":                 "\t",
		"NUL":                 "\x00",
		"escape":              "\x1b",
		"DEL":                 "\x7f",
		"C1 CSI":              "\u009b",
		"lone CR":             "\r",
		"zero-width space":    "\u200b",
		"zero-width joiner":   "\u200d",
		"word joiner":         "\u2060",
		"BOM":                 "\ufeff",
		"soft hyphen":         "\u00ad",
		"LRM":                 "\u200e",
		"RLM":                 "\u200f",
		"RLO override":        "\u202e",
		"LRE embedding":       "\u202a",
		"RLI isolate":         "\u2067",
		"PDI":                 "\u2069",
		"variation selector":  "\ufe0f",
		"ideographic VS":      "\U000e0100",
		"Mongolian FVS":       "\u180b",
		"CGJ":                 "\u034f",
		"no-break space":      "\u00a0",
		"en space":            "\u2002",
		"ideographic space":   "\u3000",
		"line separator":      "\u2028",
		"paragraph separator": "\u2029",
		"narrow nbsp":         "\u202f",
	} {
		for _, line := range []string{"box" + r + " list", "box exec review -- git status" + r + "x"} {
			if got := CommandFences(fence(line)); len(got) != 0 {
				t.Fatalf("%s in %q: %+v", name, line, got)
			}
		}
	}
}

// Each fence is decided on its own original bytes: a control character in
// one fence keeps that fence code, not another fence or the prose around it,
// and a control character in a fence's marker keeps it code too.
func TestCommandFencesDecideEachFenceOnItsBytes(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string // the command lines returned
	}{
		{"note\x1b[2J\n\n" + fence("box list"), []string{"box list"}},
		{fence("box\x07 list") + "\n" + fence("space list"), []string{"space list"}},
		{"```yoloctl\x00\nbox list\n```\n\n" + fence("space list"), []string{"space list"}},
		{"\x01```yoloctl\nbox list\n```\n", nil},
		{fence("box list") + "\n```choices\nGo on?\n- yes\n```\n", []string{"box list"}},
		{"bad \xff utf-8\n\n" + fence("box list"), nil},
		{"\tindented note\n\n" + fence("box list"), []string{"box list"}},
	} {
		var got []string
		for _, f := range CommandFences(c.text) {
			got = append(got, f.Line)
		}
		if !slices.Equal(got, c.want) {
			t.Fatalf("%q: %q", c.text, got)
		}
	}
}

// A card is attached only to the fence whose cleaned line is the one decided
// on the original text: a refused fence beside a valid one keeps its code
// card, also when the cleaned text is parsed with the original as source.
func TestCommandCardsFollowTheOriginalBytes(t *testing.T) {
	raw := fence("box\x07 list") + "\n" + fence("space list")
	cards := 0
	commands := func(f CommandFence) (CommandCard, bool) {
		return CommandCard{Line: "pinned " + f.Line}, true
	}
	for _, dl := range Parse(Plain(raw), ParseOptions{Commands: commands, CommandSource: raw, Links: admitAll}).Lines {
		if dl.Fence == FenceOpen && strings.HasPrefix(dl.Block, "pinned ") {
			cards++
			if dl.Block != "pinned space list" {
				t.Fatalf("a card on the refused fence: %q", dl.Block)
			}
		}
	}
	if cards != 1 {
		t.Fatalf("%d cards", cards)
	}
}

// Backticks split by a control character make a fence only once cleaned:
// the cleaned text then has one more ```yoloctl fence than the original,
// and the card decided for the original's first fence must not land on it.
func TestCommandCardsNeverMoveToAnotherFence(t *testing.T) {
	raw := "``\x01`yoloctl\nbox destroy review\n``\x01`\n\n" + fence("space list")
	commands := func(f CommandFence) (CommandCard, bool) { return CommandCard{Line: "pinned " + f.Line}, true }
	lines := Parse(Plain(raw), ParseOptions{Commands: commands, CommandSource: raw}).Lines
	for i, dl := range lines {
		// A card replaces its fence's Copy text: the fence's own drawn line
		// tells which fence holds it.
		if dl.Fence == FenceOpen && strings.HasPrefix(dl.Block, "pinned ") && lines[i+1].Text != "space list" {
			t.Fatalf("the card for space list moved to the fence of %q", lines[i+1].Text)
		}
	}
}

// Only characters a terminal draws are accepted, at every code point: a
// printable letter, mark, number, punctuation or symbol that is not drawn as
// nothing (default-ignorable, a variation selector, the braille blank).
func TestCommandArgvAcceptsOnlyDrawnCharacters(t *testing.T) {
	accepted := 0
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if r >= 0xd800 && r <= 0xdfff {
			continue // not a character UTF-8 can hold
		}
		_, ok := CommandArgv("box exec review -- git" + string(r) + "status")
		want := r != ' ' && unicode.IsPrint(r) && !unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) &&
			!unicode.Is(unicode.Variation_Selector, r) && r != 0x2800 && r != 0x034f && !strings.ContainsRune("\"'`\\$|;&<>", r)
		if r == ' ' {
			want = true // the separator
		}
		if ok != want {
			t.Fatalf("U+%04X: accepted %v, want %v", r, ok, want)
		}
		if ok {
			accepted++
		}
	}
	for _, r := range []rune{0x3164, 0x115f, 0xffa0, 0x2800, 0x0378, 0xe000, 0x200b, 0x00a0} {
		if _, ok := CommandArgv("git" + string(r) + "status"); ok {
			t.Fatalf("U+%04X accepted", r)
		}
	}
	for _, s := range []string{"note-\u00e9.md", "\u4e2d\u6587.md", "e\u0301.md", "#release"} {
		if _, ok := CommandArgv("follow -- " + s); !ok {
			t.Fatalf("%q refused", s)
		}
	}
	t.Logf("%d code points accepted", accepted)
}

// At is where the fence's opener starts in the cleaned text.
func TestCommandFencePositions(t *testing.T) {
	text := "a\x01b\n\n" + fence("box list") + "\n" + fence(`follow "a b"`) + "\n" + fence("space list")
	got := CommandFences(text)
	clean := Plain(text)
	if len(got) != 2 || !strings.HasPrefix(clean[got[0].At:], "```yoloctl\nbox list") || !strings.HasPrefix(clean[got[1].At:], "```yoloctl\nspace list") {
		t.Fatalf("%+v in %q", got, clean)
	}
}

// Two fences side by side, only the second valid in the original bytes: the
// first stays code and the second keeps its own card, whether their commands
// differ or are the same.
func TestCommandCardsStayOnTheirOwnFence(t *testing.T) {
	commands := func(f CommandFence) (CommandCard, bool) { return CommandCard{Line: "pinned " + f.Line}, true }
	for _, first := range []string{"box list", "space list"} {
		raw := "```yoloctl\x07\n" + first + "\n```\n" + fence("space list")
		lines := Parse(Plain(raw), ParseOptions{Commands: commands, CommandSource: raw}).Lines
		var cards []int
		for i, dl := range lines {
			if dl.Fence == FenceOpen && strings.HasPrefix(dl.Block, "pinned ") {
				cards = append(cards, i)
			}
		}
		if len(cards) != 1 || lines[cards[0]+1].Text != "space list" || cards[0] == 0 {
			t.Fatalf("first %q: cards at %v", first, cards)
		}
	}
}

// The palette and the fence give the same argv for the same text.
func TestCommandArgvIsThePalettesSplit(t *testing.T) {
	for _, line := range []string{
		"box exec review -- git status --short",
		"box   attach  mybox",
		"follow --space dev --format markdown -- progress.md",
	} {
		argv, ok := CommandArgv(line)
		if !ok || !slices.Equal(argv, strings.Fields(line)) {
			t.Fatalf("%q: %v %v", line, argv, ok)
		}
	}
}

func pinned(f CommandFence) (CommandCard, bool) {
	line := strings.Join(f.Argv, " ")
	if !strings.Contains(line, "--space") {
		line = strings.Replace(line, " -- ", " --space dev -- ", 1)
	}
	return CommandCard{Line: line, Label: "▤ Show", Chip: Action{Kind: IntentLocalFile, Value: "progress.md"}}, true
}

// A command card copies and shows the command as it would be typed, and
// adds its chip under the card; nothing it adds is message text.
func TestCommandCardRows(t *testing.T) {
	text := "Step\n\n" + fence("yoloctl follow -- progress.md") + "\nafter\n"
	doc := Parse(text, ParseOptions{MapSource: true, Commands: pinned, Links: admitAll})
	if len(doc.Sources) != len(doc.Lines) {
		t.Fatalf("%d sources for %d lines", len(doc.Sources), len(doc.Lines))
	}
	var opener *DisplayLine
	var shown, chip bool
	for i := range doc.Lines {
		dl := &doc.Lines[i]
		switch {
		case dl.Fence == FenceOpen:
			opener = dl
		case dl.Text == CommandArrow+"follow --space dev -- progress.md":
			shown = dl.Decor
		case dl.Text == "▤ Show":
			chip = dl.Decor && dl.Pieces[0].Act == Action{Kind: IntentLocalFile, Value: "progress.md"}
		}
	}
	if opener == nil || opener.Block != "follow --space dev -- progress.md" || !shown || !chip {
		t.Fatalf("opener %+v shown %v chip %v", opener, shown, chip)
	}
	// Already typed in full: no second line.
	doc = Parse(fence("follow --space dev -- progress.md"), ParseOptions{Commands: pinned})
	for _, dl := range doc.Lines {
		if strings.HasPrefix(dl.Text, CommandArrow) {
			t.Fatal("repeated the command the card shows")
		}
	}
	// The source view and a fence that is not a command add nothing.
	for _, c := range []struct {
		text   string
		source bool
	}{{fence("follow -- progress.md"), true}, {fence(`follow "a b"`), false}} {
		plain := Parse(c.text, ParseOptions{Source: c.source})
		cards := Parse(c.text, ParseOptions{Source: c.source, Commands: pinned})
		if len(plain.Lines) != len(cards.Lines) {
			t.Fatalf("%q source %v: %d lines, %d with cards", c.text, c.source, len(plain.Lines), len(cards.Lines))
		}
	}
}

// The command as typed is never cut: at every width from 20 to 120 its rows
// hold all of it, and the chip keeps its action on every width.
func TestCommandCardIsNeverCut(t *testing.T) {
	long := "box exec review-environment-for-release --space development-space -- git log --oneline --decorate --graph --all-branches-of-the-repository"
	commands := func(CommandFence) (CommandCard, bool) {
		return CommandCard{Line: long, Label: "▤ Show progress.md", Chip: Action{Kind: IntentLocalFile, Value: "progress.md"}}, true
	}
	doc := Parse(fence("box exec review -- ls"), ParseOptions{Commands: commands, Links: admitAll})
	for width := 20; width <= 120; width++ {
		var shown, chip strings.Builder
		var acted bool
		for _, row := range Layout(doc, width, LayoutOptions{Method: ansi.GraphemeWidth}).Rows {
			dl := doc.Lines[row.Line]
			if !dl.Command {
				continue
			}
			var text strings.Builder
			for _, run := range row.Runs {
				text.WriteString(run.Text)
			}
			// A wrap point's space ends its row, as in prose; painting drops it.
			if drawn := ansi.StringWidth(strings.TrimRight(text.String(), " ")); drawn > width {
				t.Fatalf("width %d: a row of %d cells", width, drawn)
			}
			for _, run := range row.Runs {
				if strings.HasPrefix(dl.Text, CommandArrow) {
					shown.WriteString(run.Text)
				} else {
					chip.WriteString(run.Text)
					acted = acted || run.Act.Kind == IntentLocalFile
				}
			}
		}
		squeeze := func(s string) string { return strings.Join(strings.Fields(s), "") }
		if squeeze(shown.String()) != squeeze(CommandArrow+long) || !acted || squeeze(chip.String()) != squeeze("▤ Show progress.md") {
			t.Fatalf("width %d: %q / %q (chip action %v)", width, shown.String(), chip.String(), acted)
		}
	}
}

func admitAll(d string) Action { return Action{Kind: IntentLocalFile, Value: d} }

// A Show chip is a link to its file: inert until the view's policy admits
// it, and gone without a policy or when the policy denies it.
func TestShowChipFollowsTheLinkPolicy(t *testing.T) {
	chip := func(links LinkPolicy) (Action, bool) {
		for _, dl := range Parse(fence("follow -- progress.md"), ParseOptions{Commands: pinned, Links: links}).Lines {
			if dl.Command && dl.Text == "▤ Show" {
				return dl.Pieces[0].Act, true
			}
		}
		return Action{}, false
	}
	if a, ok := chip(admitAll); !ok || a.Kind != IntentLocalFile || a.Value != "progress.md" {
		t.Fatalf("admitted: %+v %v", a, ok)
	}
	if a, ok := chip(func(d string) Action { return Action{Value: d} }); !ok || a.Kind != IntentNone || a.Value != "progress.md" {
		t.Fatalf("not admitted yet: %+v %v", a, ok)
	}
	for name, links := range map[string]LinkPolicy{
		"no policy": nil,
		"denied":    func(string) Action { return Action{} },
		"a URL":     func(d string) Action { return Action{Kind: IntentURL, Value: d} },
		"another":   func(string) Action { return Action{Kind: IntentLocalFile, Value: "other.md"} },
	} {
		if a, ok := chip(links); ok {
			t.Fatalf("%s: %+v", name, a)
		}
	}
}

func TestPlaceDetailNeverCoversItsTrigger(t *testing.T) {
	for _, c := range []struct {
		rows, n      int
		trigger      []int
		start, count int
	}{
		{10, 3, nil, 7, 3},
		{10, 3, []int{8}, 0, 3},
		{10, 3, []int{1, 8}, 5, 3},
		{10, 8, []int{3}, 4, 6},
		{10, 8, []int{6}, 0, 6},
		{4, 9, nil, 0, 4},
	} {
		start, count := PlaceDetail(c.rows, c.n, c.trigger)
		if start != c.start || count != c.count {
			t.Fatalf("%+v: %d %d", c, start, count)
		}
		for _, tr := range c.trigger {
			if tr >= start && tr < start+count {
				t.Fatalf("%+v covers %d", c, tr)
			}
		}
	}
}

// A lone carriage return ends a line in the original as cleaning reads it: a
// command line split by one is two lines (code), and a fence after one is
// found where the cleaned text has it.
func TestCommandFencesReadALoneCarriageReturnAsCleaningDoes(t *testing.T) {
	if got := CommandFences("```yoloctl\nbox\rlist\n```\n"); len(got) != 0 {
		t.Fatalf("a split line: %+v", got)
	}
	// The list exists only once the CR ends the line: the fence is nested
	// there, so it is code, not a top-level command.
	if got := CommandFences("x\r- item\n\n  ```yoloctl\n  box list\n  ```\n"); len(got) != 0 {
		t.Fatalf("a fence in a list the cleaned text has: %+v", got)
	}
	raw := "- item\r```yoloctl\nbox list\n```\n"
	got := CommandFences(raw)
	clean := Plain(raw)
	for _, f := range got {
		if !strings.HasPrefix(clean[f.At:], "```yoloctl") {
			t.Fatalf("%+v at %q", f, clean[f.At:])
		}
	}
	commands := func(f CommandFence) (CommandCard, bool) { return CommandCard{Line: "pinned " + f.Line}, true }
	plain := Parse(clean, ParseOptions{})
	for i, dl := range Parse(clean, ParseOptions{Commands: commands, CommandSource: raw}).Lines {
		if dl.Fence == FenceOpen && strings.HasPrefix(dl.Block, "pinned ") && plain.Lines[i].Nested != dl.Nested {
			t.Fatal("a card on a fence the original reads differently")
		}
	}
}

// A fence after a table keeps its card with or without a source map.
func TestCommandCardAfterATable(t *testing.T) {
	text := "| a | b |\n| --- | --- |\n| 1 | 2 |\n\n" + fence("box list")
	commands := func(f CommandFence) (CommandCard, bool) { return CommandCard{Line: "pinned " + f.Line}, true }
	for _, mapped := range []bool{false, true} {
		found := false
		for _, dl := range Parse(text, ParseOptions{MapSource: mapped, Commands: commands}).Lines {
			found = found || dl.Fence == FenceOpen && dl.Block == "pinned box list"
		}
		if !found {
			t.Fatalf("mapped %v: no card after the table", mapped)
		}
	}
}

// CommandFences is commandFences without a display transform.
func CommandFences(raw string) []CommandFence { return commandFences(raw, nil) }
