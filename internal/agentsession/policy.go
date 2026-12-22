package agentsession

import (
	"fmt"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
)

// Policy is a box's effective conversation policy.
type Policy string

const (
	// PolicyUnsupported: the profile declares no session block.
	PolicyUnsupported Policy = "unsupported"
	PolicyKeep        Policy = agentbox.AgentSessionKeep
	PolicyNew         Policy = agentbox.AgentSessionNew
	PolicyUnmanaged   Policy = agentbox.AgentSessionUnmanaged
)

// Effective is a box's policy with how it was derived.
type Effective struct {
	Policy Policy
	// Declared is false when the manifest leaves the policy unset.
	Declared bool
}

// Tracked reports whether yoloctl assigns, records and resumes conversations.
func (e Effective) Tracked() bool { return e.Policy == PolicyKeep || e.Policy == PolicyNew }

// Describe is the policy as box show prints it.
func (e Effective) Describe() string {
	switch {
	case e.Policy == PolicyUnsupported:
		return "unsupported"
	case !e.Declared:
		return string(e.Policy) + " (default)"
	}
	return string(e.Policy)
}

// EffectivePolicy resolves the saved setting independently of personal arguments.
func EffectivePolicy(spec *agentprofile.SessionSpec, cfg *agentbox.Config) (Effective, error) {
	return ResolvePolicy(spec, cfg, "")
}

// ResolvePolicy checks only the selected mode. A supported override may
// launch an existing box even if its default cannot be used with this profile.
func ResolvePolicy(spec *agentprofile.SessionSpec, cfg *agentbox.Config, override string) (Effective, error) {
	value := cfg.SessionDefault()
	if override != "" {
		value = override
	}
	e := Effective{Policy: Policy(value), Declared: value != ""}
	if value == "" {
		e.Policy = PolicyKeep
	} else if err := agentbox.ValidateSessionDefault(value); err != nil {
		return Effective{}, err
	}
	if e.Policy == PolicyUnmanaged {
		return e, nil
	}
	if spec == nil {
		if override != "" {
			return Effective{}, fmt.Errorf("Agent %s does not support conversation tracking. Use --agent-session=unmanaged.", cfg.Agent) //nolint:staticcheck // approved sentence
		}
		e.Policy = PolicyUnsupported
		return e, nil
	}
	if e.Policy == PolicyKeep && !spec.Resumes() {
		return Effective{}, fmt.Errorf("Agent profile %s declares no resume command. Use --agent-session=new or --agent-session=unmanaged for this launch.", cfg.Agent) //nolint:staticcheck // approved sentence
	}
	return e, nil
}

// ReservedArg returns the first argument of args that the profile reserves
// for conversation identity, matching the exact flag or its --flag=value
// form, or "" when there is none.
func ReservedArg(spec *agentprofile.SessionSpec, args []string) string {
	if spec == nil {
		return ""
	}
	openCode := spec.IDFormat == agentprofile.SessionIDFormatOpenCode
	// Only session selectors took over a managed conversation
	// when grouped; other profile-reserved flags keep exact matching.
	var selectors []string
	for _, selector := range []string{"-s", "-c"} {
		if slices.Contains(spec.ReservedArgs, selector) {
			selectors = append(selectors, selector)
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		var short string
		if openCode {
			if a == "--" {
				break
			}
			// A prompt or model can be spelled like a reserved command
			// (for example --prompt run). Keep explicit managed policy usable.
			if (a == "--prompt" || a == "--model" || a == "-m" || a == "--m") &&
				i+1 < len(args) && !optionToken(args[i+1]) {
				i++
				continue
			}
			name, _, _ := strings.Cut(a, "=")
			short = OpenCodeShortSelector(name, selectors)
		}
		if short != "" {
			return short
		}
		for _, r := range spec.ReservedArgs {
			flag := strings.HasPrefix(r, "--") || openCode && strings.HasPrefix(r, "-")
			if a == r || flag && strings.HasPrefix(a, r+"=") {
				return r
			}
		}
	}
	return ""
}

// Argv builds the agent command line, before required_env, for a launch of
// kind with conversation id: command, default_args and the assign arguments
// for a new conversation, resume_argv and default_args for the recorded one,
// or command and default_args for a learn launch, which takes no id.
// Personal arguments follow the entire managed prefix verbatim.
func Argv(profile *agentprofile.Profile, kind, id string, extra []string) ([]string, error) {
	spec := profile.Session
	if spec == nil {
		return nil, fmt.Errorf("agent %s declares no conversation identity", profile.Name)
	}
	if kind == KindLearn {
		if id != "" {
			return nil, fmt.Errorf("a learn launch of agent %s takes no conversation id", profile.Name)
		}
		argv := append([]string{profile.Command}, profile.DefaultArgs...)
		return append(argv, extra...), nil
	}
	if !agentprofile.ValidSessionID(spec.IDFormat, id) {
		return nil, fmt.Errorf("invalid conversation id %q", id)
	}
	expand := func(args []string) []string {
		out := make([]string, 0, len(args))
		for _, a := range args {
			a = strings.ReplaceAll(a, "{{session_id}}", id)
			out = append(out, strings.ReplaceAll(a, "{{command}}", profile.Command))
		}
		return out
	}
	var argv []string
	switch kind {
	case KindAssign:
		if len(spec.AssignArgs) == 0 {
			return nil, fmt.Errorf("agent %s cannot start a conversation under a chosen id", profile.Name)
		}
		argv = append([]string{profile.Command}, profile.DefaultArgs...)
		argv = append(argv, expand(spec.AssignArgs)...)
	case KindResume:
		argv = append(expand(spec.ResumeArgv), profile.DefaultArgs...)
	default:
		return nil, fmt.Errorf("unknown launch kind %q", kind)
	}
	return append(argv, extra...), nil
}

func optionToken(arg string) bool { return len(arg) > 1 && arg[0] == '-' }

// Carried is what a resume of one conversation may carry from its last
// observation.
type Carried struct{ Effort, Model string }

// SavedSelection belongs to one generation and conversation. It survives
// silent resumes and is never a report about a subsequent launch.
type SavedSelection struct {
	ID         string `yaml:"id"`
	Generation uint64 `yaml:"generation"`
	Model      string `yaml:"model"`
	Effort     string `yaml:"effort,omitempty"`
}

func (r *Record) rememberSelection() bool {
	id := r.Target()
	o := r.Observed
	if o.CompleteSelection() && id != "" && o.Model.Session == id && o.Generation > 0 {
		if o.Effort.Kind != "" && o.Effort.Kind != effortList {
			changed := r.Selection != nil
			r.Selection = nil
			return changed
		}
		pair := SavedSelection{ID: id, Generation: o.Generation, Model: o.Model.Value, Effort: o.Effort.Value}
		if r.Selection == nil || *r.Selection != pair {
			r.Selection = &pair
			return true
		}
	}
	if r.Selection != nil && r.Selection.ID != id {
		r.Selection = nil
		return true
	}
	return false
}

func (r *Record) Carried(id string) Carried {
	if r == nil || id == "" || id != r.Target() {
		return Carried{}
	}
	if o := r.Observed; o.CompleteSelection() && id != "" && o.Model.Session == id {
		if o.Effort.Kind != "" && o.Effort.Kind != effortList {
			return Carried{}
		}
		return Carried{Model: o.Model.Value, Effort: o.Effort.Value}
	}
	if s := r.Selection; s != nil && s.ID == id {
		return Carried{Model: s.Model, Effort: s.Effort}
	}
	return Carried{}
}

// CarryArgs are the profile's resume_carry arguments for carried values:
// the effort only when the profile lists it, the model only when it is a
// plain model id (letters, digits, '.', '_', ':', '/', '@', '[', ']' and
// inner '-'), or for the label format a display label (also inner spaces,
// '(' and ')'), so no reported text can become another option. The model is
// one argument either way. Effort comes first. Nil when the profile carries
// nothing that applies.
func CarryArgs(profile *agentprofile.Profile, carried Carried) []string {
	if profile == nil || profile.Session == nil || profile.Session.ResumeCarry == nil {
		return nil
	}
	c := profile.Session.ResumeCarry
	if c.Model == nil || !carriedModel(c.Model.Format, carried.Model) {
		return nil
	}
	if e := c.Effort; e != nil && !slices.Contains(e.Values, carried.Effort) {
		return nil
	}
	var out []string
	expand := func(args []string, placeholder, value string) {
		for _, a := range args {
			out = append(out, strings.ReplaceAll(a, placeholder, value))
		}
	}
	if e := c.Effort; e != nil {
		expand(e.Args, "{{effort}}", carried.Effort)
	}
	expand(c.Model.Args, "{{model}}", carried.Model)
	return out
}

// carriedModel reports whether model may be carried in format.
func carriedModel(format, model string) bool {
	if format == agentprofile.CarryFormatLabel {
		return modelLabel(model)
	}
	return plainModelID(model)
}

func plainModelID(s string) bool { return modelChars(s, "._:/@[]-") }

// modelLabel is a plain model id that may also hold inner spaces and
// parentheses ("Gemini 3.8 Flash (High)"): never a leading '-' or space,
// a trailing space or two spaces in a row.
func modelLabel(s string) bool {
	return modelChars(s, "._:/@[]-() ") && !strings.HasSuffix(s, " ") && !strings.Contains(s, "  ")
}

// modelChars: 1 to 128 letters, digits or extra characters, never starting
// with '-' or a space.
func modelChars(s, extra string) bool {
	if s == "" || len(s) > 128 || s[0] == '-' || s[0] == ' ' {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune(extra, r):
		default:
			return false
		}
	}
	return true
}
