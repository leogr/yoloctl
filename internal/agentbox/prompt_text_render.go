package agentbox

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/leogr/yoloctl/assets"
	"github.com/leogr/yoloctl/internal/boxrole"
)

func readEmbeddedPrompt(name string) ([]byte, error) {
	return assets.BoxTeamSkill.ReadFile(path.Join("instructions-v1", name))
}

// The order is part of the installed format. Hooks and custom selections
// have no bearing on the version the controller offers.
type promptInputs struct {
	mode  string
	files [][]byte
}

func promptSources(mode string) []string {
	names := []string{mode + "-mode.md"}
	for _, role := range boxrole.Builtins() {
		names = append(names, "roles/"+role+".md")
	}
	return names
}

func readPromptInputs(mode string, readFile func(string) ([]byte, error)) (promptInputs, error) {
	inputs := promptInputs{mode: mode}
	if mode != ModeSolo && mode != ModeTeam {
		return inputs, errors.New("invalid prompt mode")
	}
	for _, name := range promptSources(mode) {
		body, err := readFile(name)
		if err != nil {
			return promptInputs{}, err
		}
		inputs.files = append(inputs.files, body)
	}
	return inputs, nil
}

func (in promptInputs) version() string {
	sum := sha256.Sum256(bytes.Join(in.files, []byte{0}))
	return fmt.Sprintf("%x", sum[:6])
}

var offeredPromptVersions = func() map[string]string {
	versions := map[string]string{}
	for _, mode := range []string{ModeSolo, ModeTeam} {
		if inputs, err := readPromptInputs(mode, readEmbeddedPrompt); err == nil {
			versions[mode] = inputs.version()
		}
	}
	return versions
}()

func PromptTextVersion(mode string) string { return offeredPromptVersions[mode] }

func renderPrompt(in promptInputs, c *Config) ([]byte, error) {
	if err := checkRoleName(c); err != nil {
		return nil, err
	}
	template := string(in.files[0])
	role := c.Role
	var text string
	switch {
	case role == "":
		var ok bool
		template, _, ok = strings.Cut(template, "\n## Your role: {role}\n")
		if !ok {
			return nil, errors.New("missing role section in the startup text")
		}
	case path.IsAbs(role):
		if c.RoleText == nil {
			return nil, errors.New("custom role has no selected text")
		}
		role = roleCodeSpan(role)
		text = *c.RoleText
	default:
		text = string(in.files[1+slices.Index(boxrole.Builtins(), role)])
	}
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return nil, errors.New("role must be UTF-8 Markdown without NUL bytes")
	}
	// NewReplacer never scans the inserted text or the custom path.
	return []byte(strings.NewReplacer("{sha12}", in.version(), "{role}", role, "{role_text}", strings.TrimSuffix(text, "\n")).Replace(template)), nil
}

// A delimiter longer than any run of backticks preserves a literal role path.
func roleCodeSpan(value string) string {
	fence := "`"
	for strings.Contains(value, fence) {
		fence += "`"
	}
	if len(fence) != 1 {
		value = " " + value + " "
	}
	return fence + value + fence
}
