package guest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/vmguest"
)

func TestRetainedMissingChatProgram(t *testing.T) {
	missing := fmt.Errorf("probe: %w", os.ErrNotExist)
	for _, manager := range []string{"", "systemd", "microvm"} {
		profile := manager != "microvm"
		checked, probed := false, false
		programs := ChatPrograms{
			ProfileState: func() (string, error) { checked = true; return "installed", nil },
			Probe: func(_ context.Context, verify bool) (vmguest.ChatProgramFeatures, error) {
				if verify != profile {
					t.Fatalf("%q: profile verification %t", manager, verify)
				}
				probed = true
				return vmguest.ChatProgramFeatures{}, missing
			},
		}
		_, media, err := programs.Retained(t.Context(), &spaceenv.Context{ServiceManager: manager})
		if checked != profile || !probed || media || profile && !errors.Is(err, missing) || !profile && err != nil {
			t.Fatalf("%q: checked %t, probed %t, media %t, err %v", manager, checked, probed, media, err)
		}
	}
}
