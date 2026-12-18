package boxstate

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
)

// PromptTextStatus is the JSON status of a box's startup instructions (prompt text
// v1): which version its container installed, compared with the version this
// controller embeds.
type PromptTextStatus string

const (
	PromptTextCurrent      PromptTextStatus = "current"
	PromptTextDifferent    PromptTextStatus = "different"
	PromptTextLegacy       PromptTextStatus = "legacy"
	PromptTextUnavailable  PromptTextStatus = "unavailable"
	PromptTextDamaged      PromptTextStatus = "damaged"
	PromptTextNotInstalled PromptTextStatus = "not_installed"
	PromptTextUnknown      PromptTextStatus = "unknown"
	PromptTextInapplicable PromptTextStatus = "inapplicable"
)

// PromptText reports the installed mode and version from container labels.
// Current is the version offered for the declared mode.
type PromptText struct {
	Mode      string           `json:"mode,omitempty"`
	Installed string           `json:"installed,omitempty"`
	Current   string           `json:"current,omitempty"`
	Status    PromptTextStatus `json:"status"`
	Reason    string           `json:"reason,omitempty"`
}

func (t PromptText) Value() string {
	switch t.Status {
	case PromptTextInapplicable:
		return "—"
	case PromptTextLegacy:
		return "legacy"
	case PromptTextUnknown:
		return "? unknown"
	case PromptTextNotInstalled:
		return strings.TrimSpace(t.Mode + " not installed")
	}
	parts := []string{}
	if t.Mode != "" {
		parts = append(parts, t.Mode)
	}
	if t.Installed != "" {
		parts = append(parts, t.Installed)
		if t.Status == PromptTextDifferent || t.Current != "" && t.Installed != t.Current {
			parts = append(parts, "different")
		}
	}
	if t.Status == PromptTextUnavailable || t.Status == PromptTextDamaged {
		parts = append(parts, string(t.Status))
	}
	return strings.Join(parts, " ")
}

// Summary views use only the labels already reported by the runtime.
func classifyPromptText(b Box, version func(string) string) PromptText {
	mode := agentbox.Mode(b.Config)
	text := PromptText{Mode: mode, Current: version(mode), Status: PromptTextUnknown}
	if b.Config != nil {
		if mode == "" {
			return PromptText{Status: PromptTextInapplicable}
		}
		if b.Runtime == RuntimeMissing {
			text.Status = PromptTextNotInstalled
			return text
		}
		if b.Runtime != RuntimeRunning && b.Runtime != RuntimeStopped || b.Container == nil {
			return text
		}
	}
	var label string
	if b.Container != nil {
		label = labelValue(b.Container.Labels, agentbox.LabelPromptText)
	}
	if label == "" {
		if b.Config != nil {
			text.Status = PromptTextLegacy
		} else if b.Declaration != DeclarationInvalid {
			text.Status = PromptTextInapplicable
		}
		return text
	}
	installedMode, installed, valid := agentbox.ParsePromptLabel(label)
	if !valid {
		return text
	}
	text.Mode, text.Installed = installedMode, installed
	if b.Config == nil {
		text.Current = version(installedMode)
		return text
	}
	text.Status = PromptTextDifferent
	if installedMode == mode && installed == text.Current {
		text.Status = PromptTextCurrent
	}
	return text
}

// ObservePromptText adds installation and projection checks to a full show.
// Program damage takes precedence over a box-only remedy.
func (b *Box) ObservePromptText(damage, unavailable error) {
	if !b.promptTextObservable() {
		return
	}
	t := &b.PromptText
	var private *agentbox.PromptTextDamage
	switch {
	case errors.As(damage, &private):
		t.Status, t.Reason = PromptTextDamaged, damage.Error()
		if err := b.ProgramSetDamage(); err != nil {
			t.Reason = err.Error()
		}
	case unavailable != nil && t.Installed != "":
		t.Status, t.Reason = PromptTextUnavailable, unavailable.Error()
	}
}

// promptTextObservable reports whether a full read of the box's listed
// container can add to its prompt text: a declaration it applies to, and a
// container this resolution listed.
func (b *Box) promptTextObservable() bool {
	return b.Config != nil && agentbox.Mode(b.Config) != "" && b.Container != nil &&
		(b.Runtime == RuntimeRunning || b.Runtime == RuntimeStopped)
}

// UnmarshalJSON decodes a box view. A view from a controller built before
// prompt text has no prompt_text, which is unknown here as in its text.
func (b *Box) UnmarshalJSON(data []byte) error {
	type plain Box
	if err := json.Unmarshal(data, (*plain)(b)); err != nil {
		return err
	}
	if b.PromptText.Status == "" {
		b.PromptText.Status = PromptTextUnknown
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
