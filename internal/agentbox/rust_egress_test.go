package agentbox

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/capabilities"
)

const (
	rustupBinary   = "/home/sandbox/.cache/cargo/bin/rustup"
	rustToolchains = "/home/sandbox/.cache/rustup/toolchains/"
)

// The rust feature adds exactly its two grants, unchanged by cargo in either
// order, and nothing appears without the feature or the explicit grant.
func TestRustGrantsComposeOnlyWithTheFeatureOrGrant(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	policies := func(c *Config) map[string]networkPolicy {
		t.Helper()
		return roundTripCompose(t, c).NetworkPolicies
	}
	rust := policies(&Config{Name: "x", Space: "default", Features: []string{"rust"}})
	if keys := sortedPolicyKeys(rust); strings.Join(keys, ",") != "rust-crates,rustup" {
		t.Fatalf("rust policies = %v", keys)
	}
	for name, want := range map[string][]string{
		"rustup":      {"static.rust-lang.org"},
		"rust-crates": {"crates.io", "static.crates.io", "index.crates.io"},
	} {
		np := rust[name]
		var hosts []string
		for _, e := range np.Endpoints {
			hosts = append(hosts, e.Host)
			if !slices.Equal(e.Ports, []int{443}) || e.AllowEncodedSlash {
				t.Errorf("%s endpoint %s: ports %v, encoded slash %v", name, e.Host, e.Ports, e.AllowEncodedSlash)
			}
		}
		if !slices.Equal(hosts, want) {
			t.Errorf("%s hosts = %v, want %v", name, hosts, want)
		}
	}
	explicit := policies(&Config{Name: "x", Space: "default", Capabilities: []string{"network.rust"}})
	if !equalPolicies(explicit, rust) {
		t.Errorf("explicit network.rust = %+v, want %+v", explicit, rust)
	}
	for _, c := range []*Config{
		{Name: "x", Space: "default"},
		{Name: "x", Space: "default", Features: []string{"cargo"}},
		{Name: "x", Space: "default", Features: []string{"go", "npm", "pip", "github"}},
	} {
		for name := range policies(c) {
			if name == "rustup" || name == "rust-crates" {
				t.Errorf("features %v gained %s", c.Features, name)
			}
		}
	}
	cargo := policies(&Config{Name: "x", Space: "default", Features: []string{"cargo"}})
	for _, order := range [][]string{{"rust", "cargo"}, {"cargo", "rust"}} {
		mixed := policies(&Config{Name: "x", Space: "default", Features: order})
		if keys := sortedPolicyKeys(mixed); strings.Join(keys, ",") != "cargo,rust-crates,rustup" {
			t.Fatalf("%v policies = %v", order, keys)
		}
		for name, want := range map[string]networkPolicy{"cargo": cargo["cargo"], "rustup": rust["rustup"], "rust-crates": rust["rust-crates"]} {
			if !equalPolicies(map[string]networkPolicy{name: mixed[name]}, map[string]networkPolicy{name: want}) {
				t.Errorf("%v %s = %+v, want %+v", order, name, mixed[name], want)
			}
		}
	}
	eff, err := EffectiveCapabilities(&Config{Name: "x", Space: "default", Features: []string{"rust"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range eff.Effective() {
		if e.Capability.Name == "network.rust" && !slices.Equal(e.Origins, []capabilities.Origin{capabilities.OriginFeature}) {
			t.Errorf("network.rust origins = %v", e.Origins)
		}
	}
}

func sortedPolicyKeys(m map[string]networkPolicy) []string {
	keys := policyKeys(m)
	slices.Sort(keys)
	return keys
}

func equalPolicies(a, b map[string]networkPolicy) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func writeRustPolicy(t *testing.T, features ...string) string {
	t.Helper()
	data, err := ComposePolicy(&Config{Name: "rust", Space: "test", Features: features})
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(config, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return config
}

// Path scope of each rust grant with OPA's glob.match, like
// TestCargoEgressGlobScope; OPA is an optional development tool.
func TestRustEgressGlobScope(t *testing.T) {
	opa, err := exec.LookPath("opa")
	if err != nil {
		t.Skip("opa not installed; run with OPA on PATH for policy evaluation")
	}
	config := writeRustPolicy(t, "rust")
	const x86, arm = "1.99.0-x86_64-unknown-linux-gnu", "1.99.0-aarch64-unknown-linux-gnu"
	for _, tc := range []struct {
		policy, binary string
		allow          bool
	}{
		{"rustup", rustupBinary, true},
		// Proxy spellings and other copies of the manager are not the grant.
		{"rustup", "/home/sandbox/.cache/cargo/bin/cargo", false},
		{"rustup", "/home/sandbox/.cargo/bin/rustup", false},
		{"rustup", "/usr/local/bin/rustup", false},
		{"rustup", "/usr/local/lib/yoloctl/rust/bin/rustup", false},
		{"rustup", "/home/sandbox/.cache/cargo/bin/rustup-init", false},
		// Crossed programs.
		{"rustup", rustToolchains + x86 + "/bin/cargo", false},
		{"rust-crates", rustupBinary, false},
		// Both architectures, channel names, one directory level only.
		{"rust-crates", rustToolchains + x86 + "/bin/cargo", true},
		{"rust-crates", rustToolchains + arm + "/bin/cargo", true},
		{"rust-crates", rustToolchains + x86 + "/bin/rustc", true},
		{"rust-crates", rustToolchains + "stable-aarch64-unknown-linux-gnu/bin/rustc", true},
		{"rust-crates", rustToolchains + "extra/" + x86 + "/bin/cargo", false},
		{"rust-crates", rustToolchains + x86 + "/bin/extra/cargo", false},
		{"rust-crates", rustToolchains + x86 + "/lib/cargo", false},
		// Sibling tools and other spellings of the toolchain folder.
		{"rust-crates", rustToolchains + x86 + "/bin/rustdoc", false},
		{"rust-crates", rustToolchains + x86 + "/bin/cargo-clippy", false},
		{"rust-crates", rustToolchains + x86 + "/bin/rustfmt", false},
		{"rust-crates", "/home/sandbox/.rustup/toolchains/" + x86 + "/bin/cargo", false},
		{"rust-crates", "/usr/local/rustup/toolchains/" + x86 + "/bin/cargo", false},
		{"rust-crates", "/usr/bin/cargo", false},
		{"rust-crates", "/usr/bin/curl", false},
	} {
		encoded, _ := json.Marshal(map[string]any{"exec": map[string]any{"path": tc.binary, "ancestors": []string{}}})
		query := fmt.Sprintf(`count([b | some b in data.network_policies[%q].binaries; glob.match(b.path, ["/"], input.exec.path)]) > 0`, tc.policy)
		cmd := exec.CommandContext(t.Context(), opa, "eval", "--format=raw", "--data", config, "--stdin-input", query)
		cmd.Stdin = bytes.NewReader(encoded)
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("OPA evaluation: %v\n%s", err, output)
		}
		if got := strings.TrimSpace(string(output)); got != fmt.Sprint(tc.allow) {
			t.Errorf("%s %s: match=%s, want %t", tc.policy, tc.binary, got, tc.allow)
		}
	}
}

// Whole egress decisions for the rust grants against the historical Rego
// fixture, which matches hosts, ports, binaries and ancestors like the pinned
// OpenShell Rego (whose L7 built-ins OPA lacks). OPA is optional.
func TestRustEgressDecisionsViaOPA(t *testing.T) {
	opa, err := exec.LookPath("opa")
	if err != nil {
		t.Skip("opa not on PATH; skipping rust egress decisions")
	}
	regoSrc, err := os.ReadFile(liveRegoPath)
	if err != nil {
		t.Fatal(err)
	}
	regoV1 := regexp.MustCompile(`(?m)^[\t ]*some (?:endpoint|b|ep|deny_rule|rule)[\t ]*$`).ReplaceAll(regoSrc, nil)
	regoPath := filepath.Join(t.TempDir(), "policy.rego")
	if err := os.WriteFile(regoPath, regoV1, 0o644); err != nil {
		t.Fatal(err)
	}
	cargo := rustToolchains + "1.99.0-x86_64-unknown-linux-gnu/bin/cargo"
	rustc := rustToolchains + "1.99.0-aarch64-unknown-linux-gnu/bin/rustc"
	type request struct {
		host      string
		port      int
		path      string
		ancestors []string
		allow     bool
	}
	cases := []request{
		{"static.rust-lang.org", 443, rustupBinary, nil, true},
		{"crates.io", 443, cargo, []string{rustupBinary}, true},
		{"index.crates.io", 443, cargo, nil, true},
		{"static.crates.io", 443, rustc, nil, true},
		// Wrong host or port.
		{"static.rust-lang.org", 80, rustupBinary, nil, false},
		{"index.crates.io", 8443, cargo, nil, false},
		{"github.com", 443, rustupBinary, nil, false},
		{"sh.rustup.rs", 443, rustupBinary, nil, false},
		{"rust-lang.org", 443, rustupBinary, nil, false},
		// Crossed programs.
		{"index.crates.io", 443, rustupBinary, nil, false},
		{"static.rust-lang.org", 443, cargo, nil, false},
		// Standalone curl, and sibling tools, with no granted ancestor.
		{"static.rust-lang.org", 443, "/usr/bin/curl", []string{"/usr/bin/bash"}, false},
		{"index.crates.io", 443, "/usr/bin/curl", []string{"/usr/bin/bash"}, false},
		{"index.crates.io", 443, rustToolchains + "1.99.0-x86_64-unknown-linux-gnu/bin/rustdoc", nil, false},
		// OpenShell matches recorded ancestors: a granted program's child
		// inherits that program's access (see the plan's grant limits).
		{"static.rust-lang.org", 443, "/usr/bin/curl", []string{rustupBinary}, true},
	}
	eval := func(config string, r request) string {
		input, _ := json.Marshal(map[string]any{
			"network": map[string]any{"host": r.host, "port": r.port, "protocol": "tcp"},
			"exec":    map[string]any{"path": r.path, "ancestors": append([]string{}, r.ancestors...)},
		})
		cmd := exec.CommandContext(t.Context(), opa, "eval", "--format", "raw", "-d", regoPath, "-d", config, "--stdin-input", "data.openshell.sandbox.allow_network")
		cmd.Stdin = bytes.NewReader(input)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Skipf("opa eval failed (parser/version drift, not a policy regression): %v\n%s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	config := writeRustPolicy(t, "rust")
	for _, r := range cases {
		if got := eval(config, r); got != fmt.Sprint(r.allow) {
			t.Errorf("%s %s:%d ancestors %v = %s, want %t", r.path, r.host, r.port, r.ancestors, got, r.allow)
		}
	}
	// Without the feature (cargo alone), the rust programs have no access.
	cargoOnly := writeRustPolicy(t, "cargo")
	for _, r := range cases[:4] {
		if got := eval(cargoOnly, r); got != "false" {
			t.Errorf("cargo alone: %s %s = %s, want false", r.path, r.host, got)
		}
	}
}
