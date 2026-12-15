package main

import (
	"fmt"
	"io"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// boxStateTeamTextField is the TEAM TEXT column of box list.
func boxStateTeamTextField(b boxstate.Box) string {
	return b.TeamText.Value()
}

// writeTeamTextLine writes show's `Team text:` line, padded to the view's
// value column, and for damaged and unavailable the explanation on the next
// line at that column.
func writeTeamTextLine(w io.Writer, t boxstate.TeamText, column int) {
	_, _ = fmt.Fprintf(w, "%-*s%s\n", column, "Team text:", t.Value())
	if t.Reason != "" {
		_, _ = fmt.Fprintf(w, "%*s%s\n", column, "", t.Reason)
	}
}

// teamTextJSON is the team_text object of box show --json; nil without a
// resolved box.
func teamTextJSON(resolved *boxstate.Box) *boxstate.TeamText {
	if resolved == nil {
		return nil
	}
	t := resolved.TeamText
	return &t
}

// observeShowTeamText runs full box show's checks of the team text on the
// container it inspected: the private copy, with or without a usable version
// label, then, for an installed version, the Codex projection. List never
// runs them.
func observeShowTeamText(resolved *boxstate.Box, d *container.Details) {
	if resolved == nil || resolved.Config == nil || d == nil {
		return
	}
	damage := observeTeamTextFn(resolved.Config, d)
	var unavailable error
	if damage == nil && resolved.TeamText.Installed != "" {
		unavailable = observeCodexTeamFn(resolved.Config, d)
	}
	resolved.ObserveTeamText(damage, unavailable)
}

// observeTeamTextFn and observeCodexTeamFn read the box's private files,
// which only a native worker can; tests replace them.
var (
	observeTeamTextFn = func(cfg *agentbox.Config, d *container.Details) error {
		if !spaceenv.Native() {
			return nil
		}
		return agentbox.ObserveTeamText(cfg, d)
	}
	observeCodexTeamFn = func(cfg *agentbox.Config, d *container.Details) error {
		if !spaceenv.Native() {
			return nil
		}
		return agentbox.ObserveCodexTeam(cfg, d)
	}
)
