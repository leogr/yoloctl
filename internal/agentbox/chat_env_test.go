package agentbox

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/managedchat"
)

func TestChatDiscoveryReachesConfinedChildAndPreservesAccountInjection(t *testing.T) {
	c := &Config{}
	p := &managedchat.Projection{RoomID: NewIdentity(), MemberID: NewIdentity()}
	opts := container.RunOptions{Env: []string{openshellUserEnvironment + `={"AGENT_KEY":"private-fixture"}`, "YOLOCTL_HOST_UID=1000"}}
	if err := addChatEnvironment(c, &opts, p); err != nil {
		t.Fatal(err)
	}
	var env map[string]string
	if err := json.Unmarshal([]byte(strings.TrimPrefix(opts.Env[0], openshellUserEnvironment+"=")), &env); err != nil {
		t.Fatal(err)
	}
	if env["AGENT_KEY"] != "private-fixture" || env["YOLOCTL_CHAT_CONFIG"] != managedchat.IdentityMount+"/client.toml" || env["YOLOCTL_CHAT_ROOM"] != p.RoomID || len(opts.Env) != 2 {
		t.Fatal("missing confined discovery or changed account injection")
	}
	// Neither declaration env nor a secret-injection alias can replace the
	// controller's discovery identity or redirect it to another leaf.
	c.Env = map[string]EnvVar{"YOLOCTL_CHAT_CONFIG": {Literal: "/elsewhere"}}
	if addChatEnvironment(c, &container.RunOptions{}, p) == nil {
		t.Fatal("declaration overrode chat discovery")
	}
	c.Env = nil
	for _, key := range []string{"YOLOCTL_CHAT_ROOM", "AIRC_UPLOAD_BACKEND"} {
		bad := container.RunOptions{Env: []string{openshellUserEnvironment + `={"` + key + `":"private-fixture"}`}}
		if err := addChatEnvironment(c, &bad, p); err == nil || strings.Contains(err.Error(), "private-fixture") {
			t.Fatalf("injection for %s accepted or disclosed", key)
		}
	}
}

// Every participant uploads through the VM service: no server box is named.
func TestChatUploadEnvironmentUsesTheVMService(t *testing.T) {
	cfg := &Config{Space: "work"}
	projection := &managedchat.Projection{RoomID: NewIdentity(), MemberID: NewIdentity()}
	var opts container.RunOptions
	if err := addChatEnvironment(cfg, &opts, projection); err != nil {
		t.Fatal(err)
	}
	env := childEnvironment(t, opts)
	if env["AIRC_UPLOAD_BACKEND"] != "vm-service" || env["AIRC_UPLOAD_SPACE"] != cfg.Space {
		t.Fatal("backend or space is missing from the child environment")
	}
	for _, key := range []string{"AIRC_UPLOAD_SERVER_BOX", "AIRC_UPLOAD_SERVER_STATE", "TMPDIR", "SQLITE_TMPDIR"} {
		if _, exists := env[key]; exists {
			t.Fatalf("participant environment names %s", key)
		}
	}
}

func TestChatServerProjectionCannotBecomeAnotherWorkload(t *testing.T) {
	reserved := managedchat.Box{Name: "chat", ID: NewIdentity()}
	c := Config{Name: reserved.Name, ID: reserved.ID, Space: "work", Agent: "none", Account: "none", Image: agentboximage.RefAgentbox, Workdir: NewEphemeralWorkdir("chat"), Features: []string{"yolo.chat.skill"}, SessionCommand: ChatServerCommand()}
	if err := ValidateChatServer(&c, reserved); err != nil {
		t.Fatal(err)
	}
	if family, err := c.DeclaredHelperFamily(); err != nil || family != "rust" || c.OpenShellHelper != nil {
		t.Fatalf("reserved server allocation: %q, %v", family, err)
	}
	for name, change := range map[string]func(*Config){
		"foreign image":        func(c *Config) { c.Image = "unrelated/server:1" },
		"agent":                func(c *Config) { c.Agent = "codex"; c.Account = "shared" },
		"operator":             func(c *Config) { c.Capabilities = []string{"yolo.space.operator"} },
		"explicit helper":      func(c *Config) { h := HelperFamily("rust"); c.OpenShellHelper = &h },
		"different executable": func(c *Config) { c.SessionCommand = []string{"sh"} },
		"host workdir": func(c *Config) {
			c.Workdir = Workdir{Mode: WorkdirModeHost, Source: "/home/project", Canonical: "/home/project"}
		},
		"foreign ID": func(c *Config) { c.ID = NewIdentity() },
	} {
		t.Run(name, func(t *testing.T) {
			copy := c
			change(&copy)
			if ValidateChatServer(&copy, reserved) == nil {
				t.Fatal("server authority granted to a different workload")
			}
		})
	}
}

func childEnvironment(t *testing.T, opts container.RunOptions) map[string]string {
	t.Helper()
	var env map[string]string
	for _, kv := range opts.Env {
		if raw, ok := strings.CutPrefix(kv, openshellUserEnvironment+"="); ok {
			if env != nil || json.Unmarshal([]byte(raw), &env) != nil {
				t.Fatalf("invalid child environment: %v", opts.Env)
			}
		}
	}
	return env
}

// The fix leaves the reserved server's launch literal, and so every existing
// declaration's validation, exactly as before.
func TestChatServerCommandIsUnchanged(t *testing.T) {
	want := []string{"/bin/sh", "-c", "umask 077; exec /usr/local/bin/aircd serve --config " + managedchat.ServerConfigMount + "/server.toml"}
	if got := ChatServerCommand(); len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("ChatServerCommand = %q", got)
	}
}
