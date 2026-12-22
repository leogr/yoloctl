package ocifeature

import (
	"slices"
	"testing"
)

// The rust feature's box-cache programs stay out of the writable-folder alias
// checks like the managed npm prefix: linkGuard already refuses /home, and
// listing them would rename the image of every box with a writable Feature
// folder. The list is the one before network.rust; change it deliberately.
func TestAliasGuardPrefixesKeepTheirImageIdentity(t *testing.T) {
	want := []string{
		"/home/sandbox/.codex/packages/app-server-daemon/releases",
		"/home/sandbox/.local/share/yoloctl/agy/agy",
		"/home/sandbox/.npm-global/lib/node_modules/@anthropic-ai/claude-code/bin/claude.exe",
		"/home/sandbox/.npm-global/lib/node_modules/@openai/codex/node_modules/@openai/codex-linux-arm64/vendor/aarch64-unknown-linux-musl/bin/codex",
		"/home/sandbox/.npm-global/lib/node_modules/@openai/codex/node_modules/@openai/codex-linux-x64/vendor/x86_64-unknown-linux-musl/bin/codex",
		"/home/sandbox/.npm-global/lib/node_modules/@opencode/cli/bin/opencode.exe",
		"/usr/bin/cargo",
		"/usr/bin/gh",
		"/usr/bin/git",
		"/usr/bin/node",
		"/usr/bin/npm",
		"/usr/bin/npx",
		"/usr/bin/pip",
		"/usr/bin/pip3",
		"/usr/bin/pnpm",
		"/usr/bin/python3",
		"/usr/bin/python3.13",
		"/usr/bin/yarn",
		"/usr/local/bin/uv",
		"/usr/local/go/bin/go",
		"/usr/local/rustup/toolchains",
	}
	if got := networkToolPrefixes(); !slices.Equal(got, want) {
		t.Fatalf("network tool prefixes changed:\n got %q\nwant %q", got, want)
	}
}
