package agentobserve

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentsession/observe"
)

const (
	testdata = "../../internal/agentsession/observe/testdata"
	session  = "0f8fad5b-d9cb-469f-a165-70867728950e"
	prompt   = "ecae7316-38d8-46f3-83af-c15456a42930"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 3 && os.Args[1] == "app-server" {
		fakeCodex(os.Args[2], os.Args[3:])
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// reporter is the program's test build, which `make test-agent-observe`
// builds and names in AGENT_OBSERVE_TEST_BINARY.
func reporter(t *testing.T) string {
	path := os.Getenv("AGENT_OBSERVE_TEST_BINARY")
	if path == "" {
		t.Skip("AGENT_OBSERVE_TEST_BINARY is not set; run make test-agent-observe")
	}
	return path
}

// box is one launch's directories: the agent root with gen-3, the staging
// directory, the home and the Codex daemon directory.
type box struct {
	t                         *testing.T
	dir, root, gen, tmp, home string
	bin                       string
}

func newBox(t *testing.T) *box {
	dir := t.TempDir()
	b := &box{t: t, dir: dir, root: filepath.Join(dir, "agent"), tmp: filepath.Join(dir, "tmp"),
		home: filepath.Join(dir, "home"), bin: filepath.Join(dir, "bin")}
	b.gen = filepath.Join(b.root, "gen-3")
	for _, d := range []string{b.gen, b.tmp, b.home, b.bin} {
		must(t, os.MkdirAll(d, 0o700))
	}
	binary := reporter(t)
	for _, name := range []string{"agent-observe", "agent-statusline", "agent-statusline-agy", "agent-observe-codex",
		"agent-observe-codex-query", "agent-observe-opencode", "agent-prompt"} {
		must(t, os.Symlink(binary, filepath.Join(b.bin, name)))
	}
	return b
}

type result struct {
	code           int
	stdout, stderr []byte
}

// run calls the program by the name of a mode. An env value of "-" unsets
// that variable.
func (b *box) run(mode string, stdin []byte, env map[string]string, args ...string) result {
	base := map[string]string{
		"PATH": "/usr/bin:/bin", "HOME": b.home, "YOLOCTL_AGENT_GEN": "3",
		"AGENT_OBSERVE_TEST_ROOT": b.root, "AGENT_OBSERVE_TEST_TMP": b.tmp,
		"AGENT_OBSERVE_TEST_DAEMON_DIR": filepath.Join(b.dir, "codex-daemon-"),
		"AGENT_OBSERVE_TEST_PROMPT":     filepath.Join(b.dir, "prompt"),
	}
	for k, v := range env {
		base[k] = v
	}
	// A run that has not ended in a minute is killed, and the test fails
	// on what it did not write, instead of holding the suite.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(b.bin, mode), args...)
	cmd.Dir = b.home
	for k, v := range base {
		if v != "-" {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	var out, errs bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(stdin), &out, &errs
	err := cmd.Run()
	code := cmd.ProcessState.ExitCode()
	if _, exited := err.(*exec.ExitError); err != nil && !exited {
		b.t.Fatal(err)
	}
	return result{code, out.Bytes(), errs.Bytes()}
}

func TestAgentObservePrompt(t *testing.T) {
	b := newBox(t)
	root := filepath.Join(b.dir, "prompt")
	dir := filepath.Join(root, "first")
	file := filepath.Join(dir, "AGENTS.md")
	text := "Read the \"skill\".\n\nThen read the role.\n"
	must(t, os.MkdirAll(dir, 0o755))
	must(t, os.WriteFile(file, []byte(text), 0o644))
	must(t, os.Symlink(dir, filepath.Join(root, "linked-box")))
	must(t, os.Mkdir(filepath.Join(root, "linked-leaf"), 0o755))
	must(t, os.Symlink(file, filepath.Join(root, "linked-leaf", "AGENTS.md")))
	const prefix = "/usr/local/share/yoloctl/prompt/"
	for _, path := range []string{"-", "", file, prefix + "linked-box/AGENTS.md", prefix + "linked-leaf/AGENTS.md",
		prefix + "missing/AGENTS.md", prefix + "first/../first/AGENTS.md", prefix + "first/role.md"} {
		got := b.run("agent-prompt", nil, map[string]string{"YOLOCTL_PROMPT_FILE": path})
		if got.code != 0 || len(got.stdout)+len(got.stderr) != 0 {
			t.Fatalf("path %q yielded %d, stdout %q, stderr %q", path, got.code, got.stdout, got.stderr)
		}
	}
	for _, payload := range []string{`{"hook_event_name":"SessionStart","source":"startup"}`, `{"hook_event_name":"SessionStart","source":"compact"}`} {
		got := b.run("agent-prompt", []byte(payload), map[string]string{"YOLOCTL_PROMPT_FILE": prefix + "first/AGENTS.md"})
		var output struct {
			Hook struct {
				Event string `json:"hookEventName"`
				Text  string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		if err := json.Unmarshal(got.stdout, &output); err != nil || got.code != 0 || len(got.stderr) != 0 ||
			output.Hook.Event != "SessionStart" || output.Hook.Text != text || bytes.Count(got.stdout, []byte("\n")) != 1 {
			t.Fatalf("payload %q yielded %d, stdout %q, stderr %q, decode %v", payload, got.code, got.stdout, got.stderr, err)
		}
	}
}

// read is what the reader makes of generation 3's files: each a plain
// file of the box user with one link and mode 0600, named events.<k>.jsonl
// or events.lock, every line of which the reader accepts. (Read itself
// verifies the capped tmpfs it reads from, which a test cannot mount.)
func (b *box) read() []observe.Observation {
	return readRoot(b.t, b.root)
}

func readRoot(t *testing.T, root string) []observe.Observation {
	t.Helper()
	gen := filepath.Join(root, "gen-3")
	entries, err := os.ReadDir(gen)
	if err != nil {
		t.Fatal(err)
	}
	var obs []observe.Observation
	var ks []int
	for _, e := range entries {
		info, err := os.Lstat(filepath.Join(gen, e.Name()))
		must(t, err)
		st := info.Sys().(*syscall.Stat_t)
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || st.Nlink != 1 || int(st.Uid) != os.Getuid() {
			t.Fatalf("%s: mode %v, links %d", e.Name(), info.Mode(), st.Nlink)
		}
		if e.Name() == "events.lock" {
			continue
		}
		k, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(e.Name(), "events."), ".jsonl"))
		if err != nil || e.Name() != fmt.Sprintf("events.%d.jsonl", k) {
			t.Fatalf("a file the reader ignores: %s", e.Name())
		}
		ks = append(ks, k)
	}
	slices.Sort(ks)
	for _, k := range ks {
		data, err := os.ReadFile(filepath.Join(gen, fmt.Sprintf("events.%d.jsonl", k)))
		must(t, err)
		if len(data) > observe.FileBytes || len(data) > 0 && data[len(data)-1] != '\n' {
			t.Fatalf("events.%d.jsonl: %d bytes, whole lines %v", k, len(data), len(data) == 0 || data[len(data)-1] == '\n')
		}
		for _, line := range bytes.SplitAfter(data, []byte("\n")) {
			if len(line) == 0 {
				continue
			}
			o, ok := observe.ParseLine(line)
			if !ok {
				t.Fatalf("the reader refuses %s", line)
			}
			obs = append(obs, o)
		}
	}
	return obs
}

// comparable drops what differs between two runs of the same input.
func comparable(obs []observe.Observation) []observe.Observation {
	out := make([]observe.Observation, len(obs))
	for i, o := range obs {
		o.K, o.Offset, o.PID, o.AgentTS, o.ReadAt = 0, 0, 0, time.Time{}, time.Time{}
		out[i] = o
	}
	return out
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T, dir, name string) []byte {
	data, err := os.ReadFile(filepath.Join(testdata, dir, name))
	must(t, err)
	return data
}

func describe(obs []observe.Observation) string {
	data, _ := json.MarshalIndent(comparable(obs), "", " ")
	return string(data)
}

// The reader's fixtures: the program's lines for each payload give the
// observations of the fixture's expected lines.
func TestAgentObserveFixtures(t *testing.T) {
	payloads := func(dir string, names ...string) [][]byte {
		var out [][]byte
		for _, n := range names {
			out = append(out, fixture(t, dir, n+".json"))
		}
		return out
	}
	listed := func(dir string) (out [][]byte) {
		var cases []struct{ Payload json.RawMessage }
		must(t, json.Unmarshal(fixture(t, dir, "payloads.json"), &cases))
		for _, c := range cases {
			out = append(out, c.Payload)
		}
		return out
	}
	type step struct {
		mode  string
		input [][]byte
	}
	stop := []byte(`{"hook_event_name":"Stop","session_id":"` + session + `","model":"gpt-5.6-luna"}`)
	planDaemon := func(dir string) *daemon {
		return &daemon{replies: map[string]any{"account/rateLimits/read": json.RawMessage(fixture(t, dir, "limits.json"))}}
	}
	for _, tc := range []struct {
		dir    string
		steps  []step
		daemon *daemon
	}{
		{"claude-2.1.311", []step{
			{"agent-observe", payloads("claude-2.1.311", "SessionStart-startup", "Stop", "SessionEnd", "SessionStart-clear", "SessionStart-resume")},
			{"agent-statusline", payloads("claude-2.1.311", "statusline")}}, nil},
		{"claude-2.1.312-state", []step{{"agent-observe", listed("claude-2.1.312-state")}}, nil},
		{"claude-2.1.357-model", []step{{"agent-observe", listed("claude-2.1.357-model")}}, nil},
		{"codex-0.164-synthetic", []step{{"agent-observe-codex", payloads("codex-0.164-synthetic", "SessionStart-startup", "Stop",
			"SubagentStart", "SessionStart-resume", "SessionEnd", "UserPromptSubmit", "PostModelRequest", "PermissionRequest")}}, nil},
		{"agy-docs-synthetic", []step{{"agent-statusline-agy",
			payloads("agy-docs-synthetic", strings.Fields(string(fixture(t, "agy-docs-synthetic", "ORDER")))...)}}, nil},
		{"agy-1.5.25-synthetic", []step{{"agent-statusline-agy",
			payloads("agy-1.5.25-synthetic", strings.Fields(string(fixture(t, "agy-1.5.25-synthetic", "ORDER")))...)}}, nil},
		{"codex-0.172-plan-synthetic", []step{{"agent-observe-codex", [][]byte{stop}}}, planDaemon("codex-0.172-plan-synthetic")},
		{"codex-0.174-plan-synthetic", []step{{"agent-observe-codex", [][]byte{stop}}}, planDaemon("codex-0.174-plan-synthetic")},
	} {
		t.Run(tc.dir, func(t *testing.T) {
			b := newBox(t)
			if tc.daemon != nil {
				b.start(tc.daemon)
			}
			for _, s := range tc.steps {
				for _, in := range s.input {
					if r := b.run(s.mode, in, nil); r.code != 0 || len(r.stdout) != 0 {
						t.Fatalf("%s: exit %d, output %q, errors %q", s.mode, r.code, r.stdout, r.stderr)
					}
				}
			}
			got := comparable(b.read())
			want := t.TempDir()
			must(t, os.MkdirAll(filepath.Join(want, "gen-3"), 0o700))
			must(t, os.WriteFile(filepath.Join(want, "gen-3", "events.0.jsonl"), fixture(t, tc.dir, "expected.jsonl"), 0o600))
			if expected := comparable(readRoot(t, want)); describe(got) != describe(expected) {
				t.Fatalf("observations differ\nwant: %s\ngot:  %s", describe(expected), describe(got))
			}
			if tc.daemon != nil {
				// The plan read asks for the count alone: Codex skips the
				// reset credits' detail request.
				var params []string
				for _, r := range b.requests() {
					if r.Method == "account/rateLimits/read" {
						params = append(params, string(r.Params))
					}
				}
				if !slices.Equal(params, []string{`{"excludeResetCreditDetails":true}`}) {
					t.Fatalf("plan reads: %q", params)
				}
			}
		})
	}
}

// A value a hook does not use is skipped whatever it holds: the line of a
// Stop, and the question correlation of a permission request, still reach
// the reader.
func TestAgentObserveSkipsUnusedValues(t *testing.T) {
	deep := strings.Repeat(`{"a":`, 1000) + "1" + strings.Repeat("}", 1000)
	for name, extra := range map[string]string{"deep": `"tool_input":` + deep, "lone surrogate": `"prompt":"\ud800 alone"`} {
		t.Run(name, func(t *testing.T) {
			b := newBox(t)
			hook := func(event, rest string) {
				in := `{"hook_event_name":"` + event + `","session_id":"` + session + `","prompt_id":"` + prompt + `",` + extra + rest + `}`
				b.run("agent-observe", []byte(in), nil)
			}
			hook("PermissionRequest", `,"tool_name":"AskUserQuestion"`)
			hook("Notification", `,"notification_type":"permission_prompt"`)
			hook("Stop", "")
			obs := b.read()
			if len(obs) != 2 || obs[0].State != "waiting_input" || obs[1].Event != "Stop" || obs[1].State != "idle" || obs[1].PromptID != prompt {
				t.Fatalf("observations: %s", describe(obs))
			}
		})
	}
}

// The status line: the line first, then the person's command with the same
// input, the environment as received plus the marker, and the working
// directory; its output and exit status are the caller's.
func TestAgentObserveStatusLine(t *testing.T) {
	input := fixture(t, "claude-2.1.311", "statusline.json")
	setup := func(t *testing.T) (*box, string) {
		b := newBox(t)
		must(t, os.MkdirAll(filepath.Join(b.home, ".claude"), 0o700))
		seen := filepath.Join(b.dir, "seen")
		command := fmt.Sprintf(`cat > %[1]s.in; env > %[1]s.env; pwd > %[1]s.pwd; grep -c statusline %[2]s/events.0.jsonl > %[1]s.lines; printf out; exit 3`,
			seen, b.gen)
		settings, err := json.Marshal(map[string]any{"statusLine": map[string]string{"type": "command", "command": command}})
		must(t, err)
		must(t, os.WriteFile(filepath.Join(b.home, ".claude", "settings.json"), settings, 0o600))
		return b, seen
	}
	ran := func(t *testing.T, seen string) bool {
		_, err := os.Stat(seen + ".in")
		return err == nil
	}

	t.Run("hands over", func(t *testing.T) {
		b, seen := setup(t)
		r := b.run("agent-statusline", input, map[string]string{"ODD": "x=y"})
		if r.code != 3 || string(r.stdout) != "out" {
			t.Fatalf("exit %d, output %q", r.code, r.stdout)
		}
		in, _ := os.ReadFile(seen + ".in")
		env, _ := os.ReadFile(seen + ".env")
		pwd, _ := os.ReadFile(seen + ".pwd")
		lines, _ := os.ReadFile(seen + ".lines")
		if !bytes.Equal(in, input) || strings.TrimSpace(string(pwd)) != b.home || strings.TrimSpace(string(lines)) != "1" {
			t.Fatalf("input equal %v, directory %q, lines before %q", bytes.Equal(in, input), pwd, lines)
		}
		for _, want := range []string{"ODD=x=y", "YOLOCTL_STATUSLINE_WRAPPED=1", "YOLOCTL_AGENT_GEN=3", "HOME=" + b.home} {
			if !strings.Contains("\n"+string(env), "\n"+want+"\n") {
				t.Fatalf("environment lacks %s:\n%s", want, env)
			}
		}
		if strings.Contains(string(env), "LC_CTYPE") {
			t.Fatalf("environment gained a locale:\n%s", env)
		}
		obs := b.read()
		if len(obs) != 1 || obs[0].Event != observe.StatusLine || obs[0].Model != "claude-opus-5-5" || obs[0].ModelName != "Opus 5.5" {
			t.Fatalf("observations: %s", describe(obs))
		}
	})
	t.Run("already wrapped", func(t *testing.T) {
		b, seen := setup(t)
		r := b.run("agent-statusline", input, map[string]string{"YOLOCTL_STATUSLINE_WRAPPED": "1"})
		if r.code != 0 || len(r.stdout) != 0 || ran(t, seen) || len(b.read()) != 0 {
			t.Fatal("a wrapped status line ran or recorded")
		}
	})
	t.Run("input over 1 MiB", func(t *testing.T) {
		b, seen := setup(t)
		big := append(bytes.Repeat([]byte(" "), 1<<20), input...)
		if r := b.run("agent-statusline", big, nil); r.code != 0 || ran(t, seen) || len(b.read()) != 0 {
			t.Fatal("an input over 1 MiB ran or recorded")
		}
	})
	t.Run("no generation", func(t *testing.T) {
		b, seen := setup(t)
		if r := b.run("agent-statusline", input, map[string]string{"YOLOCTL_AGENT_GEN": "-"}); r.code != 3 || !ran(t, seen) {
			t.Fatal("the command did not run without a generation")
		}
	})
	t.Run("the line cannot be written", func(t *testing.T) {
		b, seen := setup(t)
		if r := b.run("agent-statusline", input, map[string]string{"YOLOCTL_AGENT_GEN": "4"}); r.code != 3 || !ran(t, seen) {
			t.Fatal("the command did not run when its line could not be written")
		}
	})
	t.Run("not JSON", func(t *testing.T) {
		b, seen := setup(t)
		r := b.run("agent-statusline", []byte("not json"), nil)
		in, _ := os.ReadFile(seen + ".in")
		if r.code != 3 || string(in) != "not json" || len(b.read()) != 0 {
			t.Fatal("input that is not JSON was not handed over as is")
		}
	})
	t.Run("staged in a pipe", func(t *testing.T) {
		b, seen := setup(t)
		r := b.run("agent-statusline", input, map[string]string{"AGENT_OBSERVE_TEST_TMP": filepath.Join(b.dir, "missing")})
		in, _ := os.ReadFile(seen + ".in")
		if r.code != 3 || !bytes.Equal(in, input) {
			t.Fatal("the pipe did not carry the input")
		}
	})
	t.Run("staging refused", func(t *testing.T) {
		b, seen := setup(t)
		big := append(append([]byte(`{"model":{"id":"claude-opus-5-5"},"pad":"`), bytes.Repeat([]byte(" "), 70000)...), `"}`...)
		r := b.run("agent-statusline", big, map[string]string{"AGENT_OBSERVE_TEST_TMP": filepath.Join(b.dir, "missing")})
		obs := b.read()
		if r.code != 0 || ran(t, seen) || len(obs) != 1 || obs[0].Model != "claude-opus-5-5" {
			t.Fatalf("exit %d, ran %v, observations %s", r.code, ran(t, seen), describe(obs))
		}
		events, _ := os.ReadFile(filepath.Join(b.gen, "events.0.jsonl"))
		if !strings.Contains(string(events), `"handover":"too-large"`) || !strings.Contains(string(events), `"wrapped":false`) {
			t.Fatalf("the line does not say why: %s", events)
		}
	})
	t.Run("no command", func(t *testing.T) {
		b := newBox(t)
		if r := b.run("agent-statusline", input, nil); r.code != 0 || len(r.stdout)+len(r.stderr) != 0 || len(b.read()) != 1 {
			t.Fatal("without a command the status line printed or did not record")
		}
	})
	t.Run("agy runs the saved command", func(t *testing.T) {
		b := newBox(t)
		dir := filepath.Join(b.home, ".gemini", "antigravity-cli")
		must(t, os.MkdirAll(dir, 0o700))
		must(t, os.WriteFile(filepath.Join(dir, "yoloctl-statusline.json"),
			[]byte(`{"v":1,"previous":{"type":"command","command":"cat; exit 4"}}`), 0o600))
		in := fixture(t, "agy-docs-synthetic", "idle.json")
		if r := b.run("agent-statusline-agy", in, nil); r.code != 4 || !bytes.Equal(r.stdout, in) || len(b.read()) != 1 {
			t.Fatalf("exit %d", r.code)
		}
	})
}

// The Codex hook and the controller's read, against a fake app-server.
func TestAgentObserveCodex(t *testing.T) {
	start := []byte(`{"hook_event_name":"SessionStart","session_id":"` + session + `","source":"startup","model":"gpt-5.6-luna"}`)
	t.Run("the hook adds the thread's values", func(t *testing.T) {
		b := newBox(t)
		b.start(&daemon{ping: true, fragment: true})
		b.run("agent-observe-codex", start, nil)
		obs := b.read()
		if len(obs) != 2 || obs[1].Event != observe.Query || obs[1].Effort != "high" || obs[1].Version != "0.165.0" || obs[1].State != "idle" {
			t.Fatalf("observations: %s", describe(obs))
		}
	})
	t.Run("only this user's codex app-server is asked", func(t *testing.T) {
		b := newBox(t)
		b.start(&daemon{program: "not-codex"})
		b.run("agent-observe-codex", start, nil)
		if obs := b.read(); len(obs) != 1 {
			t.Fatalf("observations: %s", describe(obs))
		}
	})
	t.Run("a slow daemon is left at 500 ms", func(t *testing.T) {
		b := newBox(t)
		b.start(&daemon{delays: map[string]time.Duration{"thread/read": 3 * time.Second}})
		began := time.Now()
		b.run("agent-observe-codex", start, nil)
		if took := time.Since(began); took > 2*time.Second || len(b.read()) != 1 {
			t.Fatalf("took %v", took)
		}
	})
	t.Run("the controller's read with a final turn", func(t *testing.T) {
		b := newBox(t)
		b.start(&daemon{replies: map[string]any{"thread/turns/list": map[string]any{"data": []any{map[string]any{
			"id": prompt, "status": "failed", "error": map[string]any{"codexErrorInfo": "usageLimitExceeded", "message": "secret"}}}}}})
		r := b.run("agent-observe-codex-query", nil, nil, "3", session, prompt)
		obs := b.read()
		if r.code != 0 || len(obs) != 2 || obs[0].PromptID != prompt || obs[1].Event != observe.CodexTurnFinal ||
			obs[1].State != "failed" || obs[1].ErrorCode != "usageLimitExceeded" {
			t.Fatalf("observations: %s", describe(obs))
		}
	})
	t.Run("system error queries only the matching final failure", func(t *testing.T) {
		b := newBox(t)
		b.start(&daemon{replies: map[string]any{
			"thread/read":       map[string]any{"thread": map[string]any{"id": session, "status": map[string]any{"type": "systemError"}}},
			"thread/turns/list": map[string]any{"data": []any{map[string]any{"id": prompt, "status": "failed", "error": map[string]any{"codexErrorInfo": "modelNotFound", "message": "private"}}}},
		}})
		b.run("agent-observe-codex-query", nil, nil, "3", session, prompt)
		obs := b.read()
		if len(obs) != 1 || obs[0].Event != observe.CodexTurnFinal || obs[0].State != observe.StateFailed || obs[0].ErrorCode != "modelNotFound" || obs[0].Model != "" {
			t.Fatalf("system error observations: %s", describe(obs))
		}
	})
	t.Run("invalid arguments", func(t *testing.T) {
		b := newBox(t)
		b.start(&daemon{})
		for _, args := range [][]string{{"3"}, {"03", session}, {"3", strings.ToUpper(session)}, {"3", session, "x"}} {
			if r := b.run("agent-observe-codex-query", nil, nil, args...); r.code != 0 {
				t.Fatalf("%v: exit %d", args, r.code)
			}
		}
		if obs := b.read(); len(obs) != 0 {
			t.Fatalf("observations: %s", describe(obs))
		}
	})
}

func TestAgentObserveOpenCode(t *testing.T) {
	b := newBox(t)
	ok := `{"event":"opencode_foreground","session_id":"ses_0123456789abAbCdEfGhIjKlMn","prompt_id":"msg_0123456789abAbCdEfGhIjKlMn","created":1793136000123}`
	b.run("agent-observe-opencode", []byte(ok), nil)
	b.run("agent-observe-opencode", []byte(strings.Replace(ok, `"created"`, `"other":1,"created"`, 1)), nil)
	obs := b.read()
	if len(obs) != 1 || obs[0].Event != observe.OpenCodeForeground || obs[0].AgentTS.UnixMilli() != 1793136000123 {
		t.Fatalf("observations: %s", describe(obs))
	}
}

func TestAgentObserveOpenCodeTrackedHome(t *testing.T) {
	b := newBox(t)
	b.run("agent-observe-opencode", []byte(`{"event":"opencode_runtime","report_version":2,"selection_read":true,"route_verified":true,"route_home":true,"session_id":"","directory":"/workdir","created":1793136000001,"sample":1}`), nil)
	obs := b.read()
	if len(obs) != 1 || !obs[0].OpenCodeRouteHome || obs[0].SessionID != "" || obs[0].OpenCodeDirectory != "/workdir" {
		t.Fatalf("tracked Home: %s", describe(obs))
	}
}
func TestAgentObserveOpenCodeLifecycleEvidence(t *testing.T) {
	b := newBox(t)
	const root = "ses_0123456789abAbCdEfGhIjKlMn"
	b.run("agent-observe-opencode", []byte(`{"event":"opencode_foreground","session_id":"`+root+`","prompt_id":"msg_0123456789abAbCdEfGhIjKlMn","created":1793136000123,"created_at":1793136000001,"fresh":true}`), nil)
	b.run("agent-observe-opencode", []byte(`{"event":"opencode_compacted","session_id":"`+root+`","created":1793136000223,"manual":true,"started_at":1793136000150}`), nil)
	b.run("agent-observe-opencode", []byte(`{"event":"opencode_deleted","session_id":"`+root+`","created":1793136000323}`), nil)
	obs := b.read()
	if len(obs) != 3 || obs[0].OpenCodeCreated != 1793136000001 || !obs[0].OpenCodeFresh ||
		obs[1].Event != observe.OpenCodeCompacted || !obs[1].OpenCodeCompactionManual || obs[1].OpenCodeCompactionStarted != 1793136000150 ||
		obs[2].Event != observe.OpenCodeDeleted || obs[2].SessionID != root {
		t.Fatalf("lifecycle observations: %s", describe(obs))
	}
}

func openCodeEnvelope(t *testing.T, option string) []byte {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for the OpenCode runtime adapter fixture")
	}
	cmd := exec.CommandContext(t.Context(), node, "../../internal/features/testdata/opencode-runtime.mjs", option)
	envelope, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			t.Fatalf("OpenCode runtime adapter: %v\n%s", err, exit.Stderr)
		}
		t.Fatal(err)
	}
	return envelope
}

func TestAgentObserveOpenCodeRuntime(t *testing.T) {
	b := newBox(t)
	envelope := openCodeEnvelope(t, "--envelope")
	b.run("agent-observe-opencode", envelope, nil)
	b.run("agent-observe-opencode", bytes.Replace(envelope, []byte(`"ctx_size":1000`), []byte(`"ctx_size":"invalid"`), 1), nil)
	boundary := bytes.Replace(envelope, []byte(`"ctx_used":1050`), []byte(`"ctx_used":29000`), 1)
	boundary = bytes.Replace(boundary, []byte(`"ctx_size":1000`), []byte(`"ctx_size":200000`), 1)
	b.run("agent-observe-opencode", boundary, nil)
	b.run("agent-observe-opencode", bytes.Replace(envelope, []byte(`"sample":`), []byte(`"prompt_id":"msg_0123456789abAbCdEfGhIjKlMn","sample":`), 1), nil)
	obs := b.read()
	if len(obs) != 3 {
		t.Fatalf("observations: %s", describe(obs))
	}
	for i, o := range obs {
		if o.Event != observe.OpenCodeRuntime || o.OpenCodeSample == 0 || o.Model != "team/m" || o.ModelProvider != "test" || !o.SelectionRead ||
			o.TurnProvider != "other" || o.TurnModel != "executed" || o.TurnEffort != "high" ||
			o.Source != "" || o.Effort != "low" || o.Version != "2.6.6" || o.State != observe.StateWorking || o.PromptID != "" {
			t.Fatalf("report %d: %+v", i, o)
		}
	}
	if obs[0].Context == nil || *obs[0].Context != (observe.Context{Size: 1000, Used: 1050, Percent: 105}) || obs[1].Context != nil {
		t.Fatalf("contexts: %+v, %+v", obs[0].Context, obs[1].Context)
	}
	if obs[2].Context == nil || *obs[2].Context != (observe.Context{Size: 200000, Used: 29000, Percent: 14}) {
		t.Fatalf("sidebar rounding: %+v", obs[2].Context)
	}
}

func TestAgentObserveOpenCodeLargeRuntime(t *testing.T) {
	b := newBox(t)
	envelope := openCodeEnvelope(t, "--envelope")
	directory := "/" + strings.Repeat("x", 698)
	envelope = bytes.Replace(envelope, []byte(`"/workdir"`), []byte(strconv.Quote(directory)), 1)
	if len(envelope) <= 1024 || len(envelope) >= observe.LineBytes {
		t.Fatalf("fixture is %d bytes", len(envelope))
	}
	b.run("agent-observe-opencode", envelope, nil)
	obs := b.read()
	if len(obs) != 1 || obs[0].OpenCodeDirectory != directory || obs[0].Model != "team/m" ||
		obs[0].TurnModel != "executed" || obs[0].Context == nil || obs[0].Context.Percent != 105 {
		t.Fatalf("large observation: %s", describe(obs))
	}
}

func TestAgentObserveOpenCodeFailure(t *testing.T) {
	b := newBox(t)
	envelope := openCodeEnvelope(t, "--failure-envelope")
	b.run("agent-observe-opencode", envelope, nil)
	b.run("agent-observe-opencode", bytes.Replace(envelope, []byte(`"provider.rate-limit"`), []byte(`"raw provider text"`), 1), nil)
	b.run("agent-observe-opencode", bytes.Replace(envelope, []byte(`"failed"`), []byte(`"working"`), 1), nil)
	obs := b.read()
	if len(obs) != 3 || obs[0].State != observe.StateFailed || obs[0].ErrorCode != "provider.rate-limit" ||
		obs[1].State != observe.StateFailed || obs[1].ErrorCode != "" ||
		obs[2].State != observe.StateWorking || obs[2].ErrorCode != "" {
		t.Fatalf("failure observations: %s", describe(obs))
	}
}

func TestAgentObserveOpenCodeUntrackedTabChange(t *testing.T) {
	b := newBox(t)
	selector := strings.Repeat("a", 64)
	leaf := filepath.Join(b.root, "launch-"+selector)
	must(t, os.Mkdir(leaf, 0o700))
	env := map[string]string{"YOLOCTL_AGENT_GEN": "-", "YOLOCTL_AGENT_LAUNCH": selector}
	publish := func(raw []byte) {
		b.run("agent-observe-opencode", raw, env)
	}
	snapshot := func() map[string]map[string]any {
		var sample struct {
			Groups map[string]map[string]any `json:"groups"`
		}
		raw, err := os.ReadFile(filepath.Join(leaf, "snapshot.json"))
		must(t, err)
		must(t, json.Unmarshal(raw, &sample))
		for _, group := range sample.Groups {
			for _, name := range []string{"session_id", "directory", "created_at", "fresh", "prompt_id", "route_verified", "route_home", "started_at", "compacted_at"} {
				if _, exists := group[name]; exists {
					t.Fatalf("private identity leaked into %s: %s", name, raw)
				}
			}
		}
		return sample.Groups
	}
	x := openCodeEnvelope(t, "--failure-envelope")
	publish(x)
	groups := snapshot()
	if groups["state"]["error_code"] != "provider.rate-limit" || groups["turn"]["turn_model"] != "executed" || groups["context"]["ctx_pct"] != float64(105) {
		t.Fatalf("X: %+v", groups)
	}
	home := []byte(`{"event":"opencode_runtime","report_version":2,"selection_read":true,"route_verified":true,"route_home":true,"session_id":"","model_provider":"test","model":"home","effort_kind":"default","sample":14,"created":1793136000030}`)
	publish(home)
	publish(x) // an asynchronous writer for the earlier visit arrives late
	groups = snapshot()
	if len(groups) != 1 || groups["selection"]["model"] != "home" || groups["selection"]["effort_kind"] != "default" {
		t.Fatalf("Home: %+v", groups)
	}
	// A sparse state event updates state without withdrawing the picker pair.
	publish([]byte(`{"event":"opencode_runtime","report_version":2,"state":"working","sample":15,"created":1793136000031}`))
	groups = snapshot()
	if groups["selection"]["model"] != "home" || groups["state"]["state"] != "working" {
		t.Fatalf("state-only: %+v", groups)
	}
	publish([]byte(`{"event":"opencode_runtime","report_version":2,"selection_read":true,"model_provider":"test","model":"next","effort":"high","sample":16,"created":1793136000032}`))
	groups = snapshot()
	if len(groups) != 1 || groups["selection"]["model"] != "next" {
		t.Fatalf("Y: %+v", groups)
	}
}

func TestAgentObserveOpenCodePrivateRecipeForeground(t *testing.T) {
	b := newBox(t)
	selector := strings.Repeat("b", 64)
	leaf := filepath.Join(b.root, "launch-"+selector)
	must(t, os.Mkdir(leaf, 0o700))
	env := map[string]string{"YOLOCTL_AGENT_GEN": "-", "YOLOCTL_AGENT_LAUNCH": selector}
	publish := func(payload string) observe.RecipeForeground {
		b.run("agent-observe-opencode", []byte(payload), env)
		raw, err := os.ReadFile(filepath.Join(leaf, "recipe.json"))
		must(t, err)
		var witness observe.RecipeForeground
		must(t, json.Unmarshal(raw, &witness))
		public, err := os.ReadFile(filepath.Join(leaf, "snapshot.json"))
		must(t, err)
		for _, private := range []string{"ses_0123456789abAbCdEfGhIjKlMn", "/workdir", `"started_at"`, `"compacted_at"`} {
			if bytes.Contains(public, []byte(private)) {
				t.Fatalf("public sample leaked private route: %s", public)
			}
		}
		return witness
	}
	home := publish(`{"event":"opencode_runtime","report_version":2,"selection_read":true,"route_verified":true,"route_home":true,"session_id":"","directory":"/workdir","created":1793136000002,"sample":1}`)
	if !home.Home || home.Session != "" || home.Directory != "/workdir" || home.ForegroundAt.UnixMilli() != 1793136000002 {
		t.Fatalf("Home witness: %+v", home)
	}
	root := publish(`{"event":"opencode_runtime","report_version":2,"selection_read":true,"route_verified":true,"session_id":"ses_0123456789abAbCdEfGhIjKlMn","directory":"/workdir","created":1793136000004,"sample":2,"state":"working"}`)
	if root.Home || root.Session == "" || root.ForegroundAt.UnixMilli() != 1793136000004 || root.State != observe.StateWorking {
		t.Fatalf("Root witness: %+v", root)
	}
	compact := publish(`{"event":"opencode_runtime","report_version":2,"selection_read":true,"route_verified":true,"session_id":"ses_0123456789abAbCdEfGhIjKlMn","directory":"/workdir","created":1793136000009,"sample":3,"state":"idle","started_at":1793136000005,"compacted_at":1793136000008}`)
	if compact.ForegroundAt.UnixMilli() != 1793136000009 || compact.CompactionStartedAt.UnixMilli() != 1793136000005 ||
		compact.CompactedAt.UnixMilli() != 1793136000008 || compact.State != observe.StateIdle {
		t.Fatalf("compaction witness: %+v", compact)
	}
	cleared := publish(`{"event":"opencode_runtime","report_version":2,"selection_read":true,"route_verified":true,"session_id":"","created":1793136000010,"sample":4}`)
	if cleared.Home || cleared.Session != "" || cleared.Directory != "" || !cleared.ForegroundAt.IsZero() || !cleared.CompactedAt.IsZero() {
		t.Fatalf("cleared witness: %+v", cleared)
	}
	late := publish(`{"event":"opencode_runtime","report_version":2,"selection_read":true,"route_verified":true,"session_id":"ses_0123456789abAbCdEfGhIjKlMn","directory":"/workdir","created":1793136000009,"sample":3}`)
	if late != cleared {
		t.Fatalf("late route was restored: %+v", late)
	}
}

// The files: whole lines, two files kept, the lock's wait, no link followed.
func TestAgentObserveFiles(t *testing.T) {
	stop := []byte(`{"hook_event_name":"Stop","session_id":"` + session + `"}`)
	t.Run("rotation", func(t *testing.T) {
		b := newBox(t)
		line := `{"v":1,"event":"SessionEnd","pid":1,"ts":"2026-01-01T00:00:00Z"}` + "\n"
		full := strings.Repeat(line, observe.FileBytes/len(line))
		for k := 0; k < 2; k++ {
			must(t, os.WriteFile(filepath.Join(b.gen, fmt.Sprintf("events.%d.jsonl", k)), []byte(full), 0o600))
		}
		b.run("agent-observe", stop, nil)
		names, _ := filepath.Glob(filepath.Join(b.gen, "events.*.jsonl"))
		data, _ := os.ReadFile(filepath.Join(b.gen, "events.2.jsonl"))
		if len(names) != 2 || !strings.Contains(string(data), `"Stop"`) {
			t.Fatalf("files %v, events.2 %q", names, data)
		}
	})
	t.Run("lock held", func(t *testing.T) {
		b := newBox(t)
		lock, err := os.OpenFile(filepath.Join(b.gen, "events.lock"), os.O_CREATE|os.O_RDWR, 0o600)
		must(t, err)
		defer func() { _ = lock.Close() }()
		must(t, syscall.Flock(int(lock.Fd()), syscall.LOCK_EX))
		began := time.Now()
		b.run("agent-observe", stop, nil)
		if took := time.Since(began); took < 400*time.Millisecond || took > 3*time.Second || len(b.read()) != 0 {
			t.Fatalf("took %v", took)
		}
	})
	t.Run("a linked generation", func(t *testing.T) {
		b := newBox(t)
		must(t, os.Rename(b.gen, filepath.Join(b.root, "elsewhere")))
		must(t, os.Symlink("elsewhere", b.gen))
		b.run("agent-observe", stop, nil)
		if names, _ := filepath.Glob(filepath.Join(b.root, "elsewhere", "*")); len(names) != 0 {
			t.Fatalf("wrote through a link: %v", names)
		}
	})
}

// The question marker follows only its own prompt, ends with its turn, and
// a lock file with a second link is never changed.
func TestAgentObserveQuestion(t *testing.T) {
	const other = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	hook := func(b *box, event, id, rest string) {
		in := `{"hook_event_name":"` + event + `","session_id":"` + session + `","prompt_id":"` + id + `"` + rest + `}`
		b.run("agent-observe", []byte(in), nil)
	}
	ask, notice := `,"tool_name":"AskUserQuestion"`, `,"notification_type":"permission_prompt"`
	b := newBox(t)
	hook(b, "PermissionRequest", prompt, ask)
	hook(b, "Notification", other, notice)
	hook(b, "Notification", prompt, notice)
	hook(b, "Stop", prompt, "")
	hook(b, "Notification", prompt, notice)
	var states []string
	for _, o := range b.read() {
		states = append(states, o.State)
	}
	if want := []string{"waiting_permission", "waiting_input", "idle", "waiting_permission"}; !slices.Equal(states, want) {
		t.Fatalf("states %v, want %v", states, want)
	}

	linked := newBox(t)
	lock := filepath.Join(linked.gen, "events.lock")
	must(t, os.WriteFile(lock, nil, 0o600))
	must(t, os.Link(lock, filepath.Join(linked.dir, "other")))
	hook(linked, "PermissionRequest", prompt, ask)
	if data, _ := os.ReadFile(filepath.Join(linked.dir, "other")); len(data) != 0 {
		t.Fatalf("a linked lock file was changed: %q", data)
	}
}

// Only a user-scope command of type command runs.
func TestAgentObserveSettingsLookup(t *testing.T) {
	input := fixture(t, "claude-2.1.311", "statusline.json")
	b := newBox(t)
	config := filepath.Join(b.home, ".claude")
	must(t, os.MkdirAll(config, 0o700))
	ran := func(name string) bool {
		_, err := os.Stat(filepath.Join(b.dir, "ran-"+name))
		return err == nil
	}
	touch := func(name string) string { return "touch '" + filepath.Join(b.dir, "ran-"+name) + "'" }
	for name, settings := range map[string]string{
		"static":   `{"statusLine":{"type":"static","command":"` + touch("static") + `"}}`,
		"blank":    `{"statusLine":{"type":"command","command":" "}}`,
		"string":   `{"statusLine":"` + touch("string") + `"}`,
		"not JSON": `{"statusLine":{"type":"command","command":"` + touch("not JSON") + `"}`,
	} {
		must(t, os.WriteFile(filepath.Join(config, "settings.json"), []byte(settings), 0o600))
		if r := b.run("agent-statusline", input, nil); r.code != 0 || ran(name) {
			t.Fatalf("%s: exit %d, ran %v", name, r.code, ran(name))
		}
	}
	bom := "\xef\xbb\xbf" + `{"statusLine":{"type":"command","command":"` + touch("bom") + `"}}`
	must(t, os.WriteFile(filepath.Join(config, "settings.json"), []byte(bom), 0o600))
	if b.run("agent-statusline", input, nil); !ran("bom") {
		t.Fatal("a settings file with a byte-order mark did not run its command")
	}
	must(t, os.Remove(filepath.Join(config, "settings.json")))
	must(t, syscall.Mkfifo(filepath.Join(config, "settings.json"), 0o600))
	began := time.Now()
	if r := b.run("agent-statusline", input, nil); r.code != 0 || time.Since(began) > 3*time.Second {
		t.Fatal("a FIFO in place of the settings held up the status line")
	}
	must(t, os.Remove(filepath.Join(config, "settings.json")))
	must(t, os.WriteFile(filepath.Join(config, "settings.json"), []byte(`{"statusLine":{"type":"command","command":"`+touch("home")+`"}}`), 0o600))
	other := filepath.Join(b.dir, "config")
	must(t, os.MkdirAll(other, 0o700))
	must(t, os.WriteFile(filepath.Join(other, "settings.json"), []byte(`{"statusLine":{"type":"command","command":"`+touch("config")+`"}}`), 0o600))
	b.run("agent-statusline", input, map[string]string{"CLAUDE_CONFIG_DIR": other})
	if !ran("config") || ran("home") {
		t.Fatal("CLAUDE_CONFIG_DIR does not come first")
	}
	b.run("agent-statusline", input, map[string]string{"CLAUDE_CONFIG_DIR": "relative"})
	if !ran("home") {
		t.Fatal("a relative CLAUDE_CONFIG_DIR did not fall back to the home")
	}

	agy := filepath.Join(b.home, ".gemini", "antigravity-cli")
	must(t, os.MkdirAll(agy, 0o700))
	must(t, os.WriteFile(filepath.Join(agy, "yoloctl-statusline.json"),
		[]byte(`{"v":1,"previous":{"type":"command","enabled":false,"command":"`+touch("disabled")+`"}}`), 0o600))
	if b.run("agent-statusline-agy", fixture(t, "agy-docs-synthetic", "idle.json"), nil); ran("disabled") {
		t.Fatal("a disabled saved command ran")
	}
}

// The Codex daemon read: which hooks ask, which sockets and replies count.
func TestAgentObserveCodexRead(t *testing.T) {
	hook := func(event string) []byte {
		return []byte(`{"hook_event_name":"` + event + `","session_id":"` + session + `","model":"gpt-5.6-luna"}`)
	}
	events := func(obs []observe.Observation) []string {
		var out []string
		for _, o := range obs {
			out = append(out, o.Event+":"+o.State)
		}
		return out
	}
	limits := json.RawMessage(fixture(t, "codex-0.172-plan-synthetic", "limits.json"))
	thread := func(status map[string]any, model string, effort any) map[string]any {
		return map[string]any{"thread": map[string]any{"id": session, "model": model, "reasoningEffort": effort, "status": status}}
	}
	// The cases that ask for the plan limits, and how often; the others never ask.
	plans := map[string]int{
		"the plan read has its own wait":                           1,
		"a failed plan read keeps the thread's values":             1,
		"a thread without an effort still reads the plan":          1,
		"a refused plan read is not asked again on another socket": 1,
	}
	for _, tc := range []struct {
		name   string
		d      daemon
		mode   string
		input  []byte
		args   []string
		chmod  os.FileMode
		expect []string
	}{
		{"a prompt does not ask", daemon{}, "agent-observe-codex", hook("UserPromptSubmit"), nil, 0, []string{"UserPromptSubmit:working"}},
		{"a start reads no plan", daemon{replies: map[string]any{"account/rateLimits/read": limits}}, "agent-observe-codex", hook("SessionStart"), nil, 0,
			[]string{"SessionStart:", "query:idle"}},
		{"a start gives the daemon's state", daemon{replies: map[string]any{"thread/read": thread(map[string]any{"type": "active", "activeFlags": []string{"waitingOnApproval"}}, "gpt-5.6-luna", "high")}},
			"agent-observe-codex", hook("SessionStart"), nil, 0, []string{"SessionStart:", "query:waiting_permission"}},
		{"a busy daemon is skipped", daemon{busy: true}, "agent-observe-codex", hook("SessionStart"), nil, 0, []string{"SessionStart:", "query:idle"}},
		{"a stale socket is skipped", daemon{stale: true}, "agent-observe-codex", hook("SessionStart"), nil, 0, []string{"SessionStart:", "query:idle"}},
		{"the daemon directory must be private", daemon{}, "agent-observe-codex", hook("SessionStart"), nil, 0o755, []string{"SessionStart:"}},
		{"a thread without an effort still reads the plan", daemon{replies: map[string]any{
			"thread/read":             thread(map[string]any{"type": "idle"}, "gpt-5.6-luna", nil),
			"account/rateLimits/read": limits}},
			"agent-observe-codex", hook("Stop"), nil, 0, []string{"Stop:idle", "query:", "plan:"}},
		{"a refused plan read is not asked again on another socket", daemon{second: true,
			replies: map[string]any{"thread/read": thread(map[string]any{"type": "idle"}, "gpt-5.6-luna", nil)},
			errors:  map[string]any{"account/rateLimits/read": map[string]any{"code": -32603, "message": "upstream"}}},
			"agent-observe-codex", hook("Stop"), nil, 0, []string{"Stop:idle", "query:"}},
		{"another thread reads no plan", daemon{second: true, replies: map[string]any{
			"thread/read":             map[string]any{"thread": map[string]any{"id": prompt, "model": "gpt-5.6-luna", "status": map[string]any{"type": "idle"}}},
			"account/rateLimits/read": limits}},
			"agent-observe-codex", hook("Stop"), nil, 0, []string{"Stop:idle"}},
		{"an unloaded thread reads no plan", daemon{replies: map[string]any{
			"thread/read":             thread(map[string]any{"type": "notLoaded"}, "gpt-5.6-luna", "high"),
			"account/rateLimits/read": limits}},
			"agent-observe-codex", hook("Stop"), nil, 0, []string{"Stop:idle"}},
		{"a failed plan read keeps the thread's values", daemon{omit: []string{"account/rateLimits/read"}}, "agent-observe-codex", hook("Stop"), nil, 0,
			[]string{"Stop:idle", "query:"}},
		{"the plan read has its own wait", daemon{replies: map[string]any{"account/rateLimits/read": limits}, delays: map[string]time.Duration{"account/rateLimits/read": time.Second}},
			"agent-observe-codex", hook("Stop"), nil, 0, []string{"Stop:idle", "query:", "plan:"}},
		{"a final turn without the thread's values", daemon{replies: map[string]any{
			"thread/read":       thread(map[string]any{"type": "idle"}, "", "high"),
			"thread/turns/list": map[string]any{"data": []any{map[string]any{"id": prompt, "status": "completed"}}}}},
			"agent-observe-codex-query", nil, []string{"3", session, prompt}, 0, []string{"query:idle", "codex_turn_final:idle"}},
		{"another turn gives no final", daemon{replies: map[string]any{
			"thread/turns/list": map[string]any{"data": []any{map[string]any{"id": session, "status": "completed"}}}}},
			"agent-observe-codex-query", nil, []string{"3", session, prompt}, 0, []string{"query:idle"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBox(t)
			b.start(&tc.d)
			if tc.chmod != 0 {
				must(t, os.Chmod(filepath.Join(b.dir, "codex-daemon-"+strconv.Itoa(os.Getuid())), tc.chmod))
			}
			b.run(tc.mode, tc.input, nil, tc.args...)
			if got := events(b.read()); !slices.Equal(got, tc.expect) {
				t.Fatalf("lines %v, want %v", got, tc.expect)
			}
			asked := 0
			for _, r := range b.requests() {
				if r.Method == "account/rateLimits/read" {
					asked++
				}
			}
			if asked != plans[tc.name] {
				t.Fatalf("%d plan reads, want %d", asked, plans[tc.name])
			}
		})
	}
}

// A write cut short (here by the file size limit, as by a full tmpfs) is
// taken back: no half line remains.
func TestAgentObserveShortWrite(t *testing.T) {
	prlimit, err := exec.LookPath("prlimit")
	if err != nil {
		t.Skip("prlimit is not installed")
	}
	b := newBox(t)
	line := `{"v":1,"event":"SessionEnd","pid":1,"ts":"2026-01-01T00:00:00Z"}` + "\n"
	events := filepath.Join(b.gen, "events.0.jsonl")
	must(t, os.WriteFile(events, []byte(line), 0o600))
	cmd := exec.Command(prlimit, fmt.Sprintf("--fsize=%d", len(line)+10), filepath.Join(b.bin, "agent-observe"))
	cmd.Env = []string{"YOLOCTL_AGENT_GEN=3", "AGENT_OBSERVE_TEST_ROOT=" + b.root, "AGENT_OBSERVE_TEST_TMP=" + b.tmp,
		"AGENT_OBSERVE_TEST_DAEMON_DIR=" + filepath.Join(b.dir, "codex-daemon-"),
		"AGENT_OBSERVE_TEST_PROMPT=" + filepath.Join(b.dir, "prompt")}
	cmd.Stdin = strings.NewReader(`{"hook_event_name":"Stop","session_id":"` + session + `"}`)
	must(t, cmd.Run())
	if data, _ := os.ReadFile(events); string(data) != line {
		t.Fatalf("events.0.jsonl: %q", data)
	}
}

// ---------------------------------------------------------------------------
// fill listens on path and never accepts, then connects until the listen
// queue is full: one more connection would wait for an accept.
func fill(t *testing.T, path string) {
	unix := func() int {
		fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC|syscall.SOCK_NONBLOCK, 0)
		must(t, err)
		t.Cleanup(func() { _ = syscall.Close(fd) })
		return fd
	}
	l := unix()
	must(t, syscall.Bind(l, &syscall.SockaddrUnix{Name: path}))
	must(t, syscall.Listen(l, 0))
	for range 64 {
		err := syscall.Connect(unix(), &syscall.SockaddrUnix{Name: path})
		if errors.Is(err, syscall.EAGAIN) {
			return
		}
		must(t, err)
	}
	t.Fatal("the listen queue did not fill")
}

// A fake Codex app-server: this test binary run as `codex app-server CONFIG
// SOCKET`, so the program's peer check accepts it.

type daemon struct {
	program  string
	replies  map[string]any
	delays   map[string]time.Duration
	ping     bool
	fragment bool
	// omit lists methods the daemon answers by hanging up.
	omit []string
	// stale leaves a socket nobody listens on before the daemon's.
	stale bool
	// busy puts a listener whose queue is full, which never accepts,
	// before the daemon's.
	busy bool
	// errors lists methods answered with this JSON-RPC error.
	errors map[string]any
	// second makes the daemon answer on a second socket after its first.
	second bool
}

type daemonConfig struct {
	Replies  map[string]json.RawMessage `json:"replies"`
	Delays   map[string]time.Duration   `json:"delays"`
	Ping     bool                       `json:"ping"`
	Fragment bool                       `json:"fragment"`
}

var requestIDs = map[string]string{"initialize": "initialize", "thread/read": "read-1",
	"thread/turns/list": "turn-1", "account/rateLimits/read": "limits-1"}

// requests are the requests the fake daemon received, in order.
func (b *box) requests() []request {
	data, _ := os.ReadFile(filepath.Join(b.dir, "daemon.json.requests"))
	var out []request
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var r request
		if len(line) > 0 {
			must(b.t, json.Unmarshal(line, &r))
			out = append(out, r)
		}
	}
	return out
}

type request struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func (b *box) start(d *daemon) {
	t := b.t
	replies := map[string]any{
		"initialize":        map[string]any{"userAgent": "codex-tui/0.165.0 (Linux)"},
		"thread/read":       map[string]any{"thread": map[string]any{"id": session, "model": "gpt-5.6-luna", "reasoningEffort": "high", "status": map[string]any{"type": "idle"}}},
		"thread/turns/list": map[string]any{"data": []any{}},
	}
	for k, v := range d.replies {
		replies[k] = v
	}
	for _, m := range d.omit {
		delete(replies, m)
	}
	c := daemonConfig{Replies: map[string]json.RawMessage{}, Delays: d.delays, Ping: d.ping, Fragment: d.fragment}
	for method, result := range replies {
		data, err := json.Marshal(map[string]any{"id": requestIDs[method], "result": result})
		must(t, err)
		c.Replies[method] = data
	}
	for method, e := range d.errors {
		data, err := json.Marshal(map[string]any{"id": requestIDs[method], "error": e})
		must(t, err)
		c.Replies[method] = data
	}
	config := filepath.Join(b.dir, "daemon.json")
	data, err := json.Marshal(c)
	must(t, err)
	must(t, os.WriteFile(config, data, 0o600))
	dir := filepath.Join(b.dir, "codex-daemon-"+strconv.Itoa(os.Getuid()))
	must(t, os.Mkdir(dir, 0o700))
	if d.stale {
		l, err := net.Listen("unix", filepath.Join(dir, "0"))
		must(t, err)
		l.(*net.UnixListener).SetUnlinkOnClose(false)
		must(t, l.Close())
	}
	if d.busy {
		fill(t, filepath.Join(dir, "0"))
	}
	program := d.program
	if program == "" {
		program = "codex"
	}
	self, err := os.Executable()
	must(t, err)
	// The process's first argument names the program the peer check sees.
	args := []string{"/usr/bin/" + program, "app-server", config, filepath.Join(dir, "1")}
	if d.second {
		args = append(args, filepath.Join(dir, "2"))
	}
	cmd := &exec.Cmd{Path: self, Args: args}
	stdin, err := cmd.StdinPipe()
	must(t, err)
	stdout, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	t.Cleanup(func() { _ = stdin.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() })
	ready, _ := bufio.NewReader(stdout).ReadString('\n')
	if ready != "READY\n" {
		t.Fatalf("fake daemon: %q", ready)
	}
}

func fakeCodex(configPath string, sockets []string) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		panic(err)
	}
	var c daemonConfig
	if err := json.Unmarshal(data, &c); err != nil {
		panic(err)
	}
	for _, path := range sockets {
		l, err := net.Listen("unix", path)
		if err != nil {
			panic(err)
		}
		go func() {
			for {
				conn, err := l.Accept()
				if err != nil {
					return
				}
				go func() {
					defer func() { _ = conn.Close() }()
					c.answer(conn)
				}()
			}
		}()
	}
	requests = configPath + ".requests"
	fmt.Println("READY")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

func frame(w io.Writer, data []byte, opcode byte, fin bool) error {
	head := []byte{opcode}
	if fin {
		head[0] |= 0x80
	}
	switch n := len(data); {
	case n < 126:
		head = append(head, byte(n))
	case n < 1<<16:
		head = append(head, 126, byte(n>>8), byte(n))
	default:
		head = append(head, 127)
		head = binary.BigEndian.AppendUint64(head, uint64(n))
	}
	_, err := w.Write(append(head, data...))
	return err
}

func (c *daemonConfig) message(w io.Writer, data []byte) error {
	if c.Ping {
		if err := frame(w, []byte("hello"), 0x9, true); err != nil {
			return err
		}
	}
	if c.Fragment && len(data) > 2 {
		if err := frame(w, data[:len(data)/2], 0x1, false); err != nil {
			return err
		}
		return frame(w, data[len(data)/2:], 0x0, true)
	}
	return frame(w, data, 0x1, true)
}

func (c *daemonConfig) answer(conn net.Conn) {
	r := bufio.NewReader(conn)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		if line == "\r\n" {
			break
		}
	}
	if _, err := conn.Write([]byte("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")); err != nil {
		return
	}
	for {
		opcode, payload, err := readFrame(r)
		if err != nil || opcode == 0x8 {
			return
		}
		if opcode != 0x1 {
			continue
		}
		var msg struct {
			ID     *string `json:"id"`
			Method string  `json:"method"`
		}
		if json.Unmarshal(payload, &msg) != nil || logRequest(payload) != nil {
			return
		}
		if msg.ID == nil {
			continue
		}
		time.Sleep(c.Delays[msg.Method])
		reply, ok := c.Replies[msg.Method]
		if !ok || c.message(conn, reply) != nil {
			return
		}
	}
}

// requests is the file each text frame the fake daemon receives is
// appended to, one per line.
var requests string

func logRequest(payload []byte) error {
	f, err := os.OpenFile(requests, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(append([]byte{}, payload...), '\n'))
	return errors.Join(err, f.Close())
}

func readFrame(r *bufio.Reader) (byte, []byte, error) {
	head := make([]byte, 2)
	if _, err := io.ReadFull(r, head); err != nil {
		return 0, nil, err
	}
	n := uint64(head[1] & 0x7f)
	switch n {
	case 126:
		b := make([]byte, 2)
		if _, err := io.ReadFull(r, b); err != nil {
			return 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(b))
	case 127:
		b := make([]byte, 8)
		if _, err := io.ReadFull(r, b); err != nil {
			return 0, nil, err
		}
		n = binary.BigEndian.Uint64(b)
	}
	mask := make([]byte, 4)
	if _, err := io.ReadFull(r, mask); err != nil {
		return 0, nil, err
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	for i := range payload {
		payload[i] ^= mask[i%4]
	}
	return head[0] & 0x0f, payload, nil
}

// The untracked writer keeps one atomic sample beside the private foreground
// witness. A status line replaces both selection fields and a switch without
// a full read withdraws them. The sample never carries the transient IDs.
func TestAgentObserveUntrackedSnapshot(t *testing.T) {
	b := newBox(t)
	selector := strings.Repeat("d", 64)
	leaf := filepath.Join(b.root, "launch-"+selector)
	must(t, os.Mkdir(leaf, 0o700))
	env := map[string]string{observe.EnvGeneration: "-", observe.EnvLaunch: selector}
	run := func(mode, payload string) {
		t.Helper()
		if result := b.run(mode, []byte(payload), env); result.code != 0 {
			t.Fatalf("%s: exit %d: %s", mode, result.code, result.stderr)
		}
	}
	read := func() (map[string]json.RawMessage, map[string]json.RawMessage) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(leaf, "snapshot.json"))
		must(t, err)
		if bytes.Contains(raw, []byte(session)) || bytes.Contains(raw, []byte(prompt)) || bytes.Contains(raw, []byte("private")) {
			t.Fatalf("sample retained private content: %s", raw)
		}
		var sample struct {
			Revision uint64
			Groups   map[string]json.RawMessage
		}
		must(t, json.Unmarshal(raw, &sample))
		witnessRaw, err := os.ReadFile(filepath.Join(leaf, "recipe.json"))
		must(t, err)
		var witness map[string]json.RawMessage
		must(t, json.Unmarshal(witnessRaw, &witness))
		var revision uint64
		must(t, json.Unmarshal(witness["revision"], &revision))
		if sample.Revision == 0 || revision != sample.Revision {
			t.Fatalf("torn sample, revisions %d and %d", sample.Revision, revision)
		}
		return sample.Groups, witness
	}
	run("agent-observe", `{"hook_event_name":"SessionStart","session_id":"`+session+`","source":"startup"}`)
	run("agent-statusline", `{"session_id":"`+session+`","model":{"id":"model-a"},"effort":{"level":"high"},"version":"2.1.312"}`)
	groups, _ := read()
	if !bytes.Contains(groups["selection"], []byte(`"model":"model-a"`)) || !bytes.Contains(groups["selection"], []byte(`"effort":"high"`)) {
		t.Fatalf("selection: %s", groups["selection"])
	}
	run("agent-observe", `{"hook_event_name":"PostModelSwitch","session_id":"`+session+`","to_model":{"id":"model-b"}}`)
	groups, _ = read()
	if bytes.Contains(groups["selection"], []byte(`"model":`)) || bytes.Contains(groups["selection"], []byte(`"effort":`)) || groups["version"] == nil {
		t.Fatalf("switch retained a pair or erased the version: %+v", groups)
	}
	run("agent-statusline", `{"session_id":"`+session+`","model":{"id":"model-b"},"effort":{"level":null}}`)
	groups, _ = read()
	if !bytes.Contains(groups["selection"], []byte(`"effort_kind":"default"`)) {
		t.Fatalf("default effort: %s", groups["selection"])
	}
	run("agent-observe", `{"hook_event_name":"UserPromptSubmit","session_id":"`+session+`","prompt_id":"`+prompt+`","prompt":"private input"}`)
	run("agent-observe", `{"hook_event_name":"StopFailure","session_id":"`+session+`","prompt_id":"`+prompt+`","error":"model_not_found"}`)
	groups, witness := read()
	if !bytes.Contains(groups["state"], []byte(`"error_code":"model_not_found"`)) || !bytes.Contains(witness["prompt"], []byte(prompt)) {
		t.Fatalf("typed failure %s, witness %s", groups["state"], witness["prompt"])
	}
	// No report from a separate process may replace the foreground through
	// a stop callback alone.
	run("agent-observe", `{"hook_event_name":"Stop","session_id":"`+prompt+`","prompt_id":"`+session+`"}`)
	groups, _ = read()
	if !bytes.Contains(groups["state"], []byte(`"error_code":"model_not_found"`)) {
		t.Fatalf("another process replaced the foreground state: %s", groups["state"])
	}
}
