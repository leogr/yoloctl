package session

import (
	"bufio"
	"encoding/json"
	"io"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// callbackFixture plays a program that opened the page: it listens, runs open-url as its
// child, then (after the holder's answer) asks to proceed and reports the
// helper's output and the bytes its listener received.
const callbackFixture = `import json, os, socket, subprocess, sys, threading
helper = sys.argv[1]
server = socket.socket()
server.bind(("127.0.0.1", 0))
server.listen(4)
port = server.getsockname()[1]
received = []
def accept():
    conn, _ = server.accept()
    n = 0
    while True:
        data = conn.recv(4096)
        if not data:
            break
        n += len(data)
    received.append(n)
threading.Thread(target=accept, daemon=True).start()
first = subprocess.run([helper, "--callback-port", str(port), "http://127.0.0.1:9/authorize?state=fixture"], capture_output=True, text=True)
print(json.dumps({"pid": os.getpid(), "port": port, "first": first.returncode}), flush=True)
sys.stdin.readline()
proceed = subprocess.run([helper, "--callback-port", str(port), "--proceed"], capture_output=True, text=True)
again = subprocess.run([helper, "--callback-port", str(port), "--proceed"], capture_output=True, text=True)
for _ in range(100):
    if received or proceed.returncode:
        break
    threading.Event().wait(0.05)
print(json.dumps({"proceed": proceed.returncode, "verdict": proceed.stdout.strip(), "error": proceed.stderr.strip(),
                  "again": again.returncode, "again_error": again.stderr.strip(), "bytes": received}), flush=True)
`

func TestBrowserBridgeCallbackProofLines(t *testing.T) {
	directory := browserTestDirectory(t)
	b := startTestBrowserBridge(t, directory)
	for _, approve := range []bool{true, false} {
		cmd := exec.CommandContext(t.Context(), "python3", "-c", callbackFixture, filepath.Join(directory, "open-url"))
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		lines := bufio.NewReader(out)

		line, err := b.reader.ReadBytes('\n')
		var request struct {
			URL          string      `json:"url"`
			CallbackPort int         `json:"callback_port"`
			Helper       *boxProcess `json:"helper"`
		}
		if err != nil || decodeJSON(line, &request) != nil || request.CallbackPort == 0 || request.Helper == nil ||
			request.Helper.PID <= 1 || request.Helper.Start == 0 {
			t.Fatalf("request=%q %v; %s", line, err, b.err.String())
		}
		answer := `{"callback":"declined"}`
		if approve {
			answer = `{"callback":"approved","port":` + strconv.Itoa(request.CallbackPort) + `}`
		}
		if _, err := io.WriteString(b.in, answer+"\n"); err != nil {
			t.Fatal(err)
		}
		var first struct{ PID, Port, First int }
		if l, err := lines.ReadBytes('\n'); err != nil || json.Unmarshal(l, &first) != nil || first.Port != request.CallbackPort || first.First != 0 {
			t.Fatalf("fixture first=%q %v", l, err)
		}
		if _, err := io.WriteString(stdin, "go\n"); err != nil {
			t.Fatal(err)
		}
		if approve {
			line, err = b.reader.ReadBytes('\n')
			var connect struct {
				Connect *struct{ Port, Local int } `json:"connect"`
			}
			if err != nil || json.Unmarshal(line, &connect) != nil || connect.Connect == nil ||
				connect.Connect.Port != first.Port || connect.Connect.Local <= 0 {
				t.Fatalf("connect=%q %v", line, err)
			}
			// The fixture's listener has accepted; the bridge sent nothing.
			time.Sleep(100 * time.Millisecond)
			if _, err := io.WriteString(b.in, `{"verdict":"ok"}`+"\n"); err != nil {
				t.Fatal(err)
			}
		}
		var final struct {
			Proceed    int    `json:"proceed"`
			Verdict    string `json:"verdict"`
			Error      string `json:"error"`
			Again      int    `json:"again"`
			AgainError string `json:"again_error"`
			Bytes      []int  `json:"bytes"`
		}
		l, err := lines.ReadBytes('\n')
		if err != nil || json.Unmarshal(l, &final) != nil {
			t.Fatalf("fixture final=%q %v", l, err)
		}
		_ = cmd.Wait()
		if approve {
			if final.Proceed != 0 || final.Verdict != "ok" || len(final.Bytes) != 1 || final.Bytes[0] != 0 {
				t.Fatalf("approved: %+v", final)
			}
		} else if final.Proceed == 0 || !strings.Contains(final.Error, "no approved browser reply") {
			t.Fatalf("not approved: %+v", final)
		}
		// One approval allows one check.
		if final.Again == 0 || !strings.Contains(final.AgainError, "no approved browser reply") {
			t.Fatalf("second proceed: %+v", final)
		}
	}
	b.stop(t, false)
}

func TestBrowserHelperRejectsInvalidCallbackPort(t *testing.T) {
	directory := browserTestDirectory(t)
	b := startTestBrowserBridge(t, directory)
	for _, args := range [][]string{
		{"--callback-port", "0", "https://example.test/"},
		{"--callback-port", "65536", "https://example.test/"},
		{"--callback-port", "x", "https://example.test/"},
		{"--callback-port", "", "https://example.test/"},
	} {
		out, err := exec.CommandContext(t.Context(), filepath.Join(directory, "open-url"), args...).CombinedOutput()
		if err == nil || !strings.Contains(string(out), "--callback-port needs a port") {
			t.Fatalf("%q: %v %s", args, err, out)
		}
	}
	if out, err := exec.CommandContext(t.Context(), filepath.Join(directory, "open-url"), "--callback-port", strconv.Itoa(1455), "--proceed", "https://x.test/").CombinedOutput(); err == nil {
		t.Fatalf("proceed with a URL: %s", out)
	}
	b.stop(t, false)
}
