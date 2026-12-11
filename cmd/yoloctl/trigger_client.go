package main

import (
	"context"
	"errors"
	"io"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/spf13/cobra"
)

const privateTriggerCommand = "controller-trigger-client"

type triggerClientKey struct{}

type triggerClient struct {
	startup triggerClientInput
	dial    func(context.Context) (io.ReadWriteCloser, error)
}

type triggerClientInput struct {
	Hello  controller.Hello
	DiskID string
	Source string
	Entry  string
	Argv   []string
	Recipe *recipe.Snapshot
}

// triggerClientResult is a private completion; command streams never supply
// Activity data. Slice G adds typed confirmation and recipe outcomes.
type triggerClientResult struct {
	Exit int
}

func currentTriggerClient(ctx context.Context) *triggerClient {
	client, _ := ctx.Value(triggerClientKey{}).(*triggerClient)
	return client
}

func (c *triggerClient) target(cmd *cobra.Command) (controllerTarget, error) {
	hello := c.startup.Hello
	if flag := cmd.Flag("space"); flag != nil && flag.Changed && flag.Value.String() != "" && flag.Value.String() != hello.Space {
		return controllerTarget{}, errors.New("saved trigger can only act in its own space")
	}
	return controllerTarget{Space: hello.Space, DiskID: c.startup.DiskID, Operator: true,
		Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
			if req.Space != hello.Space {
				return errors.New("saved trigger can only act in its own space")
			}
			dial := c.dial
			conn, err := dial(ctx)
			if err != nil {
				return err
			}
			streams.DialExecMirror = dial
			return controller.Call(ctx, conn, hello, req, streams)
		},
	}, nil
}

func (c *triggerClient) allowCommand(cmd *cobra.Command, args []string) error {
	method := commandMethod(cmd)
	switch method {
	case "recipe.run", "recipe.check":
		if len(args) == 0 || c.startup.Recipe == nil || c.startup.Recipe.Recipe.Name != args[0] {
			return errors.New("saved trigger has no matching named recipe")
		}
		for _, name := range []string{"file", "frames", "stdin"} {
			if value, err := cmd.Flags().GetString(name); err == nil && value != "" {
				return errors.New("use a named recipe and literal or bound inputs for a saved trigger")
			}
		}
		return nil
	case "box.use":
		stdin, _ := cmd.Flags().GetBool("stdin")
		if len(args) >= 2 && !stdin && args[1] != "batch" {
			return nil
		}
	case "box.attach":
		// Only the finite box-use frontend constructs an unattended attachment.
		finite, _ := cmd.Flags().GetBool("box-use")
		if finite {
			return nil
		}
	case "box.exec-attach":
	default:
		if controllerOperations[method].BoxAllowed {
			return nil
		}
	}
	return errors.New("use a finite same-space operator command for a saved trigger")
}

// namedCommandRecipe keeps the ordinary parser for the host and uses the
// invocation's already selected recipe and screens for a saved action.
func namedCommandRecipe(ctx context.Context, name string) (recipe.Item, func([]byte) (*recipe.Recipe, error), error) {
	if c := currentTriggerClient(ctx); c != nil {
		if c.startup.Recipe == nil || c.startup.Recipe.Recipe.Name != name {
			return recipe.Item{}, nil, errors.New("saved trigger has no matching named recipe")
		}
		snapshot := c.startup.Recipe
		return snapshot.Recipe, func(_ []byte) (*recipe.Recipe, error) { return snapshot.Parse() }, nil
	}
	it, err := recipe.Lookup(name)
	return it, recipe.ParseRecipe, err
}
