package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmservice"
	"github.com/leogr/yoloctl/internal/vmwire"
)

var newChatArtifactLimitFn = newChatArtifactLimit

// Default only a new reservation. The persisted cap, including an omitted
// legacy or rolled-back value, always wins on a later ensure.
func newChatArtifactLimit(ctx context.Context, space string, store managedchat.Store, backend managedchat.ServerBackend) (int, error) {
	_, err := store.Load()
	if !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	var supported bool
	if backend.IsService() {
		supported, err = vmservice.ChatArtifact8Supported(ctx, container.New(space))
	} else {
		supported, err = agentbox.PrepareChatRelay8(ctx, space)
	}
	if err != nil || !supported {
		return 0, err
	}
	return vmwire.ChatArtifactLimit, nil
}

func requireChatServiceArtifact8(ctx context.Context, c *container.Client) error {
	ok, err := vmservice.ChatArtifact8Supported(ctx, c)
	if err != nil {
		return fmt.Errorf("cannot verify the guest's 8 MiB chat reader; inspect the space and retry: %w", err)
	}
	if !ok {
		return fmt.Errorf("the Firecracker guest cannot read 8 MiB chat files; run yoloctl space recreate %s --update-vm-image", c.Env())
	}
	return nil
}

// Called under the native lock after effect admission and before changing
// desired state or the published configuration. It never stops a server.
func selectExistingChatArtifactLimit(ctx context.Context, space string, store managedchat.Store, maxBytes int, inventory managedchat.Inventory) error {
	room, err := store.Load()
	if err != nil {
		return err
	}
	if !room.Prepared || !room.RuntimeEnabled {
		return fmt.Errorf("finish room setup with yoloctl chat ensure --space %s before changing the upload limit", space)
	}
	c := container.New(space)
	if room.Backend.IsService() {
		observed, err := observeChatServiceUnit(ctx, c, room)
		if err != nil {
			return err
		}
		switch observed.State {
		case "active":
			return fmt.Errorf("stop the chat service first with yoloctl space export %s ARCHIVE.tar.gz --stop", space)
		case "inactive", "failed":
		default:
			return fmt.Errorf("cannot confirm chat service is stopped (%s); inspect chat status and retry", observed.State)
		}
		if maxBytes == vmwire.ChatArtifactLimit {
			if err := requireChatServiceArtifact8(ctx, c); err != nil {
				return err
			}
		}
	} else {
		cfg, err := agentbox.Load(space, room.Server.Name)
		if err != nil {
			return fmt.Errorf("cannot read the chat server declaration; run yoloctl chat ensure --space %s to finish setup: %w", space, err)
		}
		if err := validateManagedServer(cfg, room); err != nil {
			return err
		}
		details, err := c.Inspect(ctx, room.Server.Name)
		if err != nil {
			return fmt.Errorf("cannot inspect the chat server; inspect chat status and retry: %w", err)
		}
		if err := agentbox.VerifyChatRuntime(cfg, details); err != nil {
			return err
		}
		if details.Running {
			return fmt.Errorf("stop the chat server first with yoloctl box stop %s --space %s", room.Server.Name, space)
		}
		if !details.InactiveTaskFieldsObserved {
			return errors.New("cannot confirm the chat server is stopped; inspect the box and retry")
		}
		if maxBytes == vmwire.ChatArtifactLimit {
			if err := agentbox.RequireChatRelay8(space, room.Server.Name, details); err != nil {
				return err
			}
		}
	}
	return store.SelectArtifactLimit(room.Generation, inventory, maxBytes)
}
