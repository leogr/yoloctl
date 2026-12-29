// Package guest selects the installed guest programs for the native controller.
// It lives apart from the host adapter because guest services use that adapter
// to reach a VM when called from the host.
package guest

import (
	"context"
	"errors"
	"os"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/vmguest"
	"github.com/leogr/yoloctl/internal/vmservice"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// ChatPrograms reads the installation without starting a writer.
type ChatPrograms struct {
	ProfileState func() (string, error)
	Probe        func(context.Context, bool) (vmguest.ChatProgramFeatures, error)
}

func InstalledChat() ChatPrograms {
	return ChatPrograms{ProfileState: vmguest.LimaChatProvisionState, Probe: vmguest.InstalledChatFeatures}
}

func usesProfile(native *spaceenv.Context) bool {
	return native.ServiceManager != "microvm"
}

func (p ChatPrograms) Features(ctx context.Context, native *spaceenv.Context) (vmguest.ChatProgramFeatures, error) {
	return p.Probe(ctx, usesProfile(native))
}

// Retained treats a missing profile on older Lima guests and missing programs
// in older Firecracker images as predecessor media. A missing program in an
// installed profile remains an error.
func (p ChatPrograms) Retained(ctx context.Context, native *spaceenv.Context) (vmguest.ChatProgramFeatures, bool, error) {
	if usesProfile(native) {
		state, err := p.ProfileState()
		if err != nil || state == "absent" {
			return vmguest.ChatProgramFeatures{}, false, err
		}
	}
	pair, err := p.Features(ctx, native)
	if !usesProfile(native) && errors.Is(err, os.ErrNotExist) {
		return pair, false, nil
	}
	return pair, err == nil, err
}

// RetainedChatUnit asks systemd itself when the verified profile supplies the
// service. An older installed controller may not know about that service.
func RetainedChatUnit(ctx context.Context, c *container.Client, name string) (vmwire.UnitProcess, error) {
	if native := spaceenv.Current(); native != nil && usesProfile(native) {
		return vmguest.LimaChatProcess(ctx, name)
	}
	return vmservice.Process(ctx, c, name)
}
