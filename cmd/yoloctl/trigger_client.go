package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/spf13/cobra"
)

const privateTriggerCommand = "controller-trigger-client"

type triggerClientKey struct{}

type triggerClient struct {
	startup  triggerClientInput
	dial     func(context.Context) (io.ReadWriteCloser, error)
	resultMu sync.Mutex
	result   triggerClientResult
}

type triggerClientInput struct {
	Hello    controller.Hello
	DiskID   string
	Source   string
	Entry    string
	Argv     []string
	Recipe   *recipe.Snapshot
	Listener *triggerListenerTarget `json:",omitempty"`
}

// triggerListenerTarget is supplied only by the controller's private trigger
// startup document. It binds the recipe before its first terminal observation.
type triggerListenerTarget struct {
	Enrollment controller.ListenerEnrollment
	BoxID      string
	Holder     string
	Generation uint64
}

// A marker can prove a different holder even when the launch record no
// longer agrees with it. An empty marker or launch alone proves no change.
func (t triggerListenerTarget) check(boxID string, state boxstate.RuntimeState, holder string, launch recipeLaunch) error {
	switch {
	case boxID != "" && t.BoxID != boxID,
		state == boxstate.RuntimeStopped || state == boxstate.RuntimeMissing,
		holder != "" && t.Holder != "" && t.Holder != holder:
		return recipe.ErrListenerTargetChanged
	case boxID == "" || state != boxstate.RuntimeRunning || t.Holder == "" || launch.Holder == "":
		return controller.TriggerSessionUnverified
	case t.Holder != launch.Holder || t.Generation != launch.Generation:
		return recipe.ErrListenerTargetChanged
	default:
		return nil
	}
}

// triggerClientResult is a private completion; command streams never supply
// its Activity data.
type triggerClientResult struct {
	Exit          int
	Outcome       string
	Step          string
	LiteralReason string
	Refusal       controller.TriggerRefusal
}

func (r triggerClientResult) publicOutcome() controller.TriggerOutcome {
	return controller.TriggerOutcome{Recipe: r.Outcome, Step: r.Step, LiteralReason: r.LiteralReason, Refusal: r.Refusal}
}

const triggerRefusalLogKey = "saved_trigger_refusal"

func triggerWorkerRefusal(p controller.Principal, err error) (slog.Attr, bool) {
	var confirmation recreateConfirmationRefusal
	if !p.Trigger() {
		return slog.Attr{}, false
	}
	refusal := controller.TriggerRefusalFrom(err)
	if errors.As(err, &confirmation) {
		refusal = controller.TriggerRecreateConfirmation
	}
	return slog.String(triggerRefusalLogKey, string(refusal)), refusal != ""
}

type recreateConfirmationRefusal struct{}

func (recreateConfirmationRefusal) Error() string {
	return "recreate not confirmed; nothing changed (answer y at the prompt, or rerun with --force)"
}

func (c *triggerClient) setRecipeResult(res recipe.Result) {
	c.resultMu.Lock()
	defer c.resultMu.Unlock()
	c.result.Outcome = res.Outcome
	c.result.Step = res.Step
	c.result.LiteralReason = res.PublicStopReason()
}

func (c *triggerClient) setRefusal(refusal controller.TriggerRefusal) {
	if refusal.Known() {
		c.resultMu.Lock()
		c.result.Refusal = refusal
		c.resultMu.Unlock()
	}
}

func (c *triggerClient) completion(status int) triggerClientResult {
	c.resultMu.Lock()
	defer c.resultMu.Unlock()
	result := c.result
	result.Exit = status
	return result
}

type triggerRefusalRecords struct {
	client *triggerClient
	next   controller.LogSink
}

func (t triggerRefusalRecords) Handle(ctx context.Context, record slog.Record) error {
	record.Attrs(func(attr slog.Attr) bool {
		if attr.Key == triggerRefusalLogKey && attr.Value.Kind() == slog.KindString {
			t.client.setRefusal(controller.TriggerRefusal(attr.Value.String()))
			return false
		}
		return true
	})
	if t.next != nil {
		return t.next.Handle(ctx, record)
	}
	return nil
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
			streams.Log = triggerRefusalRecords{client: c, next: streams.Log}
			err = controller.Call(ctx, conn, hello, req, streams)
			var exit *controller.ExitError
			if errors.As(err, &exit) {
				c.setRefusal(exit.TriggerRefusal)
			}
			return err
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
