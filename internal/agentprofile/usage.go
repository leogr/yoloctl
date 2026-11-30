package agentprofile

// UsagePresentation describes the wording and layout of observations that an
// agent profile wants in the dedicated Usage view. It does not enable sampling.
// Observed fields without an override use the generic reading formatter.
type UsagePresentation struct {
	MissingStatus string            `yaml:"missing_status,omitempty"`
	Eligibility   string            `yaml:"eligibility,omitempty"`
	Heading       string            `yaml:"heading,omitempty"`
	PlanPrefix    string            `yaml:"plan_prefix,omitempty"`
	EmptyWindows  string            `yaml:"empty_windows,omitempty"`
	WindowLabels  map[string]string `yaml:"window_labels,omitempty"`
	WindowSuffix  string            `yaml:"window_suffix,omitempty"`
	Remaining     bool              `yaml:"remaining,omitempty"`
	PercentLabel  string            `yaml:"percent_label,omitempty"`
	Reset         *UsageReset       `yaml:"reset,omitempty"`
	CreditsLabel  string            `yaml:"credits_label,omitempty"`
}

// UsageReset gives a reset's labels and Go time layouts. Countdown replaces
// the clock for future resets when set; a passed reset keeps the clock.
type UsageReset struct {
	Clock     string `yaml:"clock,omitempty"`
	Dated     string `yaml:"dated,omitempty"`
	Upcoming  string `yaml:"upcoming,omitempty"`
	Passed    string `yaml:"passed,omitempty"`
	Countdown string `yaml:"countdown,omitempty"`
	Inline    bool   `yaml:"inline,omitempty"`
}

// UsagePresentations loads a local catalog snapshot for one Usage popup.
// An unavailable user catalog leaves the embedded profiles available.
func UsagePresentations() map[string]*UsagePresentation {
	names, err := Names()
	if err != nil {
		names, _ = BuiltinNames()
	}
	out := make(map[string]*UsagePresentation)
	for _, name := range names {
		if profile, err := Lookup(name); err == nil && profile.Usage != nil {
			out[name] = profile.Usage
		}
	}
	return out
}
