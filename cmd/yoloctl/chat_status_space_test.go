package main

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/spf13/cobra"
)

// Without a room, chat status names the command for the space it read, not for
// the default one. An operator box must also name the person, or the creation is
// refused. The JSON output has no advice.
func TestChatStatusWithoutRoomNamesTheReadSpace(t *testing.T) {
	saved := controllerTargetForCommand
	t.Cleanup(func() { controllerTargetForCommand = saved })
	want, err := json.Marshal(managedchat.Status{})
	if err != nil {
		t.Fatal(err)
	}
	operator := false
	controllerTargetForCommand = func(_ context.Context, cmd *cobra.Command) (controllerTarget, error) {
		space := "selected"
		if f := cmd.Flag("space"); f != nil && f.Changed {
			space = f.Value.String()
		}
		return controllerTarget{Space: space, Operator: operator, Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
			if req.Method != "chat.status" || req.Space != space {
				t.Errorf("request %s for space %q, want chat.status for %q", req.Method, req.Space, space)
			}
			_, err := streams.Out.Write(want)
			return err
		}}, nil
	}
	for _, tc := range []struct {
		name     string
		args     []string
		operator bool
		want     string
	}{
		{"another space", []string{"status", "--space", "other"}, false, "No managed room. Create it with: yoloctl chat ensure --space other\n"},
		{"selected space", []string{"status"}, false, "No managed room. Create it with: yoloctl chat ensure --space selected\n"},
		{"operator box", []string{"status"}, true, "No managed room. Create it with: yoloctl chat ensure --human NAME --space selected\n"},
		{"operator box, json", []string{"status", "--json"}, true, string(want) + "\n"},
		{"json", []string{"status", "--space", "other", "--json"}, false, string(want) + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			operator = tc.operator
			cmd := newChatCmd()
			if cmd.Flag("space") == nil {
				cmd.PersistentFlags().String("space", "", "")
			}
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetArgs(tc.args)
			if err := cmd.ExecuteContext(t.Context()); err != nil || out.String() != tc.want {
				t.Fatalf("got %q, error %v; want %q", out.String(), err, tc.want)
			}
		})
	}
}
