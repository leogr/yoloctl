package agentbox

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/managedchat"
)

func TestNativeChatAccountInjectionRetainsDiscoveryPrivately(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	c, current, release := nativeContainerPlanFixture(t)
	c.Agent, c.Account = "claude", account.Default
	c.Env = map[string]EnvVar{openshellUserEnvironment: {Literal: `{"LITERAL_ONLY":"not-selected"}`}}
	acct := account.New(c.Space, c.Account)
	acct.SetSecret("ANTHROPIC_API_KEY", "private-account-fixture")
	if err := acct.Save(); err != nil {
		t.Fatal(err)
	}
	policy, err := ComposePolicy(c)
	if err != nil {
		t.Fatal(err)
	}
	options, plan, err := planNativeContainer(c, c.Image, current, release, strings.Repeat("d", 32), policy)
	if err != nil {
		t.Fatal(err)
	}
	c.chat = &managedchat.Projection{RoomID: NewIdentity(), MemberID: NewIdentity()}
	if err := addChatEnvironment(c, &options, c.chat); err != nil {
		t.Fatal(err)
	}
	if err := plan.retainChatEnvironment(c); err != nil {
		t.Fatal(err)
	}
	input, err := plan.bootstrapForCreated(createdNativePlanDetails(options))
	if err != nil {
		t.Fatal(err)
	}
	want := childEnvironment(t, options)
	delete(want, "LITERAL_ONLY") // account overrides still replace arbitrary literal/image maps
	want["ANTHROPIC_API_KEY"] = "private-account-fixture"
	want["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] = "1"
	want["FORCE_AUTOUPDATE_PLUGINS"] = "1"
	if !maps.Equal(input.Environment, want) {
		t.Fatal("private bootstrap did not preserve the chat keys, account injection and workload defaults")
	}
	if input.Environment["AIRC_UPLOAD_BACKEND"] != "vm-service" || input.Environment["AIRC_UPLOAD_SPACE"] != c.Space {
		t.Fatal("private bootstrap did not deliver the upload discovery keys")
	}
	for _, key := range []string{"AIRC_UPLOAD_SERVER_STATE", "AIRC_UPLOAD_SERVER_BOX"} {
		if _, exists := input.Environment[key]; exists {
			t.Fatalf("private bootstrap projected %s", key)
		}
	}
	for _, exposed := range []string{strings.Join(options.Env, "\n"), strings.Join(options.Command, "\n"), fmt.Sprint(options.Labels), fmt.Sprintf("%v %#v", plan, plan)} {
		if strings.Contains(exposed, "private-account-fixture") {
			t.Fatal("account value escaped its private bootstrap")
		}
	}
}

func TestNativeChatEnvironmentKeepsNonInjectedAndDormantSelection(t *testing.T) {
	c := &Config{chat: &managedchat.Projection{RoomID: NewIdentity(), MemberID: NewIdentity()}}
	var options container.RunOptions
	if err := addChatEnvironment(c, &options, c.chat); err != nil {
		t.Fatal(err)
	}
	plan := nativeContainerPlan{}
	before := strings.Join(options.Env, "\n")
	if err := plan.retainChatEnvironment(c); err != nil || plan.privateEnv != "" || strings.Join(options.Env, "\n") != before {
		t.Fatal("noninjected inspected-envelope fallback changed", err)
	}
	plan = nativeContainerPlan{privateEnv: `{"AGENT_KEY":"private"}`}
	if err := plan.retainChatEnvironment(&Config{}); err != nil || plan.privateEnv != `{"AGENT_KEY":"private"}` {
		t.Fatal("dormant chat changed private account selection", err)
	}
}

func TestNativeChatEnvironmentRefusesReservedAccountCollisionWithoutDisclosure(t *testing.T) {
	for _, key := range []string{"YOLOCTL_CHAT_CONFIG", "YOLOCTL_CHAT_ROOM", "YOLOCTL_CHAT_ACCOUNT", "AIRC_UPLOAD_BACKEND", "AIRC_UPLOAD_SPACE"} {
		t.Run(key, func(t *testing.T) {
			raw, _ := json.Marshal(map[string]string{key: "private-collision-fixture"})
			plan := nativeContainerPlan{privateEnv: string(raw)}
			before := plan.privateEnv
			c := &Config{chat: &managedchat.Projection{RoomID: NewIdentity(), MemberID: NewIdentity()}}
			err := plan.retainChatEnvironment(c)
			if err == nil || strings.Contains(err.Error(), "private-collision-fixture") || plan.privateEnv != before {
				t.Fatal("collision accepted/disclosed or partial bootstrap retained", err)
			}
		})
	}
	for _, raw := range []string{"null", `{"KEY":null}`, "{", strings.Repeat("x", (1<<20)+1)} {
		if _, err := nativeChatEnvironmentMap(raw); err == nil {
			t.Fatal("invalid private map accepted")
		}
	}
}

func TestNativeChatEnvironmentRetainsOnlyProjectedPublicKeys(t *testing.T) {
	plan := nativeContainerPlan{privateEnv: `{"KEY":"private"}`}
	c := &Config{Space: "work", chat: &managedchat.Projection{RoomID: NewIdentity(), MemberID: NewIdentity()}}
	if err := plan.retainChatEnvironment(c); err != nil {
		t.Fatal(err)
	}
	got, err := nativeChatEnvironmentMap(plan.privateEnv)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"KEY":                 "private",
		"YOLOCTL_CHAT_CONFIG": managedchat.IdentityMount + "/client.toml",
		"YOLOCTL_CHAT_ROOM":   c.chat.RoomID,
		"AIRC_UPLOAD_BACKEND": "vm-service",
		"AIRC_UPLOAD_SPACE":   "work",
	}
	want["YOLOCTL_CHAT_ACCOUNT"], _ = managedchat.AuthAccount(c.chat.MemberID)
	if !maps.Equal(got, want) {
		t.Fatal("private/public projection differs")
	}
}
