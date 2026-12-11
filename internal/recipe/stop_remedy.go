package recipe

import (
	"fmt"
	"slices"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/layout"
)

const newSessionAgyListenerRemedy = "new-session-agy-listener"

func (run *Run) stopRemedy(remedy string) string {
	if remedy != newSessionAgyListenerRemedy || run.Inputs["client"] != "space" ||
		agentprofile.BuiltinRecipeAdapter(run.Box.Fields["agent"]) != agentprofile.RecipeNativeWait {
		return ""
	}
	box, space, wake := run.Box.Fields["name"], run.Box.Fields["space"], run.Inputs["wake"]
	if layout.ValidateName("agentbox", box) != nil || layout.ValidateExistingSpaceName(space) != nil ||
		!slices.Contains([]string{"mentions", "messages", "all"}, wake) {
		return ""
	}
	return fmt.Sprintf("Once agy is idle and pending delivery is settled, run yoloctl recipe run new-session %s --space %s --input wake=%s to start a fresh conversation and re-arm chat.", box, space, wake)
}

// MissingScreenDeclaration reports a pre-attach refusal with a built-in
// remedy that can also appear in a saved trigger's Activity.
func MissingScreenDeclaration(box, space string, newSession bool) Result {
	result := Result{Outcome: "unconfirmed", Reason: "Pi's recipe attachment needs a declaration ID"}
	action := "and do the task in Pi."
	if newSession {
		result.Reason = "managed new-session needs a declaration ID"
		action = "and use the agent's native new-conversation action."
	}
	if layout.ValidateName("agentbox", box) == nil && layout.ValidateExistingSpaceName(space) == nil {
		result.Remedy = fmt.Sprintf("From the host, run yoloctl box attach %s --space %s %s", box, space, action)
		result.publicRemedy = result.Remedy
	}
	return result
}
