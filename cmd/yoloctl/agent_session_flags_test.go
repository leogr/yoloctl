package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/spf13/cobra"
)

func TestSessionFlagContract(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, tc := range []struct {
		cmd          func() *cobra.Command
		save, launch bool
	}{
		{newAgentboxCreateCmd, true, true},
		{newAgentboxCopyCmd, true, true},
		{newAgentboxSetCmd, true, false},
		{newAgentboxStartCmd, false, true},
		{newAgentboxUseCmd, false, true},
		{newAgentboxRestartCmd, false, true},
		{newAgentboxAttachCmd, false, true},
		{newAgentboxRecreateCmd, false, true},
	} {
		t.Run(tc.cmd().Name(), func(t *testing.T) {
			saved, launch := "--agent-session-default", "--agent-session"
			for _, value := range []string{"keep", "new", "unmanaged"} {
				cmd := tc.cmd()
				var args []string
				if tc.save {
					args = append(args, saved+"="+value, saved, value)
				}
				if tc.launch {
					args = append(args, launch, value, launch+"="+value)
				}
				if err := cmd.ParseFlags(args); err != nil {
					t.Fatal(err)
				}
				if tc.launch && launchOptions(cmd).Override != value {
					t.Fatal("lost override")
				}
				if tc.save && cmd.Flags().Lookup(sessionDefaultFlag).Value.String() != value {
					t.Fatal("lost default")
				}
			}
			check := func(args []string, want string) {
				t.Helper()
				err := tc.cmd().ParseFlags(args)
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("%v: %v, want %s", args, err, want)
				}
			}
			if tc.launch {
				check([]string{launch + "=new", launch, "keep"}, "Choose one --agent-session value for this launch.")
				check([]string{launch + "="}, "Invalid --agent-session")
				check([]string{launch, "manual"}, "--agent-session=unmanaged")
				check([]string{"--new-session"}, "--new-session was removed. Use --agent-session=new for one launch.")
				check([]string{"--new-session=false"}, "--new-session was removed. Omit it to use the saved setting.")
			} else {
				check([]string{launch, "new"}, "box set saves a default. Use --agent-session-default=VALUE for future launches or yoloctl box restart BOX --agent-session=VALUE for one launch. Restart interrupts work and clears tmpfs contents.")
				check([]string{"--new-session"}, "box set saves a default. Use --agent-session-default=new for future launches or yoloctl box restart BOX --agent-session=new for one launch. Restart interrupts work and clears tmpfs contents.")
				check([]string{"--new-session=false"}, "--new-session was removed. Omit it from box set.")
			}
			if tc.save {
				check([]string{saved + "=", saved, "keep"}, "Choose one --agent-session-default value to save.")
				check([]string{"--agent-session-resume=never"}, "--agent-session-resume was removed. Use --agent-session-default=keep for last, --agent-session-default=new for never or --agent-session-default=unmanaged for manual. Use --agent-session-default= to clear the setting.")
				if err := tc.cmd().ParseFlags([]string{saved + "=", saved + "="}); err != nil {
					t.Fatal(err)
				}
			} else {
				check([]string{saved + "=new"}, "Use --agent-session for one launch. To save a default, use yoloctl box set BOX --agent-session-default=VALUE.")
				check([]string{"--agent-session-resume=never"}, "--agent-session-resume was removed. Use yoloctl box set BOX --agent-session-default=keep for last, --agent-session-default=new for never or --agent-session-default=unmanaged for manual.")
			}
			cmd := tc.cmd()
			if err := cmd.ParseFlags([]string{"--", launch, "new", "--new-session"}); err != nil || launchOptions(cmd).Override != "" {
				t.Fatalf("parsed trailing args: %v", err)
			}
		})
	}
}

// OpenCode reads what follows a # sign as an effort, so a model with one is
// refused when it is saved and before a launch that would send it. The other
// agents keep theirs.
func TestOpenCodeModelRefusesAHash(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	const (
		hash   = "OpenCode needs a model in the form provider/model without a # sign. Use a key from the OpenCode picker."
		bare   = "OpenCode needs a model in the form provider/model. Include both the provider and the model name."
		stored = "Box coder needs an OpenCode model in the form provider/model without a # sign. Run yoloctl box set coder --space work --model=PROVIDER/MODEL with the provider and model you want."
		old    = "Box coder needs a model in the form provider/model. Run yoloctl box set coder --space work --model=PROVIDER/MODEL with the provider and model you want."
	)
	for _, tc := range []struct{ model, save, launch string }{
		{"p/m#fast", hash, stored}, {"p#/m", hash, stored}, {"#", hash, stored}, {"opus#fast", hash, stored},
		{"opus", bare, old}, {"p/team/m", "", ""},
	} {
		cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: "opencode", Account: "main", Model: tc.model}
		for _, saved := range []string{"keep", "new", "unmanaged"} {
			cfg.AgentSession = &agentbox.AgentSession{Default: saved}
			if err := validateSessionSettings(cfg, true, true); fmt.Sprint(err) != cmp.Or(tc.save, "<nil>") {
				t.Fatalf("save %q with %s: %v", tc.model, saved, err)
			}
			for _, override := range []string{"", "keep", "new", "unmanaged"} {
				want := tc.launch
				if cmp.Or(override, saved) == "unmanaged" {
					want = ""
				}
				if _, _, err := trackingForLaunch(cfg, sessionStartOptions{Override: override}); fmt.Sprint(err) != cmp.Or(want, "<nil>") {
					t.Fatalf("launch %q with %s/%s: %v", tc.model, saved, override, err)
				}
			}
		}
		if got := cfg.ModelNotice(agentprofile.ModelOpenCode); got != tc.launch || cfg.Model != tc.model {
			t.Fatalf("stored %q: %q", tc.model, got)
		}
	}
	if err := agentbox.ValidateModelProvider(agentprofile.ModelPi, "p/m#fast"); err != nil {
		t.Fatalf("Pi: %v", err)
	}
}

func TestSessionProviderAdmission(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, adapter := range []agentprofile.ModelAdapter{agentprofile.ModelPi, agentprofile.ModelOpenCode} {
		for _, model := range []string{"/x", "provider/", "bare"} {
			if agentbox.ValidateModelProvider(adapter, model) == nil {
				t.Fatalf("accepted %q", model)
			}
		}
		for _, model := range []string{"", "GitHub/Foo/Bar"} {
			if err := agentbox.ValidateModelProvider(adapter, model); err != nil {
				t.Fatal(err)
			}
		}
	}
	cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: "pi", Account: "main", Model: "opus"}
	if err := validateSessionSettings(cfg, true, true); err == nil || err.Error() != fmt.Sprintf("%s needs a model in the form provider/model. Include both the provider and the model name.", "Pi") {
		t.Fatalf("save: %v", err)
	}
	if err := validateAgentSessionPolicy(cfg); err != nil {
		t.Fatal(err)
	}
	for _, saved := range []string{"keep", "new", "unmanaged"} {
		cfg.AgentSession = &agentbox.AgentSession{Default: saved}
		for _, override := range []string{"", "keep", "new", "unmanaged"} {
			opts := sessionStartOptions{Override: override}
			tracking, policy, err := trackingForLaunch(cfg, opts)
			if override == "unmanaged" || override == "" && saved == "unmanaged" {
				if err != nil || tracking != nil || policy.Policy != agentsession.PolicyUnmanaged {
					t.Fatalf("%s/%s: %v %v", saved, override, policy, err)
				}
			} else if err == nil || err.Error() != fmt.Sprintf("Box %s needs a model in the form provider/model. Run yoloctl box set %s --space %s --model=PROVIDER/MODEL with the provider and model you want.", "coder", "coder", "work") {
				t.Fatalf("%s/%s: %v", saved, override, err)
			}
			if cfg.Model != "opus" || cfg.SessionDefault() != saved {
				t.Fatal("launch changed saved values")
			}
		}
	}
	if _, err := applySetOptions(cfg, setOptions{}); err == nil {
		t.Fatal("accepted invalid unchanged model")
	}
	model := ""
	if changed, err := applySetOptions(cfg, setOptions{Model: &model}); err != nil || !changed || cfg.Model != "" {
		t.Fatalf("clear: %v %v", changed, err)
	}
}

func TestSessionRestartSchemaOne(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(fmt.Sprint(explicit), func(t *testing.T) {
			offer, restarted, out := sessionOfferFixture(t, true, "y\n")
			offer.chatServer = func(context.Context) (string, error) { t.Fatal("read chat before conversion"); return "", nil }
			inventory := offer.inventory
			offer.inventory = func(ctx context.Context) ([]boxstate.Box, error) {
				boxes, err := inventory(ctx)
				boxes[1].Reasons = []boxstate.Reason{{Code: boxstate.ReasonSchemaOne}}
				return boxes, err
			}
			err := offerSessionRestarts(t.Context(), "work", *offer, explicit)
			if (err != nil) != explicit || len(*restarted) != 0 || strings.Count(out.String()+fmt.Sprint(err), fmt.Sprintf("One or more boxes use schema_version 1. Run yoloctl space upgrade %s on the host before starting or restarting boxes.", "work")) != 1 {
				t.Fatalf("err=%v restarted=%v out=%s", err, *restarted, out)
			}
			out.Reset()
			recreationAdvice(t.Context(), "work", *offer)
			if strings.Count(out.String(), fmt.Sprintf("One or more boxes use schema_version 1. Run yoloctl space upgrade %s on the host before starting or restarting boxes.", "work")) != 1 || strings.Contains(out.String(), "box start") {
				t.Fatal(out.String())
			}
		})
	}
}

func TestSessionRestartSkipsBlockedModel(t *testing.T) {
	remedy := fmt.Sprintf("Box %s needs a model in the form provider/model. Run yoloctl box set %s --space %s --model=PROVIDER/MODEL with the provider and model you want.", "alpha", "alpha", "work")
	for _, level := range []prettylog.Verbosity{prettylog.Normal, prettylog.Quiet, prettylog.Errors} {
		for _, mode := range []string{"offer", "explicit", "all", "recheck", "unmanaged"} {
			t.Run(fmt.Sprintf("%s/verbosity=%d", mode, level), func(t *testing.T) {
				offer, restarted, out := sessionOfferFixture(t, false, "")
				logger := prettylog.New(out, prettylog.Options{Format: prettylog.FormatPlain, Verbosity: level})
				restore := logging.SetLogger(logger)
				t.Cleanup(func() { _ = logger.Close(); restore() })
				inventory := offer.inventory
				calls := 0
				offer.inventory = func(ctx context.Context) ([]boxstate.Box, error) {
					calls++
					boxes, err := inventory(ctx)
					if mode == "recheck" && calls == 1 {
						return boxes, err
					}
					boxes[0].Config = &agentbox.Config{Name: "alpha", Space: "work", Agent: "pi", Model: "opus"}
					boxes[0].ModelNotice = storedModelNotice(boxes[0].Config)
					if mode == "unmanaged" {
						boxes[0].Config.AgentSession = &agentbox.AgentSession{Default: "unmanaged"}
					}
					if mode == "all" {
						return boxes[:1], err
					}
					return boxes, err
				}
				err := offerSessionRestarts(t.Context(), "work", *offer, mode != "offer")
				wantErr := mode != "offer" && mode != "unmanaged"
				if (err != nil) != wantErr {
					t.Fatalf("err=%v out=%s", err, out)
				}
				want := "gamma 13@g"
				if mode == "all" || mode == "offer" {
					want = ""
				}
				if mode == "unmanaged" {
					want = "alpha 11@a,gamma 13@g"
				}
				count := 1
				if mode == "unmanaged" || mode == "offer" && level == prettylog.Errors {
					count = 0
				}
				if strings.Count(out.String()+fmt.Sprint(err), remedy) != count {
					t.Fatalf("want %d remedies, got %s, error %v", count, out, err)
				}
				if strings.Join(*restarted, ",") != want || strings.Contains(out.String(), "box restart alpha") {
					t.Fatalf("restarted=%v out=%s", *restarted, out)
				}
			})
		}
	}
}

func TestRecreationAdvice(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(fmt.Sprint(failed), func(t *testing.T) {
			offer, _, out := sessionOfferFixture(t, false, "")
			want := fmt.Sprintf("If an upgrade or import told you to correct a box's model, do that first. Then start each box by name with yoloctl box start BOX --space %s", "work")
			if failed {
				offer.inventory = func(context.Context) ([]boxstate.Box, error) { return nil, errors.New("offline") }
				want = fmt.Sprintf("Could not check the box declarations (%s). Run yoloctl box list --space %s on the host.", "offline", "work")
			}
			recreationAdvice(t.Context(), "work", *offer)
			if strings.Count(out.String(), want) != 1 {
				t.Fatal(out.String())
			}
		})
	}
}
