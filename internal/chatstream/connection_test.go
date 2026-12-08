package chatstream

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

// clientLaunchEnv names the chat-client-launch build that these tests run;
// make test-chat-client-launch sets it.
const clientLaunchEnv = "YOLOCTL_TEST_CHAT_CLIENT_LAUNCH"

// clientLauncher is that build's path.
func clientLauncher(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the launcher's inherited /proc/self/fd descriptor is Linux-only")
	}
	program := os.Getenv(clientLaunchEnv)
	if program == "" {
		t.Skip("set " + clientLaunchEnv + " to a chat-client-launch build, as make test-chat-client-launch does")
	}
	return program
}

// reportingAIRC is a fake AIRC that reports its argv, the inherited config
// and that config's link count.
func reportingAIRC(t *testing.T) string {
	t.Helper()
	fake := filepath.Join(t.TempDir(), "airc")
	script := "#!/bin/sh\nprintf 'argv=%s\\n' \"$*\"\nprintf 'links=%s\\n' \"$(stat -L -c %h \"$2\")\"\ncat \"$2\"\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return fake
}

func run(argv []string, dir string) (stdout, stderr string, err error) {
	var out, errs bytes.Buffer
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = &out, &errs
	err = cmd.Run()
	return out.String(), errs.String(), err
}

func launcherMode(t *testing.T, program, published, nick string, takeOver bool) (stdout, stderr string, err error) {
	t.Helper()
	return run(ClientArgv(program, reportingAIRC(t), published, nick, takeOver, false), "")
}

func TestClientLauncherReplacesOnlyTheNicknameInAnAnonymousCopy(t *testing.T) {
	program := clientLauncher(t)
	dir := t.TempDir()
	// The exact go-toml shape the renderer publishes; the token file is
	// deliberately absent, so the launcher never needs to read it.
	raw, err := toml.Marshal(struct {
		Unix         string   `toml:"unix"`
		ArtifactUnix string   `toml:"artifact_unix"`
		Account      string   `toml:"account"`
		Nick         string   `toml:"nick"`
		TokenFile    string   `toml:"token_file"`
		Channels     []string `toml:"channels"`
	}{"/run/yoloctl/chat/endpoint/irc.sock", "endpoint/artifacts.sock", "mhumanaccount", "leogr", "token", []string{"#space"}})
	if err != nil {
		t.Fatal(err)
	}
	published := filepath.Join(dir, "client.toml")
	if err := os.WriteFile(published, raw, 0o400); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err := launcherMode(t, program, published, "leogr-ab2cd", false)
	if err != nil {
		t.Fatalf("launcher failed: %v: %s", err, stderr)
	}
	head, config, _ := strings.Cut(stdout, "\n")
	links, config, _ := strings.Cut(config, "\n")
	if !strings.HasPrefix(head, "argv=--config /proc/self/fd/") || !strings.HasSuffix(head, " --jsonl 2") {
		t.Fatalf("unexpected AIRC argv: %q", head)
	}
	if links != "links=0" {
		t.Fatalf("the private config must be an unlinked anonymous file: %q", links)
	}
	var derived map[string]any
	if err := toml.Unmarshal([]byte(config), &derived); err != nil {
		t.Fatalf("derived config is not TOML: %v", err)
	}
	want := map[string]any{"unix": "/run/yoloctl/chat/endpoint/irc.sock", "artifact_unix": filepath.Join(dir, "endpoint/artifacts.sock"),
		"account": "mhumanaccount", "nick": "leogr-ab2cd", "token_file": filepath.Join(dir, "token"), "channels": []any{"#space"}}
	if len(derived) != len(want) {
		t.Fatalf("derived config fields = %v", derived)
	}
	for key, value := range want {
		if got, ok := derived[key]; !ok || !equalValue(got, value) {
			t.Fatalf("%s = %v, want %v", key, derived[key], value)
		}
	}
	if after, _ := os.ReadFile(published); !bytes.Equal(after, raw) {
		t.Fatal("the published config changed")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("the launcher left files beside the published config: %v", entries)
	}
}

func equalValue(a, b any) bool {
	as, aok := a.([]any)
	bs, bok := b.([]any)
	if aok || bok {
		if !aok || !bok || len(as) != len(bs) {
			return false
		}
		for i := range as {
			if as[i] != bs[i] {
				return false
			}
		}
		return true
	}
	return a == b
}

const refusalMarker = "secretmarker"

const refusalValid = "unix = '/run/irc.sock'\naccount = 'm" + refusalMarker + "'\nnick = 'leogr'\ntoken_file = 'token'\nchannels = ['#space']\n"

// refusals are published files and nicknames the launcher refuses before
// AIRC starts, each with its one reason line.
var refusals = []struct {
	name, config, nick, link, reason string
}{
	{name: "unknown-field", config: refusalValid + "tls = false\n", nick: "leogr-ab2cd", reason: "the published file has unexpected fields"},
	{name: "missing-token-file", config: strings.Replace(refusalValid, "token_file = 'token'\n", "", 1), nick: "leogr-ab2cd", reason: "the published file has unexpected fields"},
	{name: "non-string", config: strings.Replace(refusalValid, "nick = 'leogr'", "nick = 7", 1), nick: "leogr-ab2cd", reason: "the published file has an unexpected nick"},
	{name: "control-byte", config: strings.Replace(refusalValid, "'token'", "\"tok\\u0007en\"", 1), nick: "leogr-ab2cd", reason: "the published file has an unexpected token_file"},
	{name: "non-ascii", config: strings.Replace(refusalValid, "'token'", "'tokén'", 1), nick: "leogr-ab2cd", reason: "the published file has an unexpected token_file"},
	{name: "empty-value", config: strings.Replace(refusalValid, "'token'", "''", 1), nick: "leogr-ab2cd", reason: "the published file has an unexpected token_file"},
	{name: "channel-string", config: strings.Replace(refusalValid, "['#space']", "'#space'", 1), nick: "leogr-ab2cd", reason: "the published file has an unexpected channels"},
	{name: "invalid-toml", config: refusalValid + "= " + refusalMarker + "\n", nick: "leogr-ab2cd", reason: "the published file is not valid TOML"},
	{name: "not-utf8", config: refusalValid + "# \xff" + refusalMarker + "\n", nick: "leogr-ab2cd", reason: "the published file is not valid TOML"},
	{name: "oversized", config: refusalValid + "#" + strings.Repeat(refusalMarker, 8<<10) + "\n", nick: "leogr-ab2cd", reason: "the published file exceeds its bound"},
	{name: "symlink", config: refusalValid, nick: "leogr-ab2cd", link: "client.toml", reason: "the published file is unavailable"},
	{name: "bad-nick", config: refusalValid, nick: "1" + refusalMarker, reason: "invalid connection nickname"},
	{name: "space-nick", config: refusalValid, nick: "leo gr", reason: "invalid connection nickname"},
	{name: "long-nick", config: refusalValid, nick: strings.Repeat("a", 25), reason: "invalid connection nickname"},
	// Only the launcher's take-over mode may enable regain.
	{name: "published-regain", config: refusalValid + "regain = true\n", nick: "leogr", reason: "the published file has unexpected fields"},
}

// refusalFixture writes one refusal case and returns its published path.
func refusalFixture(t *testing.T, config, link string) string {
	t.Helper()
	dir := t.TempDir()
	published := filepath.Join(dir, "client.toml")
	target := published
	if link != "" {
		target = filepath.Join(dir, "real.toml")
		if err := os.Symlink(target, published); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(target, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return published
}

func TestClientLauncherRefusesWithoutRevealingConfig(t *testing.T) {
	program := clientLauncher(t)
	for _, tc := range refusals {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, err := launcherMode(t, program, refusalFixture(t, tc.config, tc.link), tc.nick, false)
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.ExitCode() != 2 || stdout != "" {
				t.Fatalf("launcher must refuse before starting AIRC: err=%v stdout=%q stderr=%q", err, stdout, stderr)
			}
			if stderr != "managed chat client configuration: "+tc.reason+"\n" || strings.Contains(stderr, refusalMarker) {
				t.Fatalf("refusal must be one fixed line without configuration bytes: %q", stderr)
			}
		})
	}
}

// Regain is added only to the private copy, only in take-over mode; any other
// mode is refused before AIRC starts.
func TestClientLauncherEnablesRegainOnlyForTakeOver(t *testing.T) {
	program := clientLauncher(t)
	published := filepath.Join(t.TempDir(), "client.toml")
	const config = "unix = '/run/irc.sock'\naccount = 'mhuman'\nnick = 'leogr'\ntoken_file = 'token'\nchannels = ['#space']\n"
	if err := os.WriteFile(published, []byte(config), 0o400); err != nil {
		t.Fatal(err)
	}
	for _, takeOver := range []bool{false, true} {
		stdout, stderr, err := launcherMode(t, program, published, "leogr", takeOver)
		if err != nil {
			t.Fatalf("take-over=%v: %v: %s", takeOver, err, stderr)
		}
		_, derived, _ := strings.Cut(stdout, "\nlinks=0\n")
		var fields map[string]any
		if err := toml.Unmarshal([]byte(derived), &fields); err != nil {
			t.Fatalf("derived config is not TOML: %v: %q", err, derived)
		}
		if regain, ok := fields["regain"]; takeOver != ok || ok && regain != true || fields["nick"] != "leogr" {
			t.Fatalf("take-over=%v derived %v", takeOver, fields)
		}
	}
	argv := ClientArgv(program, "/nonexistent/airc", published, "leogr", true, false)
	argv[len(argv)-1] = "regain"
	_, stderr, err := run(argv, "")
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 2 || stderr != "managed chat client configuration: invalid connection mode\n" {
		t.Fatalf("an unknown mode must be refused: %v %q", err, stderr)
	}
}

// The program keeps the product behaviour of the Python launcher it replaced.
// Every launch here gave the same exit code, output and error text from both,
// byte for byte, before that launcher was removed; those results are fixed
// here. The output is the fake client's argv, the private copy's link count
// and the copy itself; dir, the base of every path, reads DIR.
func TestClientLauncherParity(t *testing.T) {
	program := clientLauncher(t)
	fd := regexp.MustCompile(`/proc/self/fd/[0-9]+`)
	type launch struct {
		config, nick, link string
		relative           bool // the published path is relative to the working directory
		takeOver, system   bool
		args               []string // replaces the arguments after the program
		out, reason        string   // a started client's output, or the refusal's reason
	}
	const (
		started = "argv=--config /proc/self/fd/N --jsonl 2\nlinks=0\n"
		system  = "argv=--config /proc/self/fd/N --jsonl 2 --system-messages\nlinks=0\n"
		regain  = "regain = true\n"
	)
	full := "unix = '/run/irc.sock'\nartifact_unix = 'endpoint/artifacts.sock'\naccount = 'm\"x\\\\y'\nnick = 'leogr'\ntoken_file = '../token'\nchannels = ['#space', '#agents']\n"
	copied := func(nick string) string {
		return `unix = "/run/irc.sock"
artifact_unix = "DIR/chat/endpoint/artifacts.sock"
account = "m\"x\\\\y"
nick = "` + nick + `"
token_file = "DIR/chat/../token"
channels = ["#space", "#agents"]
`
	}
	launches := map[string]launch{
		"full":               {config: full, nick: "leogr-ab2cd", out: started + copied("leogr-ab2cd")},
		"full take-over":     {config: full, nick: "leogr", takeOver: true, out: started + copied("leogr") + regain},
		"full system":        {config: full, nick: "leogr", system: true, out: system + copied("leogr")},
		"take-over system":   {config: full, nick: "_x", takeOver: true, system: true, out: system + copied("_x") + regain},
		"required only":      {config: "account = 'mhuman'\nnick = 'leogr'\ntoken_file = '/run/token'\n", nick: "leogr", out: started + "account = \"mhuman\"\nnick = \"leogr\"\ntoken_file = \"/run/token\"\n"},
		"no channels":        {config: "account = 'mhuman'\nnick = 'leogr'\ntoken_file = 'token'\nchannels = []\n", nick: "leogr", out: started + "account = \"mhuman\"\nnick = \"leogr\"\ntoken_file = \"DIR/chat/token\"\nchannels = []\n"},
		"relative published": {config: full, nick: "leogr", relative: true, out: started + copied("leogr")},
		"wrong opt-in":       {config: full, args: []string{"AIRC", "PUBLISHED", "leogr", "join", "--unconfined"}, reason: "invalid connection opt-in"},
		"wrong mode":         {config: full, args: []string{"AIRC", "PUBLISHED", "leogr", "regain"}, reason: "invalid connection mode"},
		"too few arguments":  {config: full, args: []string{"AIRC", "PUBLISHED", "leogr"}, reason: "expected the client, published file, nickname, mode and one optional opt-in"},
		"missing file":       {config: full, args: []string{"AIRC", "/nonexistent/client.toml", "leogr", "join"}, reason: "the published file is unavailable"},
		"directory":          {config: full, args: []string{"AIRC", "DIR", "leogr", "join"}, reason: "the published file is not a regular file"},
		"missing client":     {config: full, args: []string{"/nonexistent/airc", "PUBLISHED", "leogr", "join"}, reason: "the AIRC client could not start"},
	}
	for _, tc := range refusals {
		launches["refusal "+tc.name] = launch{config: tc.config, nick: tc.nick, link: tc.link, reason: tc.reason}
	}
	for name, tc := range launches {
		t.Run(name, func(t *testing.T) {
			// Every path is under dir, the working directory, so that each
			// result reads the same in every run once dir is written DIR.
			dir := t.TempDir()
			published := filepath.Join(dir, "chat", "client.toml")
			target := published
			if tc.link != "" {
				target = filepath.Join(dir, "chat", "real.toml")
			}
			if err := os.MkdirAll(filepath.Dir(published), 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.link != "" {
				if err := os.Symlink(target, published); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(target, []byte(tc.config), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.relative {
				published = "chat/./client.toml"
			}
			airc := reportingAIRC(t)
			argv := ClientArgv(program, airc, published, tc.nick, tc.takeOver, tc.system)
			if tc.args != nil {
				argv = []string{program}
				for _, arg := range tc.args {
					argv = append(argv, strings.NewReplacer("AIRC", airc, "PUBLISHED", published, "DIR", dir).Replace(arg))
				}
			}
			stdout, stderr, err := run(argv, dir)
			code := 0
			if exit, ok := err.(*exec.ExitError); ok {
				code = exit.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			stdout = strings.ReplaceAll(fd.ReplaceAllString(stdout, "/proc/self/fd/N"), dir, "DIR")
			wantErr, wantCode := "", 0
			if tc.reason != "" {
				wantErr, wantCode = "managed chat client configuration: "+tc.reason+"\n", 2
			}
			if stdout != tc.out || stderr != wantErr || code != wantCode {
				t.Fatalf("got exit %d, stdout %q, stderr %q\nwant exit %d, stdout %q, stderr %q", code, stdout, stderr, wantCode, tc.out, wantErr)
			}
		})
	}
}
