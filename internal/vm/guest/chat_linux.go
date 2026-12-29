//go:build linux

package guest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/vmguest"
	"github.com/leogr/yoloctl/internal/vmservice"
	"github.com/leogr/yoloctl/internal/vmwire"
)

func RunChat(ctx context.Context, args []string, decodeBoundedJSON func(io.Reader, any, int64) error) error {
	if os.Geteuid() != 0 || len(args) == 0 {
		return errors.New("chat infrastructure on Lima requires VM root and a fixed action")
	}
	if args[0] == "child" && os.Getpid() == 1 {
		return vmguest.LimaChatChild(args[1:])
	}
	var req vmwire.UnitRequest
	if len(args) == 1 {
		switch args[0] {
		case "provision-state":
			state, err := vmguest.LimaChatProvisionState()
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(os.Stdout, state)
			return err
		case "provision":
			return vmguest.InstallLimaChatProfile(os.Stdin)
		case "unit":
			if err := decodeBoundedJSON(os.Stdin, &req, 4096); err != nil {
				return err
			}
		}
	}
	if err := controller.LoadRuntime(ctx); err != nil {
		return err
	}
	native := spaceenv.Current()
	if native.ServiceManager != "systemd" && native.ServiceManager != "" {
		return errors.New("chat on Lima requires the selected systemd controller")
	}
	boot := vmwire.Boot{DiskID: native.DiskID, UID: native.UID, GID: native.GID}
	switch {
	case len(args) == 1 && args[0] == "unit":
		answer, err := vmguest.LimaChatUnit(ctx, boot, req)
		if err != nil || answer == "" {
			return err
		}
		_, err = fmt.Fprintln(os.Stdout, answer)
		return err
	case len(args) == 1 && args[0] == "quiesce-room":
		store, err := controller.NativeChatStore()
		if err != nil {
			return err
		}
		room, err := store.ReadManifestSnapshot()
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !room.Backend.IsService() {
			return nil
		}
		if room.ChannelLifecyclePending {
			return errors.New("chat channel lifecycle is pending. Reconcile with explicit chat ensure before replacing the VM")
		}
		if err := store.Verify(room); err != nil {
			return err
		}
		return vmservice.QuiesceChatForArchive(ctx, container.New(native.Space), room.DiskID, room.ID, true)
	case len(args) == 4 && args[0] == "server":
		return vmguest.LimaChatServer(ctx, boot, args[1], args[2], args[3])
	case len(args) == 2 && args[0] == "client":
		return vmguest.LimaChatClient(ctx, boot, args[1])
	default:
		return errors.New("unknown Lima chat infrastructure request")
	}
}

func OfflineChatImport(ctx context.Context, store managedchat.Store, room *managedchat.Room, native *spaceenv.Context, mapping []byte) ([]byte, error) {
	return vmguest.RunOfflineChatImport(ctx, store, room, usesProfile(native), mapping)
}
