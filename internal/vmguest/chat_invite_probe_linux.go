//go:build linux && (amd64 || arm64)

package vmguest

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"

	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// InstalledChatFeatures checks the verified programs that would serve the
// native room, without opening its data or starting a writer.
func InstalledChatFeatures(ctx context.Context, lima bool) (ChatProgramFeatures, error) {
	result := ChatProgramFeatures{Invites: true, UploadIDs: true}
	if lima {
		if err := verifyLimaChatProfile(false); err != nil {
			return ChatProgramFeatures{}, err
		}
	} else if err := chatServiceAvailable(); err != nil {
		return ChatProgramFeatures{}, err
	}
	for _, probe := range []struct {
		path string
		want []string
	}{
		{vmwire.GuestAIRCServer, []string{managedchat.UploadIDFeature, "invite-access", "control-invite-access", "channel-add-reload"}},
		{vmwire.GuestAIRCClient, []string{managedchat.UploadIDFeature, "client-invites"}},
	} {
		raw, err := exec.CommandContext(ctx, probe.path, "features").Output()
		if err != nil {
			return ChatProgramFeatures{}, fmt.Errorf("read installed chat features from %s: %w", probe.path, err)
		}
		var features managedchat.Features
		if err := json.Unmarshal(raw, &features); err != nil || features.Protocol != 1 {
			return ChatProgramFeatures{}, fmt.Errorf("installed chat program %s reported an unknown feature protocol", probe.path)
		}
		for _, required := range probe.want {
			if !features.Has(required) {
				result.Invites = false
				if required == managedchat.UploadIDFeature {
					result.UploadIDs = false
				}
			}
		}
	}
	return result, nil
}
