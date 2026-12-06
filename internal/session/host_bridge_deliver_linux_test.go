package session

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/hostintegration"
)

// deliverFixture plays the program that opened the page: it serves argv[2]'s routes
// (path → [status, Location or body]), logs every connection it accepts
// (request line, Host, bytes received; status 0 closes without answering) and
// then asks the browser for a page
// through the real helper, so the bridge sees an approvable request.
const deliverFixture = `import json, socket, subprocess, sys, threading
helper, routes = sys.argv[1], json.loads(sys.argv[2])
server = socket.socket()
server.bind(("127.0.0.1", 0))
server.listen(16)
port = server.getsockname()[1]
print(json.dumps({"port": port}), flush=True)
def serve():
    while True:
        conn, _ = server.accept()
        data = b""
        try:
            while b"\r\n\r\n" not in data:
                chunk = conn.recv(4096)
                if not chunk:
                    break
                data += chunk
        except OSError:
            pass
        head = data.split(b"\r\n")
        line = head[0].decode(errors="replace") if data else ""
        host = next((h[6:].decode() for h in head if h.lower().startswith(b"host: ")), "")
        print(json.dumps({"request": line, "host": host, "bytes": len(data)}), flush=True)
        if not data:
            conn.close()
            continue
        path = line.split(" ")[1].split("?")[0]
        status, value = routes.get(path, [404, "missing"])
        if status == 0:
            conn.close()
            continue
        if status == -1:
            conn.sendall(value.encode("latin-1"))
        elif status in (301, 302, 303, 307, 308):
            reply = "HTTP/1.1 %d Found\r\nLocation: %s\r\nContent-Length: 0\r\n\r\n" % (status, value.replace("PORT", str(port)))
            conn.sendall(reply.encode())
        elif value == "CHUNKED":
            conn.sendall(b"HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nTransfer-Encoding: chunked\r\n\r\n4\r\nsign\r\n2;name=value\r\ned\r\n0\r\nX-Trailer: yes\r\n\r\n")
        else:
            body = (value * 2097152 if value == "B" else value).encode()
            conn.sendall(b"HTTP/1.1 %d OK\r\nContent-Type: text/html\r\nContent-Length: %d\r\n\r\n" % (status, len(body)) + body)
        conn.close()
threading.Thread(target=serve, daemon=True).start()
subprocess.run([helper, "--callback-port", str(port), "http://127.0.0.1:9/authorize?state=s"], capture_output=True)
sys.stdin.readline()
`

type deliverOutcome struct {
	connects int
	done     map[string]any
	body     []byte
	lines    []string // every bridge→holder line of the exchange
}

// deliver runs one approved reply through the real bridge; verdict decides
// each connection like the holder would.
func deliver(t *testing.T, b *browserBridgeTest, directory string, routes map[string][2]any, target string, approve bool, verdict func(n int) bool) (deliverOutcome, []map[string]any) {
	t.Helper()
	return deliverWith(t, b, directory, routes, target, approve, verdict, nil)
}

// deliverRaw sends a deliver line with overridden target or authority.
func deliverRaw(t *testing.T, b *browserBridgeTest, directory string, overrides map[string]string) (deliverOutcome, []map[string]any) {
	t.Helper()
	return deliverWith(t, b, directory, map[string][2]any{"/cb": {200, "never"}}, "/cb", true, func(int) bool { return true }, overrides)
}

func deliverWith(t *testing.T, b *browserBridgeTest, directory string, routes map[string][2]any, target string, approve bool, verdict func(n int) bool, overrides map[string]string) (deliverOutcome, []map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(routes)
	cmd := exec.CommandContext(t.Context(), "python3", "-c", deliverFixture, filepath.Join(directory, "open-url"), string(raw))
	stdin, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	fixture := bufio.NewReader(out)
	var started struct{ Port int }
	if l, err := fixture.ReadBytes('\n'); err != nil || json.Unmarshal(l, &started) != nil {
		t.Fatalf("fixture start %q %v", l, err)
	}
	if line, err := b.reader.ReadBytes('\n'); err != nil || !strings.Contains(string(line), `"callback_port"`) {
		t.Fatalf("request %q %v", line, err)
	}
	answer := `{"callback":"declined"}`
	if approve {
		answer = `{"callback":"approved","port":` + itoa(started.Port) + `}`
	}
	_, _ = io.WriteString(b.in, answer+"\n")
	fields := map[string]any{"op": "deliver", "id": "T1", "port": started.Port, "target": target,
		"authority": "localhost:" + itoa(started.Port)}
	for k, v := range overrides {
		fields[k] = v
	}
	req, _ := json.Marshal(fields)
	_, _ = b.in.Write(append(req, '\n'))
	var o deliverOutcome
	for o.done == nil {
		line, err := b.reader.ReadSlice('\n')
		if err != nil {
			t.Fatalf("bridge: %v; %s", err, b.err.String())
		}
		o.lines = append(o.lines, string(line))
		var msg map[string]any
		if err := json.Unmarshal(line, &msg); err != nil {
			t.Fatal(err)
		}
		switch msg["op"] {
		case "connect":
			o.connects++
			v, _ := json.Marshal(map[string]any{"op": "verdict", "id": "T1", "conn": msg["conn"], "ok": verdict(o.connects)})
			_, _ = b.in.Write(append(v, '\n'))
		case "body":
			chunk, _ := base64.StdEncoding.DecodeString(msg["data"].(string))
			o.body = append(o.body, chunk...)
		case "done":
			o.done = msg
		}
	}
	_, _ = io.WriteString(stdin, "end\n")
	_ = stdin.Close()
	var seen []map[string]any
	for {
		l, err := fixture.ReadBytes('\n')
		if err != nil {
			break
		}
		var v map[string]any
		if json.Unmarshal(l, &v) == nil {
			seen = append(seen, v)
		}
	}
	_ = cmd.Wait()
	return o, seen
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func requests(seen []map[string]any) []string {
	var out []string
	for _, v := range seen {
		if r, _ := v["request"].(string); r != "" {
			out = append(out, r)
		}
	}
	return out
}

func TestBridgeDeliversOneVerifiedReply(t *testing.T) {
	directory := browserTestDirectory(t)
	b := startTestBrowserBridge(t, directory)
	// Read each bridge record with the production holder's buffer and delimiter.
	b.reader = bufio.NewReaderSize(b.reader, 2*hostintegration.MaxURLBytes+2048)
	always := func(int) bool { return true }

	t.Run("codex success redirect stays in the box", func(t *testing.T) {
		o, seen := deliver(t, b, directory, map[string][2]any{"/cb": {302, "/success?id_token=SECRET"}, "/success": {200, "signed in"}},
			"/cb?code=c&state=s", true, always)
		r := requests(seen)
		if o.connects != 2 || o.done["kind"] != "page" || string(o.body) != "signed in" || len(r) != 2 ||
			r[0] != "GET /cb?code=c&state=s HTTP/1.1" || r[1] != "GET /success?id_token=SECRET HTTP/1.1" {
			t.Fatalf("outcome %+v requests %q", o, r)
		}
		for _, v := range seen {
			if h, _ := v["host"].(string); h != "" && !strings.HasPrefix(h, "localhost:") {
				t.Fatalf("Host %q", h)
			}
		}
		for _, line := range o.lines {
			if strings.Contains(line, "SECRET") || strings.Contains(line, "/success") {
				t.Fatalf("local redirect left the box: %s", line)
			}
		}
	})

	t.Run("outward redirect goes back unchanged", func(t *testing.T) {
		o, seen := deliver(t, b, directory, map[string][2]any{"/cb": {302, "https://idp.example/done?x=1"}}, "/cb?code=c", true, always)
		if o.connects != 1 || o.done["kind"] != "outward" || o.done["location"] != "https://idp.example/done?x=1" || len(requests(seen)) != 1 {
			t.Fatalf("%+v %q", o.done, requests(seen))
		}
	})

	t.Run("redirect ignores the intermediate content type", func(t *testing.T) {
		const response = "HTTP/1.1 302 Found\r\nLocation: /done\r\nContent-Type: text/plain; title=\"café\"\r\n\r\n"
		o, seen := deliver(t, b, directory, map[string][2]any{"/cb": {-1, response}, "/done": {200, "ok"}}, "/cb", true, always)
		if got := requests(seen); len(got) != 2 || got[1] != "GET /done HTTP/1.1" || o.done["kind"] != "page" || string(o.body) != "ok" {
			t.Fatalf("outcome %v, requests %q", o.done, got)
		}
	})

	t.Run("final page with an opaque content type parameter", func(t *testing.T) {
		for _, title := range []string{"café", strings.Repeat("é", 80)} {
			response := "HTTP/1.1 200 OK\r\nContent-Type: text/plain; title=\"" + title + "\"; charset=utf-8\r\nContent-Length: 2\r\n\r\nok"
			o, seen := deliver(t, b, directory, map[string][2]any{"/cb": {-1, response}}, "/cb", true, always)
			if got := requests(seen); len(got) != 1 || got[0] != "GET /cb HTTP/1.1" || o.done["kind"] != "page" || o.done["status"] != float64(200) || string(o.body) != "ok" {
				t.Fatalf("outcome %v, body %q, requests %q", o.done, o.body, got)
			}
			contentType, _ := o.done["content_type"].(string)
			mediaType, params, err := mime.ParseMediaType(contentType)
			if err != nil || mediaType != "text/plain" || params["charset"] != "utf-8" || len(contentType) > 256 {
				t.Fatalf("unusable content type %q: %v", contentType, err)
			}
		}
	})

	t.Run("outward URL size and subsequent delivery", func(t *testing.T) {
		const prefix = "https://idp.example/"
		for _, size := range []int{hostintegration.MaxURLBytes + 1, hostintegration.MaxURLBytes} {
			location := prefix + strings.Repeat("x", size-len(prefix))
			o, seen := deliver(t, b, directory, map[string][2]any{"/cb": {302, location}}, "/cb", true, always)
			if o.connects != 1 || len(requests(seen)) != 1 {
				t.Fatalf("size %d: %d connections, requests %q", size, o.connects, requests(seen))
			}
			if size > hostintegration.MaxURLBytes {
				if o.done["kind"] != "unshown" || o.done["location"] != nil || len(o.body) != 0 {
					t.Fatalf("size %d: got %v, want the page withheld", size, o.done["kind"])
				}
			} else if o.done["kind"] != "outward" || o.done["location"] != location {
				t.Fatalf("size %d: got %v, want the original outward location", size, o.done["kind"])
			}
		}
	})

	t.Run("nested relative redirect", func(t *testing.T) {
		o, seen := deliver(t, b, directory, map[string][2]any{"/x/y/cb": {302, "../success"}, "/x/success": {200, "ok"}}, "/x/y/cb?code=c", true, always)
		if r := requests(seen); o.done["kind"] != "page" || len(r) != 2 || r[1] != "GET /x/success HTTP/1.1" {
			t.Fatalf("%+v %q", o.done, r)
		}
	})

	t.Run("escaped redirect path and query remain literal", func(t *testing.T) {
		o, seen := deliver(t, b, directory, map[string][2]any{"/cb": {302, "/%2e%2e/success?state=%2f#ignored"}, "/%2e%2e/success": {200, "ok"}}, "/cb", true, always)
		if r := requests(seen); o.done["kind"] != "page" || len(r) != 2 || r[1] != "GET /%2e%2e/success?state=%2f HTTP/1.1" {
			t.Fatalf("%+v %q", o.done, r)
		}
	})

	t.Run("invalid redirect authority leaves the page unshown", func(t *testing.T) {
		o, seen := deliver(t, b, directory, map[string][2]any{"/cb": {302, "http://[127.0.0.1]:PORT/next"}}, "/cb", true, always)
		if r := requests(seen); o.done["kind"] != "unshown" || o.connects != 1 || len(r) != 1 {
			t.Fatalf("%+v %q", o.done, r)
		}
	})

	t.Run("chunked page keeps body and content type", func(t *testing.T) {
		o, _ := deliver(t, b, directory, map[string][2]any{"/cb": {200, "CHUNKED"}}, "/cb", true, always)
		if o.done["kind"] != "page" || o.done["content_type"] != "text/plain" || string(o.body) != "signed" {
			t.Fatalf("%+v body %q", o.done, o.body)
		}
	})

	t.Run("relative redirects preserve literal path segments", func(t *testing.T) {
		for _, tc := range []struct{ location, path string }{
			{"done;", "/a/done;"},
			{"done;mode=1", "/a/done;mode=1"},
			{"..;mode=1", "/a/..;mode=1"},
			{"x//done", "/a/x//done"},
			{"x//../done", "/a/x/done"},
		} {
			o, seen := deliver(t, b, directory, map[string][2]any{"/a/start": {302, tc.location}, tc.path: {200, "ok"}}, "/a/start", true, always)
			if r := requests(seen); o.done["kind"] != "page" || len(r) != 2 || r[1] != "GET "+tc.path+" HTTP/1.1" {
				t.Fatalf("Location %q: %+v %q", tc.location, o.done, r)
			}
		}
	})

	t.Run("loop stops before the repeated GET", func(t *testing.T) {
		o, seen := deliver(t, b, directory, map[string][2]any{"/cb": {302, "/b"}, "/b": {302, "/cb?code=c"}}, "/cb?code=c", true, always)
		if o.done["kind"] != "unshown" || !strings.Contains(o.done["reason"].(string), "loop") || len(requests(seen)) != 2 || o.connects != 2 {
			t.Fatalf("%+v %q", o.done, requests(seen))
		}
	})

	t.Run("ten local hops at most", func(t *testing.T) {
		routes := map[string][2]any{}
		for i := 0; i < 12; i++ {
			routes["/h"+itoa(i)] = [2]any{302, "/h" + itoa(i+1)}
		}
		o, seen := deliver(t, b, directory, routes, "/h0", true, always)
		if o.done["kind"] != "unshown" || !strings.Contains(o.done["reason"].(string), "ten") || len(requests(seen)) != 11 {
			t.Fatalf("%+v %d", o.done, len(requests(seen)))
		}
	})

	t.Run("too large page is reported, not relayed", func(t *testing.T) {
		o, _ := deliver(t, b, directory, map[string][2]any{"/cb": {200, "B"}}, "/cb?code=c", true, always)
		if o.done["kind"] != "page" || o.done["too_large"] != true || len(o.body) != 0 {
			t.Fatalf("%+v body %d", o.done, len(o.body))
		}
	})

	t.Run("refused verdict sends nothing", func(t *testing.T) {
		o, seen := deliver(t, b, directory, map[string][2]any{"/cb": {200, "never"}}, "/cb?code=c", true, func(int) bool { return false })
		if o.done["kind"] != "error" || o.done["reason"] != "not verified" || len(requests(seen)) != 0 {
			t.Fatalf("%+v %v", o.done, seen)
		}
		for _, v := range seen {
			if v["bytes"].(float64) != 0 {
				t.Fatalf("bytes reached the program: %v", v)
			}
		}
	})

	t.Run("refused second hop sends nothing on it", func(t *testing.T) {
		o, seen := deliver(t, b, directory, map[string][2]any{"/cb": {302, "/next"}, "/next": {200, "never"}}, "/cb?code=c", true,
			func(n int) bool { return n == 1 })
		// The first hop reached the program: delivered, its page not shown.
		if r := requests(seen); o.done["kind"] != "unshown" || len(r) != 1 || o.connects != 2 {
			t.Fatalf("%+v %q", o.done, r)
		}
	})

	t.Run("response headers and informational status", func(t *testing.T) {
		const ok = "HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nContent-Length: 2\r\n\r\nok"
		for _, tc := range []struct {
			name, response, kind string
		}{
			{"continue before final response", "HTTP/1.1 100 Continue\r\n\r\n" + ok, "page"},
			{"early hints is unshown", "HTTP/1.1 103 Early Hints\r\n\r\n" + ok, "unshown"},
			{"malformed field after status", "HTTP/1.1 200 OK\r\ninvalid field\r\nContent-Type: text/html\r\n\r\n", "unshown"},
			{"folded field after status", "HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\n continuation\r\n\r\n", "unshown"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				o, seen := deliver(t, b, directory, map[string][2]any{"/cb": {-1, tc.response}}, "/cb", true, always)
				if got := requests(seen); len(got) != 1 || o.connects != 1 || o.done["kind"] != tc.kind {
					t.Fatalf("requests %q, outcome %+v", got, o)
				}
				if tc.kind == "page" {
					if string(o.body) != "ok" || o.done["content_type"] != "text/plain" {
						t.Fatalf("page %+v, body %q", o.done, o.body)
					}
				} else if len(o.body) != 0 {
					t.Fatalf("unshown body %q", o.body)
				}
			})
		}
	})

	t.Run("an informational answer: delivered, its page not shown", func(t *testing.T) {
		o, seen := deliver(t, b, directory, map[string][2]any{"/cb": {101, "x"}}, "/cb?code=c", true, always)
		if r := requests(seen); o.done["kind"] != "unshown" || !strings.Contains(o.done["reason"].(string), "unusable") || len(r) != 1 || len(o.body) != 0 {
			t.Fatalf("%+v %q", o.done, r)
		}
	})

	t.Run("a program that closes before answering: outcome unknown, sent once", func(t *testing.T) {
		o, seen := deliver(t, b, directory, map[string][2]any{"/cb": {0, ""}}, "/cb?code=c", true, always)
		if r := requests(seen); o.done["kind"] != "unknown" || len(r) != 1 || o.connects != 1 {
			t.Fatalf("%+v %q", o.done, r)
		}
	})

	t.Run("a later page that closes: delivered, its page not shown", func(t *testing.T) {
		o, seen := deliver(t, b, directory, map[string][2]any{"/cb": {302, "/next"}, "/next": {0, ""}}, "/cb?code=c", true, always)
		if r := requests(seen); o.done["kind"] != "unshown" || len(r) != 2 || o.connects != 2 {
			t.Fatalf("%+v %q", o.done, r)
		}
	})

	t.Run("https redirect goes back to the browser", func(t *testing.T) {
		o, _ := deliver(t, b, directory, map[string][2]any{"/cb": {302, "https://127.0.0.1:PORT/secure"}}, "/cb?code=c", true, always)
		if o.done["kind"] != "outward" || o.connects != 1 {
			t.Fatalf("%+v", o.done)
		}
	})

	t.Run("a line feed in the target or Host sends nothing", func(t *testing.T) {
		for _, bad := range []map[string]string{{"target": "/cb\r\nX-Injected: 1"}, {"authority": "localhost:1\r\nX: y"}, {"target": "cb"}} {
			o, seen := deliverRaw(t, b, directory, bad)
			if o.done["kind"] != "error" || o.connects != 0 || len(requests(seen)) != 0 {
				t.Fatalf("%v: %+v %v", bad, o.done, seen)
			}
		}
	})

	t.Run("no approval, no delivery", func(t *testing.T) {
		o, seen := deliver(t, b, directory, map[string][2]any{"/cb": {200, "never"}}, "/cb?code=c", false, always)
		if o.done["kind"] != "error" || o.done["reason"] != "not approved" || o.connects != 0 || len(requests(seen)) != 0 {
			t.Fatalf("%+v %v", o.done, seen)
		}
	})
	b.stop(t, false)
}
