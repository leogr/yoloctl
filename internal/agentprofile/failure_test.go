package agentprofile

import "testing"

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

func TestOtherStockProfilesHaveNoFailureMapping(t *testing.T) {
	for _, agent := range []string{"agy", "gemini", "pi"} {
		p, err := Lookup(agent)
		if err != nil {
			t.Fatal(err)
		}
		if p.Session != nil && p.Session.Observe != nil && p.Session.Observe.Errors != nil {
			t.Errorf("%s has an unexpected failure source", agent)
		}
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
