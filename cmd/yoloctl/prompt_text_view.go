package main

import (
	"fmt"
	"io"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// boxStatePromptTextField is the PROMPT column of box list.
func boxStatePromptTextField(b boxstate.Box) string {
	return b.PromptText.Value()
}

// writePromptTextLine writes show's `Prompt:` line, padded to the view's
// value column, and for damaged and unavailable the explanation on the next
// line at that column.
func writePromptTextLine(w io.Writer, t boxstate.PromptText, column int) {
	_, _ = fmt.Fprintf(w, "%-*s%s\n", column, "Prompt:", t.Value())
	if t.Reason != "" {
		_, _ = fmt.Fprintf(w, "%*s%s\n", column, "", t.Reason)
	}
}

// promptTextJSON is the prompt_text object of box show --json; nil without a
// resolved box.
func promptTextJSON(resolved *boxstate.Box) *boxstate.PromptText {
	if resolved == nil {
		return nil
	}
	t := resolved.PromptText
	return &t
}

// observeShowPromptText runs full box show's checks of the prompt text on the
// container it inspected: the private copy, with or without a usable version
// label, then, for an installed version, the Codex projection. List never
// runs them.
func observeShowPromptText(resolved *boxstate.Box, d *container.Details) {
	if resolved == nil || resolved.Config == nil || d == nil {
		return
	}
	damage := observePromptTextFn(resolved.Config, d)
	var unavailable error
	if damage == nil && resolved.PromptText.Installed != "" {
		unavailable = observeCodexTeamFn(resolved.Config, d)
	}
	resolved.ObservePromptText(damage, unavailable)
}

// observePromptTextFn and observeCodexTeamFn read the box's private files,
// which only a native worker can; tests replace them.
var (
	observePromptTextFn = func(cfg *agentbox.Config, d *container.Details) error {
		if !spaceenv.Native() {
			return nil
		}
		return agentbox.ObservePromptText(cfg, d)
	}
	observeCodexTeamFn = func(cfg *agentbox.Config, d *container.Details) error {
		if !spaceenv.Native() {
			return nil
		}
		return agentbox.ObserveCodexTeam(cfg, d)
	}
)
