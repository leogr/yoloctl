package agentprofile

import (
	"strings"
	"testing"
)

func TestFailureMappingValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source string
		code   string
		rule   FailureRule
		ok     bool
	}{
		{"valid", StopFailureSource, "rate_limit", FailureRule{Category: "rate_limit"}, true},
		{"valid OpenCode", OpenCodeRootFailureSource, "http429", FailureRule{Category: "rate_limit"}, true},
		{"valid Codex", CodexFailedTurnSource, "cyberPolicy", FailureRule{Category: "policy_refusal"}, true},
		{"valid Pi", PiHolderFailureSource, "anthropic_refusal", FailureRule{Category: "policy_refusal"}, true},
		{"bad source", "free_text", "rate_limit", FailureRule{Category: "rate_limit"}, false},
		{"bad code", StopFailureSource, "text from user", FailureRule{Category: "rate_limit"}, false},
		{"bad category", StopFailureSource, "rate_limit", FailureRule{Category: "plugin_label"}, false},
		{"bad version", StopFailureSource, "rate_limit", FailureRule{Category: "rate_limit", MinVersion: "latest"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := ErrorObservation{Source: tc.source, Codes: map[string]FailureRule{tc.code: tc.rule}}
			if err := spec.validate(); (err == nil) != tc.ok {
				t.Fatalf("validate = %v, want valid %t", err, tc.ok)
			}
		})
	}
}

func TestAgyHasNoFailureMapping(t *testing.T) {
	p, err := Lookup("agy")
	if err != nil {
		t.Fatal(err)
	}
	if p.HolderFailure != nil || p.Session.Observe.Errors != nil {
		t.Fatal("agy has an unexpected failure source")
	}
}

func TestPiHolderFailureMapping(t *testing.T) {
	profile, err := Lookup("pi")
	if err != nil {
		t.Fatal(err)
	}
	if profile.Session == nil || !profile.Session.Resumes() || profile.PushFeature() != "pi" {
		t.Fatal("stock Pi should support tracked resume alongside its holder mapping")
	}
	for _, tc := range []struct {
		source, code, want string
	}{
		{PiHolderFailureSource, "anthropic_refusal", "policy_refusal"},
		{PiHolderFailureSource, "other_error", ""},
		{StopFailureSource, "anthropic_refusal", ""},
	} {
		if got := profile.HolderFailure.Category(tc.source, tc.code, ""); string(got) != tc.want {
			t.Errorf("%s/%s: got %q, want %q", tc.source, tc.code, got, tc.want)
		}
	}
}

func TestHolderFailureMappingValidatedAtLoad(t *testing.T) {
	const profile = `name: pi
adapter: pi
image: fixture
command: pi
holder_failure:
  source: pi_holder_failure
  codes:
    anthropic_refusal:
      category: invalid_category
`
	if _, err := parseProfile([]byte(profile), "fixture", "pi"); err == nil ||
		!strings.Contains(err.Error(), "holder_failure: code \"anthropic_refusal\" has unknown category") {
		t.Fatalf("invalid category: %v", err)
	}
}

func TestOpenCodeFailureMappingUsesQualifiedCategories(t *testing.T) {
	profile, err := Lookup("opencode")
	if err != nil {
		t.Fatal(err)
	}
	mapping := profile.Session.Observe.Errors
	for code, want := range map[string]string{
		"insufficientQuota": "plan_limit", "opencodeUsageLimit": "plan_limit",
		"http401": "authentication", "http408": "timeout", "http429": "rate_limit",
		"http5xx": "server_error", "contextOverflow": "context_limit", "providerAuth": "authentication",
		"headerTimeout": "timeout", "connectionReset": "network",
		"usageNotIncluded": "", "contentFilter": "", "http403": "", "futureCode": "",
	} {
		if got := mapping.Category(OpenCodeRootFailureSource, code, "1.19.6"); string(got) != want {
			t.Errorf("%s: got %q, want %q", code, got, want)
		}
	}
	if mapping.Category(StopFailureSource, "http429", "1.19.6") != "" {
		t.Fatal("a Claude-source code used OpenCode's mapping")
	}
}
