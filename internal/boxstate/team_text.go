package boxstate

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
)

// TeamTextStatus is the JSON status of a box's team instructions (team text
// v1): which version its container installed, compared with the version this
// controller embeds.
type TeamTextStatus string

const (
	TeamTextCurrent      TeamTextStatus = "current"
	TeamTextOutdated     TeamTextStatus = "outdated"
	TeamTextLegacy       TeamTextStatus = "legacy"
	TeamTextDisabled     TeamTextStatus = "disabled"
	TeamTextUnavailable  TeamTextStatus = "unavailable"
	TeamTextDamaged      TeamTextStatus = "damaged"
	TeamTextNotInstalled TeamTextStatus = "not_installed"
	TeamTextUnknown      TeamTextStatus = "unknown"
	TeamTextInapplicable TeamTextStatus = "inapplicable"
)

// TeamText describes a box's team instructions. Installed is the version its
// container records (its yoloctl.team_text label), Current the version this
// controller embeds; both are sha12 values and empty when unknown. Reason
// explains only damaged and unavailable.
type TeamText struct {
	Installed string         `json:"installed,omitempty"`
	Current   string         `json:"current,omitempty"`
	Status    TeamTextStatus `json:"status"`
	Reason    string         `json:"reason,omitempty"`
}

// Value is the human value shown by box list and box show.
func (t TeamText) Value() string {
	switch t.Status {
	case TeamTextCurrent:
		return t.Installed
	case TeamTextOutdated:
		return t.Installed + " outdated"
	case TeamTextLegacy:
		return "legacy outdated"
	case TeamTextNotInstalled:
		return "not installed"
	case TeamTextDisabled, TeamTextDamaged, TeamTextUnavailable:
		if t.Installed == "" {
			return string(t.Status)
		}
		v := t.Installed
		if t.Current != "" && t.Installed != t.Current {
			v += " outdated"
		}
		return v + " " + string(t.Status)
	case TeamTextInapplicable:
		return "—"
	default:
		return "? unknown"
	}
}

// TeamTextApplies reports whether a declaration gets team text v1 at its
// container's creation: a built-in agent with the team skill.
func TeamTextApplies(cfg *agentbox.Config) bool {
	return cfg != nil && cfg.HasAgent() && !cfg.NoTeamSkill &&
		agentprofile.BuiltinTeamAdapter(agentprofile.AdapterOf(cfg.Agent)) != agentprofile.TeamNone
}

// classifyTeamText derives a box's team text from its declaration, runtime
// state and observed container labels alone: no read beyond the resolution's
// own listing. current is this controller's embedded version. A label that is
// not a version is unknown, never shown as one.
func classifyTeamText(b Box, current string) TeamText {
	installed := ""
	if b.Container != nil {
		installed = labelValue(b.Container.Labels, agentbox.LabelTeamText)
	}
	malformed := installed != "" && !validTeamTextVersion(installed)
	if b.Config == nil {
		// An orphaned or invalid box: only its container's own record speaks.
		if installed != "" && !malformed {
			return knownTeamText(installed, current, false)
		}
		if malformed || b.Declaration == DeclarationInvalid {
			return TeamText{Current: current, Status: TeamTextUnknown}
		}
		return TeamText{Status: TeamTextInapplicable}
	}
	if !TeamTextApplies(b.Config) {
		return TeamText{Status: TeamTextInapplicable}
	}
	switch b.Runtime {
	case RuntimeMissing:
		return TeamText{Current: current, Status: TeamTextNotInstalled}
	case RuntimeRunning, RuntimeStopped:
		if b.Container == nil {
			return TeamText{Current: current, Status: TeamTextUnknown}
		}
	default:
		return TeamText{Current: current, Status: TeamTextUnknown}
	}
	switch {
	case malformed:
		return TeamText{Current: current, Status: TeamTextUnknown}
	case installed == "" && b.Config.NoDefaultPrompt:
		return TeamText{Current: current, Status: TeamTextDisabled}
	case installed == "":
		return TeamText{Current: current, Status: TeamTextLegacy}
	}
	return knownTeamText(installed, current, b.Config.NoDefaultPrompt)
}

// validTeamTextVersion is the version syntax the team text installer stamps
// (agentbox's validTeamTextVersion): 12 lowercase hexadecimal characters.
func validTeamTextVersion(v string) bool {
	if len(v) != 12 || strings.ToLower(v) != v {
		return false
	}
	_, err := hex.DecodeString(v)
	return err == nil
}

func knownTeamText(installed, current string, disabled bool) TeamText {
	t := TeamText{Installed: installed, Current: current, Status: TeamTextCurrent}
	switch {
	case disabled:
		t.Status = TeamTextDisabled
	case installed != current:
		t.Status = TeamTextOutdated
	}
	return t
}

// ObserveTeamText adds what a full read of the box's container observed about
// its team text: confirmed damage of its private copy first, then the opt-out
// already shown, then an unavailable Codex projection. Damage counts on any
// listed container the team text applies to, with or without a usable
// version; another error proves nothing and changes nothing. A damaged copy
// of this VM's box programs replaces the box remedy with its space remedy.
// Unavailable needs an installed version. Only damaged and unavailable carry
// their sentence.
func (b *Box) ObserveTeamText(damage, unavailable error) {
	if !b.teamTextObservable() {
		return
	}
	t := &b.TeamText
	var private *agentbox.TeamTextDamage
	switch {
	case errors.As(damage, &private):
		t.Status, t.Reason = TeamTextDamaged, damage.Error()
		if err := b.ProgramSetDamage(); err != nil {
			t.Reason = err.Error()
		}
	case unavailable != nil && t.Installed != "" && t.Status != TeamTextDisabled:
		t.Status, t.Reason = TeamTextUnavailable, unavailable.Error()
	}
}

// teamTextObservable reports whether a full read of the box's listed
// container can add to its team text: a declaration it applies to, and a
// container this resolution listed.
func (b *Box) teamTextObservable() bool {
	return b.Config != nil && TeamTextApplies(b.Config) && b.Container != nil &&
		(b.Runtime == RuntimeRunning || b.Runtime == RuntimeStopped)
}

// UnmarshalJSON decodes a box view. A view from a controller built before
// team text has no team_text, which is unknown here as in its text.
func (b *Box) UnmarshalJSON(data []byte) error {
	type plain Box
	if err := json.Unmarshal(data, (*plain)(b)); err != nil {
		return err
	}
	if b.TeamText.Status == "" {
		b.TeamText.Status = TeamTextUnknown
	}
	return nil
}

// labelValue finds key in a `nerdctl ps` label list ("k=v,k2=v2").
func labelValue(labels, key string) string {
	for kv := range strings.SplitSeq(labels, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(kv), "=")
		if ok && k == key {
			return v
		}
	}
	return ""
}
