package session

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// PiResumeValidatorFlag is registered by the managed extension. The holder
// matches the flag for its own launch when Pi reports it as unknown.
func PiResumeValidatorFlag(token string) string { return "yoloctl-pi-resume-" + token }

// PiResumeRefusal names a diagnostic from a managed Pi resume.
type PiResumeRefusal string

const (
	PiResumeValidator  PiResumeRefusal = "validator"
	PiResumeUnverified PiResumeRefusal = "unverified"
)

// Remedy uses the launch's box and space to render the host command.
func (r PiResumeRefusal) Remedy(box, space string) string {
	switch r {
	case PiResumeValidator:
		return fmt.Sprintf("The Pi resume validator could not load. On the host, run yoloctl box recreate %s --space %s to restore it.", box, space)
	case PiResumeUnverified:
		return fmt.Sprintf("Could not verify the saved Pi conversation. On the host, run yoloctl box restart %s --space %s --agent-session=new to request a new one.", box, space)
	default:
		return ""
	}
}

const piResumeUnverifiedLine = "yoloctl: could not verify the saved Pi conversation. Use yoloctl box restart with --agent-session=new to request a new one."

// piResumeDiagnostic recognizes startup text for a user-facing
// diagnostic only. Terminal output cannot start or authorize any action.
func piResumeDiagnostic(token string, tail []byte) PiResumeRefusal {
	if !ValidLaunchToken(token) {
		return ""
	}
	flag := "--" + PiResumeValidatorFlag(token)
	for raw := range strings.SplitSeq(ansi.Strip(string(tail)), "\n") {
		line := strings.TrimSpace(raw)
		if line == piResumeUnverifiedLine {
			return PiResumeUnverified
		}
		if line == "Pi resume validator is missing or unreadable: "+flag || line == "Error: Unknown option: "+flag {
			return PiResumeValidator
		}
		if list, ok := strings.CutPrefix(line, "Error: Unknown options: "); ok {
			for option := range strings.SplitSeq(list, ", ") {
				if option == flag {
					return PiResumeValidator
				}
			}
		}
	}
	return ""
}
