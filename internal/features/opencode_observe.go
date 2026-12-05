package features

import (
	_ "embed"
	"fmt"
	"strings"
)

// OpenCodeObserveFeature installs the managed resume reporters.
const OpenCodeObserveFeature = "yolo.agent.observe-opencode"

const (
	openCodeSupportDir    = "/usr/local/share/yoloctl/opencode"
	OpenCodeTUIConfig     = openCodeSupportDir + "/tui.json"
	OpenCodeResumeServer  = "file://" + openCodeSupportDir + "/resume-server.mjs"
	openCodeResumeTUI     = "file://" + openCodeSupportDir + "/resume-tui.mjs"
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
		{"resume-server.mjs", openCodeServer},
		{"resume-tui.mjs", openCodeTUI},
		{"resume-foreground.mjs", openCodeForeground},
		{"resume-writer.mjs", openCodeWriter},
		{"resume-runtime.mjs", openCodeRuntime},
	} {
		fmt.Fprintf(&tail, "base64 -d > %s/%s <<'OPENCODE_PLUGIN'\n%sOPENCODE_PLUGIN\n", openCodeSupportDir, file.name, aircBase64Lines(file.data))
	}
	fmt.Fprintf(&tail, "printf '%%s\\n' '{\"plugin\":[%q]}' > %s", openCodeResumeTUI, OpenCodeTUIConfig)
	return agentObserveLinks([]string{openCodeSupportDir}, []string{openCodeObserveWriter}, tail.String())
}
