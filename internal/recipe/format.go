// Package recipe reads, checks and (in later slices) runs recipes: small
// programs over one box. A recipe takes key/value inputs (the caller's and the
// box's metadata), runs steps that read a fresh screen or run a command in the
// box, decides with `if`, repeats only a number of times written in the file,
// and returns key/value outputs. Screens are named per agent in screen sets.
//
// This file is the format: strict YAML (unknown fields are errors), decoded
// into plain types. Line numbers and the file order of screens come from a
// second pass over the YAML nodes (lines.go), so the strict decoder never meets
// a custom unmarshaler on a struct.
package recipe

import (
	"errors"
	"fmt"
	"strconv"

	"gopkg.in/yaml.v3"
)

// Recipe is one recipe file.
type Recipe struct {
	lookupScreen func(string) (Item, error)
	Version      int              `yaml:"version"`
	Description  string           `yaml:"description,omitempty"`
	Inputs       map[string]Input `yaml:"inputs,omitempty"`
	Outputs      []string         `yaml:"outputs,omitempty"`
	// Screens names the screen set for each agent: {claude: claude}.
	Screens map[string]string `yaml:"screens,omitempty"`
	// ExtraScreens are this recipe's own screens per agent, tested before the
	// set's.
	ExtraScreens map[string]map[string]Screen `yaml:"extra_screens,omitempty"`
	Guards       []Guard                      `yaml:"guards,omitempty"`
	Steps        []Step                       `yaml:"steps"`

	// Filled by Parse from the YAML nodes.
	lines      map[*Step]int
	extraOrder map[string][]string
}

// Input declares one caller input.
type Input struct {
	Required bool    `yaml:"required,omitempty"`
	Default  *string `yaml:"default,omitempty"`
}

// Guard is a test evaluated on every fresh frame (before keys, during waits,
// or both) with the stop it causes.
type Guard struct {
	If   Cond `yaml:"if"`
	Stop Stop `yaml:"stop"`
}

// Step is exactly one action; Then/Else belong to If.
type Step struct {
	Restart *Restart          `yaml:"restart,omitempty"`
	Wait    *Wait             `yaml:"wait,omitempty"`
	If      *Cond             `yaml:"if,omitempty"`
	Then    []Step            `yaml:"then,omitempty"`
	Else    []Step            `yaml:"else,omitempty"`
	Repeat  *Repeat           `yaml:"repeat,omitempty"`
	Key     *Key              `yaml:"key,omitempty"`
	Type    *TypeStep         `yaml:"type,omitempty"`
	Submit  *Submit           `yaml:"submit,omitempty"`
	Exec    *Exec             `yaml:"exec,omitempty"`
	Read    *Read             `yaml:"read,omitempty"`
	Set     map[string]string `yaml:"set,omitempty"`
	Stop    *Stop             `yaml:"stop,omitempty"`
}

// Cond is exactly one test. While is for guards only.
type Cond struct {
	Screen    string            `yaml:"screen,omitempty"`
	ScreenIn  []string          `yaml:"screen_in,omitempty"`
	Kind      string            `yaml:"kind,omitempty"`
	AnyKind   string            `yaml:"any_kind,omitempty"`
	PeerInput string            `yaml:"peer_input,omitempty"`
	Box       map[string]string `yaml:"box,omitempty"`
	Input     map[string]string `yaml:"input,omitempty"`
	Var       map[string]string `yaml:"var,omitempty"`
	Equal     Names             `yaml:"equal,omitempty"`
	Match     *MatchCond        `yaml:"match,omitempty"`
	While     string            `yaml:"while,omitempty"`
}

// MatchCond holds when a variable matches a pattern.
type MatchCond struct {
	Var     string `yaml:"var"`
	Pattern string `yaml:"pattern"`
}

// Wait waits for one of For (or for Gone to go); Within makes it a short look.
type Wait struct {
	For    Names  `yaml:"for,omitempty"`
	Within string `yaml:"within,omitempty"`
	Gone   string `yaml:"gone,omitempty"`
}

// Repeat runs Steps at most Max times, testing Until before each round.
type Repeat struct {
	Max   int    `yaml:"max"`
	Until *Cond  `yaml:"until,omitempty"`
	Steps []Step `yaml:"steps"`
	Else  []Step `yaml:"else,omitempty"`
}

// Key sends one key while one of the On screens shows.
type Key struct {
	Name string `yaml:"name"`
	On   Names  `yaml:"on"`
}

// TypeStep types Text or an input once on a free prompt.
type TypeStep struct {
	Text  string `yaml:"text,omitempty"`
	Input string `yaml:"input,omitempty"`
	On    Names  `yaml:"on"`
}

// Submit is Enter on the text this run typed and saw.
type Submit struct {
	NewSession string `yaml:"clear,omitempty"`
}

// Restart is the new-session recipe's replacement of one exact tracked box run.
type Restart struct {
	NewSession bool `yaml:"new_session"`
}

// Exec runs one command in the box; each element is one argument.
type Exec struct {
	Run []string `yaml:"run"`
}

// Read puts values from a screen, a new reply block or the last command's
// output into variables.
type Read struct {
	NewSessionID string           `yaml:"clear_id,omitempty"`
	NewSession   string           `yaml:"clear,omitempty"`
	On           Names            `yaml:"on,omitempty"`
	NewBlock     *NewBlock        `yaml:"new_block,omitempty"`
	From         string           `yaml:"from,omitempty"` // exec | exec_stderr
	Conversation string           `yaml:"conversation,omitempty"`
	Fields       map[string]Field `yaml:"fields"`
}

// NewBlock names a reply that a command appends to the conversation.
type NewBlock struct {
	AfterCommand  string   `yaml:"after_command"`
	Start         string   `yaml:"start"`
	End           string   `yaml:"end,omitempty"`
	ClippedPrefix []string `yaml:"clipped_prefix,omitempty"` // ordered body rows when the title has scrolled off
	Standalone    bool     `yaml:"standalone,omitempty"`     // a native result row with no command echo
}

// Field is one value: Pattern's first group, searched from the After line to
// the next empty line; or Count, the number of lines matching.
type Field struct {
	After   string `yaml:"after,omitempty"`
	Pattern string `yaml:"pattern,omitempty"`
	Count   string `yaml:"count,omitempty"`
}

// Stop ends the run.
type Stop struct {
	Outcome string `yaml:"outcome"`
	Reason  string `yaml:"reason,omitempty"`
	Remedy  string `yaml:"remedy,omitempty"`
}

// ScreenSet is one screen-set file.
type ScreenSet struct {
	Version     int               `yaml:"version"`
	Description string            `yaml:"description,omitempty"`
	Screens     map[string]Screen `yaml:"screens"`
	CursorHint  *CursorHint       `yaml:"cursor_hint,omitempty"`

	order []string
}

// Screen is a few conditions that must all hold, and its kind.
type Screen struct {
	Scope     *ScreenScope `yaml:"scope,omitempty"`
	Line      Names        `yaml:"line,omitempty"`
	NotLine   Names        `yaml:"not_line,omitempty"`
	CursorRow string       `yaml:"cursor_row,omitempty"`
	CursorCol *Column      `yaml:"cursor_col,omitempty"`
	// CursorPrefix matches the cells before the cursor. It stands in for an
	// exact column in a composer whose indent follows the terminal's width.
	CursorPrefix string `yaml:"cursor_prefix,omitempty"`
	// CursorBorder matches each line immediately beside a one-row composer.
	// It identifies that composer when a completion menu moves it vertically.
	CursorBorder string   `yaml:"cursor_border,omitempty"`
	After        *AfterOn `yaml:"after,omitempty"`
	Kind         string   `yaml:"kind,omitempty"`
	CloseKey     string   `yaml:"close_key,omitempty"`
	// Prompt marks a screen that shows the agent's input prompt: Enter there
	// is only `submit`, on the text this run typed and saw.
	Prompt bool `yaml:"prompt,omitempty"`
}

// ScreenScope limits a screen and its reads to the complete panel containing
// the cursor, between and including the two matching rows.
type ScreenScope struct {
	Start string `yaml:"start"`
	End   string `yaml:"end"`
}

// AfterOn holds when the lines after the Label line, up to the next empty
// line, are exactly one line and it matches Pattern.
type AfterOn struct {
	Label   string `yaml:"label"`
	Pattern string `yaml:"pattern"`
}

// Names is one name or pattern, or a list of them.
type Names []string

// UnmarshalYAML accepts a scalar or a sequence of scalars.
func (n *Names) UnmarshalYAML(v *yaml.Node) error {
	switch v.Kind {
	case yaml.ScalarNode:
		*n = Names{v.Value}
		return nil
	case yaml.SequenceNode:
		out := make(Names, 0, len(v.Content))
		for _, c := range v.Content {
			if c.Kind != yaml.ScalarNode {
				return fmt.Errorf("line %d: expected a text, got a %s", c.Line, kindName(c.Kind))
			}
			out = append(out, c.Value)
		}
		*n = out
		return nil
	}
	return fmt.Errorf("line %d: expected a text or a list of texts", v.Line)
}

// Column is an exact cursor column, or a minimum ({min: N}).
type Column struct {
	Exact int
	Min   int
	IsMin bool
}

// UnmarshalYAML accepts N or {min: N}.
func (c *Column) UnmarshalYAML(v *yaml.Node) error {
	switch v.Kind {
	case yaml.ScalarNode:
		n, err := strconv.Atoi(v.Value)
		if err != nil || n < 0 {
			return fmt.Errorf("line %d: cursor_col must be a column number or {min: N}", v.Line)
		}
		*c = Column{Exact: n}
		return nil
	case yaml.MappingNode:
		if len(v.Content) != 2 || v.Content[0].Value != "min" {
			return fmt.Errorf("line %d: cursor_col must be a column number or {min: N}", v.Line)
		}
		n, err := strconv.Atoi(v.Content[1].Value)
		if err != nil || n < 0 {
			return fmt.Errorf("line %d: cursor_col min must be a column number", v.Line)
		}
		*c = Column{Min: n, IsMin: true}
		return nil
	}
	return fmt.Errorf("line %d: cursor_col must be a column number or {min: N}", v.Line)
}

func kindName(k yaml.Kind) string {
	switch k {
	case yaml.MappingNode:
		return "mapping"
	case yaml.SequenceNode:
		return "list"
	case yaml.AliasNode:
		return "alias"
	}
	return "value"
}

// errEmpty is returned for a file with no YAML content.
var errEmpty = errors.New("the file is empty")
