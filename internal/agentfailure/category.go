// Package agentfailure defines the shared vocabulary for observed agent failures.
package agentfailure

import "regexp"

// Category identifies a known failure. The empty category has no label.
type Category string

// Labels holds the compact roster label and its explanation for Details.
type Labels struct {
	Short  string
	Detail string
}

// Labels returns the shared display text for a known category.
func (c Category) Labels() (Labels, bool) {
	labels, ok := categories[c]
	return labels, ok
}

var categories = map[Category]Labels{
	"policy_refusal":      {"refused", "Provider refused this request"},
	"rate_limit":          {"rate limit", "Provider rate limit reached"},
	"plan_limit":          {"plan limit", "Plan limit reached"},
	"authentication":      {"sign-in failed", "Provider authentication failed"},
	"access":              {"no access", "Provider denied account access"},
	"cloud_credentials":   {"cred load err", "Cloud credentials unavailable"},
	"network":             {"network error", "Connection to provider failed"},
	"timeout":             {"timed out", "Provider request timed out"},
	"server_error":        {"server error", "Provider server error"},
	"context_limit":       {"context full", "Request exceeds the model context"},
	"model_not_available": {"model error", "Model not available"},
}

// ValidCode checks the bounded shape of a reporter's symbolic code, or one of
// OpenCode's own names, which contain a dot.
func ValidCode(code string) bool { return symbolicCode.MatchString(code) || ValidOpenCodeCode(code) }

// ValidOpenCodeCode is the exact set OpenCode's reporter passes on. Its other
// errors stay a failure without a name.
func ValidOpenCodeCode(code string) bool {
	switch code {
	case "provider.auth", "provider.rate-limit", "provider.timeout", "provider.quota", "provider.no-route",
		"provider.invalid-request", "provider.transport", "model_not_found", "modelNotFound":
		return true
	}
	return false
}

var symbolicCode = regexp.MustCompile(`^[a-z][A-Za-z0-9_]{0,31}$`)
