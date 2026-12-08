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

// clientLaunchEnv names the chat-client-launch build that the Rust cases run;
// make test-chat-client-launch sets it.
const clientLaunchEnv = "YOLOCTL_TEST_CHAT_CLIENT_LAUNCH"

// A testLauncher builds the argv of one confined client launch.
type testLauncher struct {
	name string
	argv func(airc, config, nick string, takeOver, system bool) []string
}

// testLaunchers are the Rust program, when its build is named, and the Python
// fallback while it exists, when python3 is installed.
func testLaunchers(t *testing.T) []testLauncher {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the launcher's inherited /proc/self/fd descriptor is Linux-only")
	}
	var launchers []testLauncher
	if program := os.Getenv(clientLaunchEnv); program != "" {
		launchers = append(launchers, testLauncher{"rust", func(airc, config, nick string, takeOver, system bool) []string {
			return ClientArgv(program, airc, config, nick, takeOver, system)
		}})
	}
	if python, err := exec.LookPath("python3"); err == nil {
		launchers = append(launchers, testLauncher{"python", func(airc, config, nick string, takeOver, system bool) []string {
			return PythonClientArgv(python, airc, config, nick, takeOver, system)
		}})
	}
	if len(launchers) == 0 {
		t.Skip("no client launcher: set " + clientLaunchEnv + " or install python3")
	}
	return launchers
}

// eachLauncher runs the test once per available launcher.
func eachLauncher(t *testing.T, test func(t *testing.T, l testLauncher)) {
	t.Helper()
	for _, l := range testLaunchers(t) {
		t.Run(l.name, func(t *testing.T) { test(t, l) })
	}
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

func launcherMode(t *testing.T, l testLauncher, published, nick string, takeOver bool) (stdout, stderr string, err error) {
	t.Helper()
	return run(l.argv(reportingAIRC(t), published, nick, takeOver, false), "")
}

func TestClientLauncherReplacesOnlyTheNicknameInAnAnonymousCopy(t *testing.T) {
	eachLauncher(t, func(t *testing.T, l testLauncher) {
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
		stdout, stderr, err := launcherMode(t, l, published, "leogr-ab2cd", false)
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
	})
}

// Lima's container overlay may reject O_TMPFILE. Exercise that failure even
// when the test host supports it, and verify the private copy is already
// unlinked and owner-only before any configuration bytes are written. The
// Rust program's fallback has the same check in its own tests.
func TestClientLauncherWithoutOTmpfile(t *testing.T) {
	const prelude = `import errno, os, stat
real_open, real_write = os.open, os.write
def open_without_tmpfile(path, flags, mode=0o777, *, dir_fd=None):
    if flags & os.O_TMPFILE == os.O_TMPFILE:
        raise OSError(errno.EOPNOTSUPP, 'O_TMPFILE unavailable')
    return real_open(path, flags, mode, dir_fd=dir_fd)
def write_private(fd, data):
    info = os.fstat(fd)
    assert info.st_nlink == 0, 'configuration has a pathname'
    assert stat.S_IMODE(info.st_mode) == 0o600, 'configuration is not private'
    return real_write(fd, data)
os.open, os.write = open_without_tmpfile, write_private
`
	if runtime.GOOS != "linux" {
		t.Skip("the launcher's inherited /proc/self/fd descriptor is Linux-only")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is unavailable")
	}
	dir := t.TempDir()
	published := filepath.Join(dir, "client.toml")
	const config = "unix = '/run/irc.sock'\naccount = 'mhuman'\nnick = 'leogr'\ntoken_file = 'token'\nchannels = ['#space']\n"
	if err := os.WriteFile(published, []byte(config), 0o400); err != nil {
		t.Fatal(err)
	}
	argv := PythonClientArgv(python, reportingAIRC(t), published, "leogr-ab2cd", false, false)
	argv[3] = prelude + "\n" + argv[3]
	stdout, stderr, err := run(argv, "")
	if err != nil || stderr != "" {
		t.Fatalf("unsupported O_TMPFILE must still launch the client: %v: %s", err, stderr)
	}
	if !strings.Contains(stdout, "\nlinks=0\n") || !strings.Contains(stdout, `nick = "leogr-ab2cd"`) {
		t.Fatalf("client did not inherit the unlinked connection configuration: %q", stdout)
	}
	if after, err := os.ReadFile(published); err != nil || string(after) != config {
		t.Fatalf("published configuration changed: %v", err)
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

// refusals are published files and nicknames every launcher refuses before
// AIRC starts.
var refusals = []struct {
	name, config, nick, link string
}{
	{name: "unknown-field", config: refusalValid + "tls = false\n", nick: "leogr-ab2cd"},
	{name: "missing-token-file", config: strings.Replace(refusalValid, "token_file = 'token'\n", "", 1), nick: "leogr-ab2cd"},
	{name: "non-string", config: strings.Replace(refusalValid, "nick = 'leogr'", "nick = 7", 1), nick: "leogr-ab2cd"},
	{name: "control-byte", config: strings.Replace(refusalValid, "'token'", "\"tok\\u0007en\"", 1), nick: "leogr-ab2cd"},
	{name: "non-ascii", config: strings.Replace(refusalValid, "'token'", "'tokén'", 1), nick: "leogr-ab2cd"},
	{name: "empty-value", config: strings.Replace(refusalValid, "'token'", "''", 1), nick: "leogr-ab2cd"},
	{name: "channel-string", config: strings.Replace(refusalValid, "['#space']", "'#space'", 1), nick: "leogr-ab2cd"},
	{name: "invalid-toml", config: refusalValid + "= " + refusalMarker + "\n", nick: "leogr-ab2cd"},
	{name: "not-utf8", config: refusalValid + "# \xff" + refusalMarker + "\n", nick: "leogr-ab2cd"},
	{name: "oversized", config: refusalValid + "#" + strings.Repeat(refusalMarker, 8<<10) + "\n", nick: "leogr-ab2cd"},
	{name: "symlink", config: refusalValid, nick: "leogr-ab2cd", link: "client.toml"},
	{name: "bad-nick", config: refusalValid, nick: "1" + refusalMarker},
	{name: "space-nick", config: refusalValid, nick: "leo gr"},
	{name: "long-nick", config: refusalValid, nick: strings.Repeat("a", 25)},
	// Only the launcher's take-over mode may enable regain.
	{name: "published-regain", config: refusalValid + "regain = true\n", nick: "leogr"},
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
	eachLauncher(t, func(t *testing.T, l testLauncher) {
		for _, tc := range refusals {
			t.Run(tc.name, func(t *testing.T) {
				stdout, stderr, err := launcherMode(t, l, refusalFixture(t, tc.config, tc.link), tc.nick, false)
				exit, ok := err.(*exec.ExitError)
				if !ok || exit.ExitCode() != 2 || stdout != "" {
					t.Fatalf("launcher must refuse before starting AIRC: err=%v stdout=%q stderr=%q", err, stdout, stderr)
				}
				if !strings.HasPrefix(stderr, "managed chat client configuration: ") || strings.Count(stderr, "\n") != 1 || strings.Contains(stderr, refusalMarker) {
					t.Fatalf("refusal must be one fixed line without configuration bytes: %q", stderr)
				}
			})
		}
	})
}

// Regain is added only to the private copy, only in take-over mode; any other
// mode is refused before AIRC starts.
func TestClientLauncherEnablesRegainOnlyForTakeOver(t *testing.T) {
	eachLauncher(t, func(t *testing.T, l testLauncher) {
		published := filepath.Join(t.TempDir(), "client.toml")
		const config = "unix = '/run/irc.sock'\naccount = 'mhuman'\nnick = 'leogr'\ntoken_file = 'token'\nchannels = ['#space']\n"
		if err := os.WriteFile(published, []byte(config), 0o400); err != nil {
			t.Fatal(err)
		}
		for _, takeOver := range []bool{false, true} {
			stdout, stderr, err := launcherMode(t, l, published, "leogr", takeOver)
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
		argv := l.argv("/nonexistent/airc", published, "leogr", true, false)
		argv[len(argv)-1] = "regain"
		_, stderr, err := run(argv, "")
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 2 || stderr != "managed chat client configuration: invalid connection mode\n" {
			t.Fatalf("an unknown mode must be refused: %v %q", err, stderr)
		}
	})
}

// The Rust program keeps the Python launcher's product behaviour: the same
// client argv (but for the descriptor number), the same private copy and the
// same refusals, byte for byte.
func TestClientLauncherParity(t *testing.T) {
	program := os.Getenv(clientLaunchEnv)
	python, err := exec.LookPath("python3")
	if runtime.GOOS != "linux" || program == "" || err != nil {
		t.Skip("parity needs Linux, " + clientLaunchEnv + " and python3")
	}
	fd := regexp.MustCompile(`/proc/self/fd/[0-9]+`)
	type launch struct {
		config, nick, link, relative string
		takeOver, system             bool
		args                         []string // replaces the arguments after the program
	}
	full := "unix = '/run/irc.sock'\nartifact_unix = 'endpoint/artifacts.sock'\naccount = 'm\"x\\\\y'\nnick = 'leogr'\ntoken_file = '../token'\nchannels = ['#space', '#agents']\n"
	launches := map[string]launch{
		"full":               {config: full, nick: "leogr-ab2cd"},
		"full take-over":     {config: full, nick: "leogr", takeOver: true},
		"full system":        {config: full, nick: "leogr", system: true},
		"take-over system":   {config: full, nick: "_x", takeOver: true, system: true},
		"required only":      {config: "account = 'mhuman'\nnick = 'leogr'\ntoken_file = '/run/token'\n", nick: "leogr"},
		"no channels":        {config: "account = 'mhuman'\nnick = 'leogr'\ntoken_file = 'token'\nchannels = []\n", nick: "leogr"},
		"relative published": {config: full, nick: "leogr", relative: "chat/./client.toml"},
		"wrong opt-in":       {config: full, args: []string{"AIRC", "PUBLISHED", "leogr", "join", "--unconfined"}},
		"wrong mode":         {config: full, args: []string{"AIRC", "PUBLISHED", "leogr", "regain"}},
		"too few arguments":  {config: full, args: []string{"AIRC", "PUBLISHED", "leogr"}},
		"missing file":       {config: full, args: []string{"AIRC", "/nonexistent/client.toml", "leogr", "join"}},
		"directory":          {config: full, args: []string{"AIRC", "DIR", "leogr", "join"}},
		"missing client":     {config: full, args: []string{"/nonexistent/airc", "PUBLISHED", "leogr", "join"}},
	}
	for _, tc := range refusals {
		launches["refusal "+tc.name] = launch{config: tc.config, nick: tc.nick, link: tc.link}
	}
	for name, tc := range launches {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			published := refusalFixture(t, tc.config, tc.link)
			work := dir
			if tc.relative != "" {
				if err := os.MkdirAll(filepath.Join(dir, "chat"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(published, filepath.Join(dir, "chat", "client.toml")); err != nil {
					t.Fatal(err)
				}
				published = tc.relative
			}
			airc := reportingAIRC(t)
			args := ClientArgv("", airc, published, tc.nick, tc.takeOver, tc.system)[1:]
			if tc.args != nil {
				args = nil
				for _, arg := range tc.args {
					arg = strings.NewReplacer("AIRC", airc, "PUBLISHED", published, "DIR", dir).Replace(arg)
					args = append(args, arg)
				}
			}
			type result struct {
				stdout, stderr string
				code           int
			}
			outcome := func(argv []string) result {
				stdout, stderr, err := run(argv, work)
				code := 0
				if exit, ok := err.(*exec.ExitError); ok {
					code = exit.ExitCode()
				} else if err != nil {
					t.Fatal(err)
				}
				return result{fd.ReplaceAllString(stdout, "/proc/self/fd/N"), stderr, code}
			}
			rust := outcome(append([]string{program}, args...))
			fallback := outcome(append(PythonClientArgv(python, "", "", "", false, false)[:4], args...))
			if rust != fallback {
				t.Fatalf("launchers differ:\nrust:   %+v\npython: %+v", rust, fallback)
			}
		})
	}
}
