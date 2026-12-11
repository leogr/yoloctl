package agentprofile

import (
	"fmt"
	"strings"

	"github.com/leogr/yoloctl/internal/agentfailure"
	"golang.org/x/mod/semver"
)

// StopFailureSource names the typed final-turn hook that reports a prompt ID.
const StopFailureSource = "claude_stop_failure"

// CodexFailedTurnSource names a verified final result for a tracked turn.
const CodexFailedTurnSource = "codex_failed_turn"

// OpenCodeRootFailureSource names a completed failure on the foreground root.
const OpenCodeRootFailureSource = "opencode_root_failure"

// PiHolderFailureSource names a settled foreground error from the Pi holder.
const PiHolderFailureSource = "pi_holder_failure"

// ErrorObservation maps a reporter's symbolic results to shared categories.
// The reporter parses its own protocol. A profile only supplies data.
type ErrorObservation struct {
	Source string                 `yaml:"source"`
	Codes  map[string]FailureRule `yaml:"codes"`
}

// FailureRule classifies an error code when its semantics are known.
type FailureRule struct {
	Category   agentfailure.Category `yaml:"category"`
	MinVersion string                `yaml:"min_version,omitempty"`
}

func (e *ErrorObservation) validate() error {
	switch e.Source {
	case StopFailureSource, CodexFailedTurnSource, OpenCodeRootFailureSource, PiHolderFailureSource:
	default:
		return fmt.Errorf("expected a supported source and at least one code")
	}
	if len(e.Codes) == 0 {
		return fmt.Errorf("expected a supported source and at least one code")
	}
	for code, rule := range e.Codes {
		if !agentfailure.ValidCode(code) {
			return fmt.Errorf("invalid error code %q", code)
		}
		if _, ok := rule.Category.Labels(); !ok {
			return fmt.Errorf("code %q has unknown category %q", code, rule.Category)
		}
		if rule.MinVersion != "" && !semver.IsValid(asSemver(rule.MinVersion)) {
			return fmt.Errorf("code %q has invalid min_version %q", code, rule.MinVersion)
		}
	}
	return nil
}

// Category returns the known meaning of a symbolic code from this source.
func (e *ErrorObservation) Category(source, code, version string) agentfailure.Category {
	if e == nil || source != e.Source {
		return ""
	}
	rule := e.Codes[code]
	if rule.MinVersion != "" {
		version = asSemver(version)
		if !semver.IsValid(version) || semver.Compare(version, asSemver(rule.MinVersion)) < 0 {
			return ""
		}
	}
	return rule.Category
}

func asSemver(version string) string { return "v" + strings.TrimPrefix(version, "v") }
