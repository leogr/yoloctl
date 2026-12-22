package features

import (
	_ "embed"
	"fmt"
	"strings"
)

// OpenCodeObserveFeature installs the managed resume reporters.
const OpenCodeObserveFeature = "yolo.agent.observe-opencode"

// OpenCode loads the plugin folder's parts by name: server.js in its server
// and tui.js in the TUI. OpenCodeResumeServer is the folder's URI.
const (
	openCodeSupportDir    = "/usr/local/share/yoloctl/opencode"
	OpenCodeResumeServer  = "file://" + openCodeSupportDir
	openCodeObserveWriter = "/usr/local/libexec/yoloctl/agent-observe-opencode"
)

//go:embed opencode-resume-server.mjs
var openCodeServer []byte

//go:embed opencode-resume-tui.mjs
var openCodeTUI []byte

//go:embed opencode-resume-foreground.mjs
var openCodeForeground []byte

//go:embed opencode-resume-runtime.mjs
var openCodeRuntime []byte

//go:embed opencode-resume-writer.mjs
var openCodeWriter []byte

func openCodeObserveInstall() string {
	var tail strings.Builder
	for _, file := range []struct {
		name string
		data []byte
	}{
		{"server.js", openCodeServer},
		{"tui.js", openCodeTUI},
		{"resume-foreground.mjs", openCodeForeground},
		{"resume-writer.mjs", openCodeWriter},
		{"resume-runtime.mjs", openCodeRuntime},
	} {
		fmt.Fprintf(&tail, "base64 -d > %s/%s <<'OPENCODE_PLUGIN'\n%sOPENCODE_PLUGIN\n", openCodeSupportDir, file.name, aircBase64Lines(file.data))
	}
	return agentObserveLinks([]string{openCodeSupportDir}, []string{openCodeObserveWriter}, tail.String())
}
