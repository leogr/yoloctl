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
