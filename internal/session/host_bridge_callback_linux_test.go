package session

import (
	"bufio"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// callbackFixture plays a sign-in program. In "own" mode it listens and runs
// open-url as its child; "launcher" puts sh between them; "foreign" only runs
// the helper for a port that another process holds. Like a real CLI it accepts
// only after open-url has returned, then counts the bytes it receives.
const callbackFixture = `import json, os, socket, subprocess, sys
helper, mode, port = sys.argv[1], sys.argv[2], int(sys.argv[3])
server = None
if mode != "foreign":
    server = socket.socket()
    server.bind(("127.0.0.1", 0))
    server.listen(4)
    port = server.getsockname()[1]
argv = [helper, "--callback-port", str(port), "http://127.0.0.1:9/authorize?state=fixture"]
if mode == "launcher":
    argv = ["sh", "-c", '"$@"; status=$?; exit $status', "sh"] + argv
child = subprocess.Popen(argv, stderr=subprocess.DEVNULL)
child.wait()
result = {"pid": os.getpid(), "child": child.pid, "port": port, "bytes": 0}
if server is not None:
    conn, _ = server.accept()
    while True:
        data = conn.recv(4096)
        if not data:
            break
        result["bytes"] += len(data)
print(json.dumps(result), flush=True)
`

// callbackSibling holds a listener for the "foreign" row.
const callbackSibling = `import socket, sys
server = socket.socket()
server.bind(("127.0.0.1", 0))
server.listen(4)
print(server.getsockname()[1], flush=True)
conn, _ = server.accept()
received = 0
while True:
    data = conn.recv(4096)
    if not data:
        break
    received += len(data)
print(received, flush=True)
`

type fixtureResult struct {
	PID   int `json:"pid"`
	Child int `json:"child"`
	Port  int `json:"port"`
	Bytes int `json:"bytes"`
}

func runCallbackFixture(t *testing.T, b *browserBridgeTest, directory, mode string, port int) (fixtureResult, callerCheck) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "python3", "-c", callbackFixture, filepath.Join(directory, "open-url"), mode, strconv.Itoa(port))
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Wait() }()

	line, err := b.reader.ReadBytes('\n')
	var request struct {
		URL          string `json:"url"`
		CallbackPort int    `json:"callback_port"`
	}
	if err != nil || decodeJSON(line, &request) != nil || request.CallbackPort == 0 {
		t.Fatalf("request=%q %v; %s", line, err, b.err.String())
	}
	// Acknowledge as a holder does when no host window takes the request.
	if _, err := b.in.Write([]byte(`{"error":"no managed host window"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	line, err = b.reader.ReadBytes('\n')
	var report struct {
		Caller *callerCheck `json:"caller"`
	}
	if err != nil || decodeJSON(line, &report) != nil || report.Caller == nil || !report.Caller.valid() {
		t.Fatalf("caller report=%q %v; %s", line, err, b.err.String())
	}
	var result fixtureResult
	if err := json.NewDecoder(out).Decode(&result); err != nil {
		t.Fatalf("fixture result: %v", err)
	}
	if report.Caller.Port != result.Port || request.CallbackPort != result.Port {
		t.Fatalf("port: request %d report %d fixture %d", request.CallbackPort, report.Caller.Port, result.Port)
	}
	return result, *report.Caller
}

// These are local processes in one confinement domain, not a managed SSH
// route into a confined box; scripts/smoke/oauth-callback.sh checks that.
func TestBrowserBridgeObservesCallbackCaller(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh unavailable")
	}
	directory := browserTestDirectory(t)
	b := startTestBrowserBridge(t, directory)

	t.Run("own listener", func(t *testing.T) {
		result, check := runCallbackFixture(t, b, directory, "own", 0)
		if check.Peer != result.Child || check.Parent != result.PID || check.Listen != "ok" || check.Accepted != "ok" {
			t.Fatalf("check=%+v fixture=%+v", check, result)
		}
		if result.Bytes != 0 {
			t.Fatalf("fixture received %d bytes before any delivery", result.Bytes)
		}
	})

	t.Run("intervening launcher", func(t *testing.T) {
		result, check := runCallbackFixture(t, b, directory, "launcher", 0)
		// The helper's parent is sh, which holds no listener.
		if check.Parent != result.Child || check.Listen != "mismatch" || check.Accepted == "ok" || result.Bytes != 0 {
			t.Fatalf("check=%+v fixture=%+v", check, result)
		}
	})

	t.Run("sibling listener", func(t *testing.T) {
		sibling := exec.CommandContext(t.Context(), "python3", "-c", callbackSibling)
		out, err := sibling.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := sibling.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = sibling.Wait() }()
		lines := bufio.NewScanner(out)
		if !lines.Scan() {
			t.Fatal("sibling did not listen")
		}
		port, _ := strconv.Atoi(strings.TrimSpace(lines.Text()))
		result, check := runCallbackFixture(t, b, directory, "foreign", port)
		if check.Peer != result.Child || check.Parent != result.PID || check.Listen != "mismatch" || check.Accepted != "mismatch" {
			t.Fatalf("check=%+v fixture=%+v", check, result)
		}
		if !lines.Scan() || lines.Text() != "0" {
			t.Fatalf("sibling received %q bytes", lines.Text())
		}
	})

	b.stop(t, false)
}

func TestBrowserHelperRejectsInvalidCallbackPort(t *testing.T) {
	directory := browserTestDirectory(t)
	b := startTestBrowserBridge(t, directory)
	for _, port := range []string{"0", "65536", "-1", "x", ""} {
		out, err := exec.CommandContext(t.Context(), filepath.Join(directory, "open-url"), "--callback-port", port, "https://example.test/").CombinedOutput()
		if err == nil || !strings.Contains(string(out), "--callback-port needs a port") {
			t.Fatalf("port %q: %v %s", port, err, out)
		}
	}
	b.stop(t, false)
}
