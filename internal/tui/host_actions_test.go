package tui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"
	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/hostintegration"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/terminal"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui/term"
	xterm "golang.org/x/term"
)

const testImagePath = "/tmp/yoloctl-image-0123456789ABCDEFG/clipboard.png"

// A real CLI-child process with an inherited private socket and ordinary PTY
// input. Deliberately independent wire constants exercise the protocol boundary.
func TestHostIntegrationChild(t *testing.T) {
	mode := os.Getenv("YOLOCTL_TEST_HOST_MODE")
	if mode == "" {
		return
	}
	f, err := termio.InheritedView()
	if err != nil || f == nil {
		os.Exit(71)
	}
	defer func() { _ = f.Close() }()
	if _, err := xterm.MakeRaw(0); err != nil {
		os.Exit(72)
	}
	send := func(kind byte, p []byte) {
		var header [3]byte
		header[0] = kind
		binary.BigEndian.PutUint16(header[1:], uint16(len(p)))
		if _, err := f.Write(append(header[:], p...)); err != nil {
			os.Exit(73)
		}
	}
	recv := func() (byte, []byte, error) {
		var header [3]byte
		if _, err := io.ReadFull(f, header[:]); err != nil {
			return 0, nil, err
		}
		p := make([]byte, int(binary.BigEndian.Uint16(header[1:])))
		_, err := io.ReadFull(f, p)
		return header[0], p, err
	}
	send('h', []byte{6})
	if k, _, err := recv(); k != 'v' || err != nil {
		os.Exit(74)
	}
	vt, err := terminal.New(6, 80, 0, nil)
	if err != nil {
		os.Exit(75)
	}
	if mode != "legacy" {
		_, _ = vt.Write([]byte("\x1b[>31u"))
	}
	_, _ = vt.Write([]byte("\x1b[?2004hREADY"))
	snapshot, err := vt.Snapshot()
	if err != nil {
		os.Exit(76)
	}
	bundle, _ := controller.ExecutableIdentity()
	meta, _ := json.Marshal(map[string]any{"Bundle": bundle, "Core": terminal.CoreIdentity(), "Session": "host-fixture", "Client": "client", "SnapshotBytes": len(snapshot), "ImagePaste": mode != "old-program-set"})
	send('b', meta)
	for len(snapshot) > 0 {
		n := min(len(snapshot), 32768)
		send('s', snapshot[:n])
		snapshot = snapshot[n:]
	}
	send('S', nil)
	path := os.Getenv("YOLOCTL_TEST_HOST_CAPTURE")
	if mode == "browser" || mode == "browser-callback" {
		// Plausible action text on stdout cannot become a host request.
		_, _ = os.Stdout.WriteString("{\"id\":\"forged\",\"url\":\"https://forged.invalid/\"}")
		r := session.BrowserRequest{ID: "0123456789ABCDEFG", URL: "https://example.org/approve-me"}
		if mode == "browser-callback" {
			r.CallbackPort, _ = strconv.Atoi(os.Getenv("YOLOCTL_TEST_CALLBACK_PORT"))
		}
		request, _ := json.Marshal(r)
		send('u', request)
	}
	metadataDone := make(chan struct{})
	go func() {
		defer close(metadataDone)
		var id string
		var image bytes.Buffer
		var replySequence uint64
		for {
			kind, p, err := recv()
			if err != nil {
				return
			}
			switch kind {
			case 'j':
				var v struct{ ID, Path string }
				_ = json.Unmarshal(p, &v)
				p, _ := json.Marshal(map[string]string{"id": v.ID, "path": "/workdir" + v.Path})
				send('J', p)
			case 'p':
				var v struct{ ID string }
				_ = json.Unmarshal(p, &v)
				id = v.ID
			case 'i':
				_, _ = image.Write(p)
			case 'I':
				_ = os.WriteFile(path+".png", image.Bytes(), 0o600)
				switch delay := os.Getenv("YOLOCTL_TEST_UPLOAD_DELAY"); delay {
				case "":
				case "never":
					continue // the holder never answers this upload
				default:
					d, _ := time.ParseDuration(delay)
					time.Sleep(d)
				}
				p, _ := json.Marshal(map[string]string{"id": id, "path": testImagePath})
				send('P', p)
			case 'k':
				// The view's claimed request: answer with a small page.
				var submit struct{ ID, Target, Authority string }
				_ = json.Unmarshal(p, &submit)
				_ = os.WriteFile(path+".submit", p, 0o600)
				body, _ := json.Marshal(map[string]string{"id": submit.ID, "op": "body", "data": base64.StdEncoding.EncodeToString([]byte("signed in"))})
				send('K', body)
				done, _ := json.Marshal(map[string]any{"id": submit.ID, "op": "done", "kind": "page", "status": 200, "content_type": "text/html"})
				send('K', done)
			case 'U':
				// A browser reply Receive first asks for verification; this
				// stand-in holder answers with the configured verdict.
				var answer struct {
					ID    string `json:"id"`
					Stage string `json:"stage"`
				}
				if json.Unmarshal(p, &answer) == nil && answer.Stage == "verify" {
					verdict := os.Getenv("YOLOCTL_TEST_VERDICT")
					if verdict == "" {
						verdict = "ok"
					}
					v, _ := json.Marshal(map[string]string{"id": answer.ID, "op": "verified", "kind": verdict, "reason": "the program on port 1 could not be checked"})
					send('K', v)
					continue
				}
				if err := os.WriteFile(path+".reply", p, 0o600); err != nil {
					os.Exit(77)
				}
				if mode == "browser-loop" {
					// Wake the viewer after the private reply has been captured.
					// A numbered data frame with no bytes leaves the screen alone.
					replySequence++
					send('d', binary.BigEndian.AppendUint64(nil, replySequence))
				}
			}
		}
	}()
	var input []byte
	var b [1]byte
	var requestID string
	sequence := 0
	for {
		if _, err := os.Stdin.Read(b[:]); err != nil {
			break
		}
		input = append(input, b[0])
		if mode == "browser-loop" {
			switch b[0] {
			case 'b':
				sequence++
				requestID = fmt.Sprintf("%016d", sequence)
				request, _ := json.Marshal(session.BrowserRequest{ID: requestID, URL: fmt.Sprintf("https://example.org/request-%d", sequence)})
				send('u', request)
			case 'c':
				// Holder timeout/cancellation, outside canonical VT events.
				send('x', []byte(requestID))
			}
		}
		if bytes.HasSuffix(input, []byte("END")) {
			break
		}
	}
	_ = os.WriteFile(path, input, 0o600)
	send('e', []byte{0, 0, 0, 0})
	_ = f.Close()
	<-metadataDone
	os.Exit(0)
}

type browserTestOutput struct {
	observedOutput
	frames chan struct{}
	offset int
}

func (w *browserTestOutput) Write(p []byte) (int, error) {
	n, err := w.observedOutput.Write(p)
	notifyHostView(w.frames)
	return n, err
}

func (w *browserTestOutput) contains(t *testing.T, vt *terminal.Terminal, text string) bool {
	t.Helper()
	w.mu.Lock()
	data := bytes.Clone(w.buf.Bytes()[w.offset:])
	w.offset = w.buf.Len()
	w.mu.Unlock()
	if _, err := vt.Write(data); err != nil {
		t.Fatal(err)
	}
	lines, err := vt.Lines(false, true, 0, 14)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(strings.Join(lines, "\n"), text)
}

// Use the real private-channel callback, event loop, host key reader and
// renderer. Direct model calls cannot detect a stuck watcher or a callback
// whose message never reaches a visible frame. The holder/reconnect boundary
// is covered separately in session tests and the isolated live smoke.
func TestBrowserPromptsSurviveRepeatedRequestsAndDisconnect(t *testing.T) {
	old := openHostURL
	t.Cleanup(func() { openHostURL = old })
	var opened atomic.Int32
	openHostURL = func(context.Context, string) error {
		opened.Add(1)
		return nil
	}
	for _, standalone := range []bool{false, true} {
		t.Run(fmt.Sprintf("standalone=%t", standalone), func(t *testing.T) {
			m, s, path, _, events := hostIntegrationViewWithEvents(t, "browser-loop")
			m.standalone, m.focusPalette = standalone, false
			m.pending = &atomic.Bool{}
			m.cfg.Seams.Browser = "ask"
			// Real host PTY input avoids the pipe-only cooked ONLCR assumption
			// in Bubble Tea's renderer; captured output feeds a raw core.
			master, slave, err := pty.Open()
			if err != nil {
				t.Fatal(err)
			}
			pr, pw := slave, master
			defer func() { _ = pr.Close(); _ = pw.Close() }()
			out := &browserTestOutput{
				observedOutput: observedOutput{ready: make(chan struct{})},
				frames:         make(chan struct{}, 1),
			}
			p := tea.NewProgram(m, tea.WithContext(events.ctx), tea.WithInput(pr), tea.WithOutput(out),
				tea.WithWindowSize(90, 14), tea.WithEnvironment([]string{"TERM=xterm-256color"}), tea.WithoutSignals())
			m.program = p
			done := make(chan error, 1)
			go func() { _, err := p.Run(); done <- err }()
			defer func() {
				p.Quit()
				if err := <-done; err != nil {
					t.Errorf("frontend: %v", err)
				}
			}()
			vt, err := terminal.New(14, 90, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = vt.Close() }()
			visible := func(text string, present bool) {
				t.Helper()
				events.wait(t, out.frames, fmt.Sprintf("visible %q = %t", text, present), func() bool {
					return out.contains(t, vt, text) == present
				})
			}
			visible("READY", true)
			before := opened.Load()
			for index, key := range []string{"\x0f", "\x1b[27u", "\x0f"} {
				if err := s.SendInput([]byte("b")); err != nil {
					t.Fatal(err)
				}
				visible(fmt.Sprintf("https://example.org/request-%d", index+1), true)
				visible("Ctrl+O Open", true)
				if _, err := io.WriteString(pw, key); err != nil {
					t.Fatal(err)
				}
				events.wait(t, events.frames, "private browser reply", func() bool {
					var reply struct{ ID, Error string }
					data, _ := os.ReadFile(path + ".reply")
					return json.Unmarshal(data, &reply) == nil && reply.ID == fmt.Sprintf("%016d", index+1) &&
						(reply.Error != "") == (index == 1)
				})
				visible("Open link in your browser?", false)
			}
			for _, disconnect := range []bool{false, true} {
				if err := s.SendInput([]byte("b")); err != nil {
					t.Fatal(err)
				}
				visible("Open link in your browser?", true)
				if disconnect {
					s.Close()
				} else if err := s.SendInput([]byte("c")); err != nil {
					t.Fatal(err)
				}
				visible("Open link in your browser?", false)
			}
			if got := opened.Load() - before; got != 2 {
				t.Fatalf("browser opens = %d, want exactly the two approved requests", got)
			}
		})
	}
}

type hostViewEvents struct {
	ctx    context.Context
	frames chan struct{}
}

func notifyHostView(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (v *hostViewEvents) wait(t *testing.T, events <-chan struct{}, description string, ready func() bool) {
	t.Helper()
	for !ready() {
		select {
		case <-events:
		case <-v.ctx.Done():
			t.Fatalf("waiting for %s: %v", description, v.ctx.Err())
		}
	}
}

func (v *hostViewEvents) waitForExit(t *testing.T, s *term.Session) {
	t.Helper()
	select {
	case <-s.Done():
		if err := s.Wait(time.Second); err != nil {
			t.Fatal(err)
		}
	case <-v.ctx.Done():
		t.Fatalf("waiting for private view exit: %v", v.ctx.Err())
	}
}

func hostIntegrationView(t *testing.T, mode string) (*model, *term.Session, string, <-chan browserRequestMsg) {
	t.Helper()
	m, s, path, requests, _ := hostIntegrationViewWithEvents(t, mode)
	return m, s, path, requests
}

func hostIntegrationViewWithEvents(t *testing.T, mode string) (*model, *term.Session, string, <-chan browserRequestMsg, *hostViewEvents) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "input")
	m := &model{cfg: &config.TUI{}, width: 80, height: 8}
	m.console = term.NewConsole(6, 80, 0, nil)
	t.Cleanup(func() { _ = m.console.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	events := &hostViewEvents{ctx: ctx, frames: make(chan struct{}, 1)}
	requests := make(chan browserRequestMsg, 2)
	handler := func(s *term.Session, r session.BrowserRequest, done <-chan struct{}) {
		requests <- browserRequestMsg{surface: s, request: r, done: done}
	}
	if mode == "browser-loop" {
		// No request is emitted until 'b', after the test starts the program.
		handler = m.receiveBrowserRequest
	}
	s, err := term.Start(term.Options{TrustedView: true, Rows: 6, Cols: 80,
		Argv:      []string{os.Args[0], "-test.run=^TestHostIntegrationChild$"},
		Env:       append(os.Environ(), "YOLOCTL_TEST_HOST_MODE="+mode, "YOLOCTL_TEST_HOST_CAPTURE="+path),
		OnBrowser: handler,
		OnData:    func() { notifyHostView(events.frames) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	m.tabs.Add(testTab(s, "attach fixture", false))
	wantFlags := 31
	if mode == "legacy" {
		wantFlags = 0
	}
	// The private view calls OnData after applying the snapshot. Other
	// frame notifications can arrive too, so check all published state.
	wantImage := mode != "old-program-set"
	for !s.HolderView() || s.Host().CanPasteImage() != wantImage || !s.BracketedPaste() || s.KeyboardFlags() != wantFlags {
		select {
		case <-events.frames:
		case <-s.Done():
			t.Fatalf("private view exited before readiness: %v", s.Wait(time.Second))
		case <-ctx.Done():
			t.Fatalf("private view readiness (view=%t image=%t paste=%t keyboard=%d): %v",
				s.HolderView(), s.Host().CanPasteImage(), s.BracketedPaste(), s.KeyboardFlags(), ctx.Err())
		}
	}
	return m, s, path, requests, events
}

func TestImagePasteKeepsOrderedKeysAndConsumesOnlyImageGesture(t *testing.T) {
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	old := readHostImage
	t.Cleanup(func() { readHostImage = old })
	for _, tc := range []struct {
		name            string
		present, legacy bool
		filePath        string
	}{
		{"PNG", true, false, ""}, {"text fallback", false, false, ""}, {"legacy PNG", true, true, ""}, {"legacy text", false, true, ""},
		{"workdir file", true, false, "/home/repo/already-here.png"},
		{"quoted workdir file", true, false, "/home/repo/it's an image $(id).png"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode := "image"
			if tc.legacy {
				mode = "legacy"
			}
			m, s, path, _, events := hostIntegrationViewWithEvents(t, mode)
			reading, release := make(chan struct{}), make(chan struct{})
			readHostImage = func(ctx context.Context) (hostintegration.ClipboardImage, error) {
				close(reading)
				select {
				case <-release:
				case <-ctx.Done():
					return hostintegration.ClipboardImage{}, ctx.Err()
				}
				if tc.present {
					return hostintegration.ClipboardImage{Data: pngData.Bytes(), Path: tc.filePath}, nil
				}
				return hostintegration.ClipboardImage{}, hostintegration.ErrNoImage
			}
			key := tea.Key{Code: 'v', Mod: tea.ModCtrl}
			m.sendKey(s, key, false)
			select {
			case <-reading:
			case <-events.ctx.Done():
				t.Fatalf("waiting for image read: %v", events.ctx.Err())
			}
			repeated := key
			repeated.IsRepeat = true
			m.sendKey(s, repeated, false)
			_, _ = m.Update(tea.KeyReleaseMsg(key))
			if err := s.SendInput([]byte("laterEND")); err != nil {
				t.Fatal(err)
			}
			close(release)
			events.waitForExit(t, s)
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			want := "\x1b[118;5u\x1b[118;5:2u\x1b[118;5:3ulaterEND"
			if tc.legacy {
				want = "\x16\x16laterEND"
			}
			if tc.present {
				imagePath := testImagePath
				if tc.filePath != "" {
					imagePath = hostintegration.ImagePathText("/workdir" + tc.filePath)
					if _, err := os.Stat(path + ".png"); !os.IsNotExist(err) {
						t.Fatal("reuse uploaded image bytes")
					}
				} else {
					data, err := os.ReadFile(path + ".png")
					if err != nil || !bytes.Equal(data, pngData.Bytes()) {
						t.Fatalf("image=%v", err)
					}
				}
				want = "\x1b[200~" + imagePath + "\x1b[201~laterEND"
			}
			if string(got) != want {
				t.Fatalf("input=%q want=%q", got, want)
			}
		})
	}
}

func TestOldProgramSetCtrlVReachesSessionWithoutClipboardRead(t *testing.T) {
	m, s, path, _, events := hostIntegrationViewWithEvents(t, "old-program-set")
	old := readHostImage
	t.Cleanup(func() { readHostImage = old })
	var reads atomic.Int32
	readHostImage = func(context.Context) (hostintegration.ClipboardImage, error) {
		reads.Add(1)
		return hostintegration.ClipboardImage{}, hostintegration.ErrNoImage
	}
	m.sendKey(s, tea.Key{Code: 'v', Mod: tea.ModCtrl}, false)
	if err := s.SendInput([]byte("END")); err != nil {
		t.Fatal(err)
	}
	events.waitForExit(t, s)
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "\x1b[118;5uEND" || reads.Load() != 0 {
		t.Fatalf("ordinary input = %q, clipboard reads = %d, error = %v", got, reads.Load(), err)
	}
}

func TestBrowserAskOpensPromptAndRestoresFocus(t *testing.T) {
	m, s, path, requests := hostIntegrationView(t, "browser")
	m.cfg.Seams.Browser = "ask"
	old := openHostURL
	t.Cleanup(func() { openHostURL = old })
	opened := 0
	openHostURL = func(_ context.Context, url string) error {
		opened++
		if url != "https://example.org/approve-me" {
			t.Fatalf("unexpected URL %q", url)
		}
		return nil
	}
	var request browserRequestMsg
	select {
	case request = <-requests:
	case <-time.After(3 * time.Second):
		t.Fatal("no browser request")
	}
	// Deliver the callback as the actual frontend does. The watcher is omitted
	// here so the test controls completion and cannot leave a blocked command.
	_ = m.browserRequest(request)
	if !m.focusPalette || opened != 0 {
		t.Fatal("ask did not open the palette or launched without confirmation")
	}
	if view := m.View(); !strings.Contains(view.Content, "https://example.org/approve-me") || !strings.Contains(view.Content, "Ctrl+O") || !strings.Contains(view.Content, "Open link in your browser?") || view.Cursor != nil {
		t.Fatalf("prompt lost URL/choice: %q cursor=%+v", view.Content, view.Cursor)
	}
	m.pal.Insert("box ls")
	for _, msg := range []tea.Msg{
		tea.KeyPressMsg{Code: 'x', Text: "x"}, tea.KeyPressMsg{Code: tea.KeyEnter},
		tea.PasteMsg{Content: "not approval"},
		tea.MouseClickMsg{Button: tea.MouseLeft, X: 10, Y: 7},
	} {
		_, _ = m.Update(msg)
	}
	if line, _ := m.pal.Line(); line != "box ls" || !m.focusPalette || opened != 0 {
		t.Fatalf("dialog input changed underlying state: line=%q palette=%t opened=%d", line, m.focusPalette, opened)
	}
	longRequest := browserPrompt(request)
	longRequest.request.URL += "?query=" + strings.Repeat("x", 1000)
	m.browserPrompts[s] = longRequest
	lines := m.browserPopup(5)
	if len(lines) != 5 || !strings.Contains(lines[3], "Ctrl+O Open") || !strings.HasSuffix(strings.TrimSuffix(ansi.Strip(lines[2]), " │"), "…") {
		t.Fatalf("long URL hid choices or truncation: %q", lines)
	}
	m.browserPrompts[s] = browserPrompt(request)
	cmd, handled := m.browserKey(tea.Key{Code: 'o', Mod: tea.ModCtrl})
	if !handled || cmd == nil {
		t.Fatal("confirmation unavailable")
	}
	msg := cmd().(browserFinishedMsg)
	if msg.err != nil || opened != 1 || m.focusPalette {
		t.Fatalf("open=%d palette=%t %v", opened, m.focusPalette, msg.err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(path + ".reply"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("browser response not received")
		}
		time.Sleep(time.Millisecond)
	}
	if err := s.SendInput([]byte("END")); err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(3 * time.Second); err != nil {
		t.Fatal(err)
	}
	reply, err := os.ReadFile(path + ".reply")
	if err != nil || !bytes.Contains(reply, []byte(request.request.ID)) {
		t.Fatalf("browser result=%q %v", reply, err)
	}
	select {
	case <-requests:
		t.Fatal("stdout forged a host request")
	default:
	}
	// A retained prompt from an ended view must never launch a browser.
	msg = m.answerBrowser(browserPrompt(request), true)().(browserFinishedMsg)
	if msg.err == nil || opened != 1 {
		t.Fatal("expired browser request was executed")
	}
}

func TestBrowserDefaultOpensWithoutPrompt(t *testing.T) {
	m, s, _, requests := hostIntegrationView(t, "browser")
	old := openHostURL
	t.Cleanup(func() { openHostURL = old })
	opened := 0
	openHostURL = func(_ context.Context, url string) error {
		opened++
		if url != "https://example.org/approve-me" {
			t.Fatalf("unexpected URL %q", url)
		}
		return nil
	}
	select {
	case request := <-requests:
		cmd := m.browserRequest(request)
		if cmd == nil || m.focusPalette || m.currentBrowserPrompt() != nil {
			t.Fatal("default policy showed an approval prompt or changed focus")
		}
		if msg := cmd().(browserFinishedMsg); msg.err != nil || opened != 1 {
			t.Fatalf("default browser action: opened=%d err=%v", opened, msg.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no browser request")
	}
	if err := s.SendInput([]byte("END")); err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(3 * time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestBrowserDialogRestoresDraftOnCancelAndExpiry(t *testing.T) {
	for _, standalone := range []bool{false, true} {
		for _, action := range []string{"escape", "header close", "expire"} {
			t.Run(fmt.Sprintf("standalone=%t/%s", standalone, action), func(t *testing.T) {
				m, s, _, requests := hostIntegrationView(t, "browser")
				m.standalone = standalone
				m.focusPalette = !standalone
				m.cfg.Seams.Browser = "ask"
				m.cfg.PaletteBg = "#262626"
				m.pal.Insert("box inspect unfinished")
				var request browserRequestMsg
				select {
				case request = <-requests:
				case <-time.After(3 * time.Second):
					t.Fatal("no browser request")
				}
				_ = m.browserRequest(request)
				if view := m.View(); !strings.Contains(view.Content, "Open link in your browser?") || !strings.Contains(view.Content, request.request.URL) || view.Cursor != nil {
					t.Fatalf("dialog not visible: %q", view.Content)
				} else {
					assertBrowserPopupSurface(t, m, view.Content)
				}
				switch action {
				case "expire":
					_, _ = m.Update(browserFinishedMsg{surface: s, id: request.request.ID})
				case "escape":
					cmd, handled := m.browserKey(tea.Key{Code: tea.KeyEscape})
					if !handled || cmd == nil {
						t.Fatal("Escape did not cancel")
					}
					_ = cmd()
				case "header close":
					closeRow := -1
					for y, row := range strings.Split(ansi.Strip(m.View().Content), "\n") {
						if strings.Contains(row, "Open link in your browser?") && strings.HasSuffix(row, " ✕ ─╮") {
							closeRow = y
							break
						}
					}
					if closeRow < 0 {
						t.Fatal("no rendered close control")
					}
					x := m.width - 4
					_, cmd := m.Update(click(x, closeRow))
					m.Update(releaseAt(x, closeRow))
					if cmd == nil {
						t.Fatal("header close did not send a decline")
					}
					finished := cmd().(browserFinishedMsg)
					if finished.err == nil || finished.err.Error() != "browser request declined on host" {
						t.Fatalf("header close answered %v", finished.err)
					}
				}
				if line, _ := m.pal.Line(); line != "box inspect unfinished" || m.focusPalette != !standalone || m.browserDialog != nil {
					t.Fatalf("dialog did not restore prior view/draft: %q palette=%t", line, m.focusPalette)
				}
				if err := s.SendInput([]byte("END")); err != nil {
					t.Fatal(err)
				}
				if err := s.Wait(3 * time.Second); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestBrowserPolicyOptOut(t *testing.T) {
	m := &model{cfg: &config.TUI{Seams: config.TUISeams{Browser: "off"}}}
	if m.browserHandler() != nil {
		t.Fatal("disabled host advertised browser handling")
	}
	if err := hostintegration.ValidateURL("file:///tmp/no"); err == nil {
		t.Fatal("file opener exposed")
	}
}

func TestBrowserDialogQueuesBackgroundRequestsOverBusyConsole(t *testing.T) {
	m := newTestModel(t, 120, 14)
	m.cfg.Seams.Browser = "ask"
	a := frameTestTab(t, m)
	b := frameTestTab(t, m)
	m.tabs.Select(1)
	selected := m.tabs.Current()
	m.focusPalette = true
	m.pal.Insert("box ls")
	if started, err := m.console.Run(nil, "$ waiting", "sh", "-c", "read answer"); err != nil || !started {
		t.Fatalf("start console: %t %v", started, err)
	}
	done := make(chan struct{})
	for _, request := range []browserRequestMsg{
		{surface: a, request: session.BrowserRequest{ID: "first", URL: "https://example.org/first"}, done: done},
		{surface: b, request: session.BrowserRequest{ID: "second", URL: "https://example.org/second"}, done: done},
	} {
		_ = m.browserRequest(request)
	}
	if v := m.View(); !strings.Contains(v.Content, "https://example.org/first") || strings.Contains(v.Content, "https://example.org/second") || v.Cursor != nil {
		t.Fatalf("busy console hid first prompt: %q", v.Content)
	}
	if m.tabs.Current() != selected || !m.console.Busy() {
		t.Fatal("background prompt switched tabs or stopped the command")
	}
	m.finishBrowserPrompt(a, "first")
	if v := m.View(); !strings.Contains(v.Content, "https://example.org/second") {
		t.Fatalf("queued prompt not displayed: %q", v.Content)
	}
	if cmd, handled := m.browserKey(tea.Key{Code: 'o', Mod: tea.ModCtrl, IsRepeat: true}); !handled || cmd != nil {
		t.Fatal("held confirmation key accepted another request")
	}
	m.finishBrowserPrompt(b, "second")
	if line, _ := m.pal.Line(); line != "box ls" || !m.focusPalette || m.browserDialog != nil || !m.console.Busy() {
		t.Fatalf("original palette/command not restored: line=%q focus=%t", line, m.focusPalette)
	}
}

// Adjacent writes through the real host reader: ESC+i denotes Alt+i, whereas
// an explicit Escape report exits the palette and preserves the following i.
func TestBrowserSmokePaletteEscapePreservesFollowingInput(t *testing.T) {
	for _, tc := range []struct {
		name, input, want string
		palette           bool
	}{
		{"legacy Alt+i", "\x1bi", "", true},
		{"explicit Escape then i", "\x1b[27ui", "i", false},
	} {
		for _, fragmented := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/fragmented=%t", tc.name, fragmented), func(t *testing.T) {
				m := newTestModel(t, 80, 24)
				_, capture := compatibilityCapture(t, m, "")
				m.focusPalette = true
				runCompatibilityInput(t, m, tc.input, fragmented)
				if got := capture(); got != tc.want || m.focusPalette != tc.palette {
					t.Fatalf("input %q: child=%q palette=%t; want %q, %t", tc.input, got, m.focusPalette, tc.want, tc.palette)
				}
			})
		}
	}
}

// Terminal paste is literal text even when it names an existing host PNG and
// the managed view supports image transfer. Exercise the actual host reader,
// private view and child PTY; no clipboard read or path translation is allowed.
func TestHostPasteRemainsLiteralWithImageIntegration(t *testing.T) {
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	hostPath := filepath.Join(t.TempDir(), "image with spaces.png")
	if err := os.WriteFile(hostPath, pngData.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	var reads atomic.Int32
	old := readHostImage
	t.Cleanup(func() { readHostImage = old })
	readHostImage = func(context.Context) (hostintegration.ClipboardImage, error) {
		reads.Add(1)
		return hostintegration.ClipboardImage{Data: pngData.Bytes(), Path: hostPath}, nil
	}
	for _, tc := range []struct{ name, input string }{
		{"host PNG path", "\x1b[200~" + hostPath + "\x1b[201~"},
		{"multiline text", "\x1b[200~inspect this image:\n" + hostPath + "\x1b[201~"},
		{"Ctrl+Shift+V key", "\x1b[118;7u\x1b[118;7:3u"},
	} {
		for _, fragmented := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/fragmented=%t", tc.name, fragmented), func(t *testing.T) {
				m, s, capture, _, events := hostIntegrationViewWithEvents(t, "image")
				runCompatibilityInput(t, m, "\x1b[?31u"+tc.input, fragmented)
				if err := s.SendInput([]byte("END")); err != nil {
					t.Fatal(err)
				}
				events.waitForExit(t, s)
				got, err := os.ReadFile(capture)
				if err != nil || string(got) != tc.input+"END" {
					t.Fatalf("literal input = %q (%v), want %q", got, err, tc.input+"END")
				}
				if reads.Load() != 0 {
					t.Fatal("ordinary paste invoked the host image reader")
				}
				if _, err := os.Stat(capture + ".png"); !os.IsNotExist(err) {
					t.Fatal("ordinary paste uploaded an image")
				}
			})
		}
	}
}

func TestClipboardSwitchDisablesHostImageReads(t *testing.T) {
	m, surface, _, _ := hostIntegrationView(t, "legacy")
	disabled := false
	m.cfg.Seams.Clipboard = &disabled
	old := readHostImage
	t.Cleanup(func() { readHostImage = old })
	readHostImage = func(context.Context) (hostintegration.ClipboardImage, error) {
		t.Fatal("disabled clipboard was read")
		return hostintegration.ClipboardImage{}, nil
	}
	if target := m.imageKey(surface, tea.Key{Code: 'v', Mod: tea.ModCtrl}, false); target != surface {
		t.Fatal("disabled clipboard started an image paste")
	}
}

// A page that asks for a browser reply always asks, also with the default "on" policy. Ctrl+O
// verifies, binds, opens and confirms; the browser's reply on the port is
// delivered through the holder and answered on the same connection. A
// refused verdict leaves only Open only; Ctrl+N and Esc never receive.
func TestBrowserCallbackDialogChoices(t *testing.T) {
	ctrl := func(r rune) tea.Key { return tea.Key{Code: r, Mod: tea.ModCtrl} }
	freePort := func() int {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()
		return ln.Addr().(*net.TCPAddr).Port
	}
	reply := func(t *testing.T, path string) (r struct {
		Error   string `json:"error"`
		Receive bool   `json:"receive"`
	}) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			if b, err := os.ReadFile(path + ".reply"); err == nil && len(b) > 0 {
				if err := json.Unmarshal(b, &r); err != nil {
					t.Fatal(err)
				}
				return r
			}
			if time.Now().After(deadline) {
				t.Fatal("no final reply reached the holder side")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	setup := func(t *testing.T, verdict string) (*model, *term.Session, string, int, *int) {
		port := freePort()
		t.Setenv("YOLOCTL_TEST_CALLBACK_PORT", strconv.Itoa(port))
		t.Setenv("YOLOCTL_TEST_VERDICT", verdict)
		m, s, path, requests := hostIntegrationView(t, "browser-callback")
		old := openHostURL
		t.Cleanup(func() { openHostURL = old })
		opened := new(int)
		openHostURL = func(context.Context, string) error { *opened++; return nil }
		select {
		case request := <-requests:
			m.browserRequest(request)
		case <-time.After(3 * time.Second):
			t.Fatal("no browser request")
		}
		m.browserPopup(14) // the frame the person sees
		t.Cleanup(func() { _ = s.SendInput([]byte("END")); _ = s.Wait(3 * time.Second) })
		return m, s, path, port, opened
	}

	t.Run("receive", func(t *testing.T) {
		m, _, path, port, opened := setup(t, "ok")
		popup := strings.Join(m.browserPopup(12), "\n")
		if !strings.Contains(popup, "Receive the browser's reply?") || !strings.Contains(popup, "Site: https://example.org") ||
			strings.Contains(popup, "approve-me") || !strings.Contains(popup, "can't tell which page") {
			t.Fatalf("popup %q", popup)
		}
		if cmd, handled := m.browserKey(tea.Key{Code: tea.KeyEnter}); cmd != nil || !handled {
			t.Fatal("Enter acted on the browser reply prompt")
		}
		cmd, _ := m.browserKey(ctrl('o'))
		waiting, ok := cmd().(replyWaitingMsg)
		if !ok || *opened != 1 || !reply(t, path).Receive {
			t.Fatalf("receive: %T opened=%d", waiting, *opened)
		}
		ended := m.replyWaiting(waiting)
		resp, err := http.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/cb?code=c")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 || string(body) != "signed in" || resp.Header.Get("Content-Security-Policy") == "" {
			t.Fatalf("browser got %d %q", resp.StatusCode, body)
		}
		m.replyEnded(ended().(replyEndedMsg))
		if n := m.notices[len(m.notices)-1]; !strings.Contains(n.text, "Browser reply delivered") {
			t.Fatalf("notice %q", n.text)
		}
	})

	t.Run("refused verdict leaves only open only", func(t *testing.T) {
		m, _, path, _, opened := setup(t, "refused")
		cmd, _ := m.browserKey(ctrl('o'))
		refused, ok := cmd().(replyRefusedMsg)
		if !ok || *opened != 0 {
			t.Fatalf("%T opened=%d", refused, *opened)
		}
		m.replyRefused(refused)
		if popup := strings.Join(m.browserPopup(12), "\n"); !strings.Contains(popup, "The browser's reply cannot be received") || strings.Contains(popup, "Ctrl+O") {
			t.Fatalf("popup %q", popup)
		}
		if cmd, _ := m.browserKey(ctrl('o')); cmd != nil {
			t.Fatal("Ctrl+O acted after a refused verdict")
		}
		cmd, _ = m.browserKey(ctrl('n'))
		_ = cmd()
		if r := reply(t, path); *opened != 1 || r.Receive || r.Error != "" {
			t.Fatalf("open only: %+v opened=%d", r, *opened)
		}
	})

	for _, tc := range []struct {
		name    string
		key     tea.Key
		opened  int
		decline bool
	}{{"open only", ctrl('n'), 1, false}, {"cancel", tea.Key{Code: tea.KeyEscape}, 0, true}} {
		t.Run(tc.name, func(t *testing.T) {
			m, _, path, _, opened := setup(t, "ok")
			cmd, _ := m.browserKey(tc.key)
			_ = cmd()
			if r := reply(t, path); *opened != tc.opened || r.Receive || (r.Error != "") != tc.decline {
				t.Fatalf("%+v opened=%d", r, *opened)
			}
		})
	}

	t.Run("port busy opens nothing", func(t *testing.T) {
		m, _, path, port, opened := setup(t, "ok")
		held, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = held.Close() }()
		cmd, _ := m.browserKey(ctrl('o'))
		msg, ok := cmd().(browserFinishedMsg)
		if !ok || msg.err == nil || !strings.Contains(msg.err.Error(), "is in use on this computer") || *opened != 0 || reply(t, path).Error == "" {
			t.Fatalf("%+v opened=%d", msg, *opened)
		}
	})
}

// Receive is offered only in a frame that shows the whole prompt, wrapped at
// spaces, warnings included; otherwise Ctrl+O does nothing.
func TestBrowserReplyWarningsNeverCut(t *testing.T) {
	warning := "yoloctl can't tell which page sent the reply. Another program on this computer, or a browser finishing an earlier visit, can send the first matching request. Its contents will go to this box."
	for _, width := range []int{100, 60, 40, 30} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			s, err := term.Start(term.Options{Rows: 4, Cols: 20, Argv: []string{"sh", "-c", "sleep 5"}})
			if err != nil {
				t.Skip(err)
			}
			defer s.Close()
			m := &model{cfg: &config.TUI{}, width: width, height: 14}
			m.console = term.NewConsole(6, width, 0, nil)
			defer func() { _ = m.console.Close() }()
			m.tabs.Add(testTab(s, "box gh", false))
			done := make(chan struct{})
			m.browserRequest(browserRequestMsg{surface: s, request: session.BrowserRequest{ID: "0123456789abcdefg", URL: "https://idp.test/short", CallbackPort: 1455}, done: done})
			frame := m.browserPopup(14)
			if os.Getenv("YOLOCTL_TEST_SHOW_FRAME") != "" {
				t.Logf("width %d:\n%s", width, ansi.Strip(strings.Join(frame, "\n")))
			}
			var text []string
			for _, row := range frame {
				row = strings.Trim(ansi.Strip(row), " │╭╮╰╯─")
				text = append(text, strings.TrimSpace(row))
				if strings.HasSuffix(row, "…") && m.browserDialog.receiveShown {
					t.Fatalf("a line was cut while Receive is offered: %q", row)
				}
			}
			joined := strings.Join(strings.Fields(strings.Join(text, " ")), " ")
			if m.browserDialog.receiveShown && !strings.Contains(joined, warning) {
				t.Fatalf("Receive offered without the whole warning\n%s", strings.Join(text, "\n"))
			}
			if warn, back := strings.Index(joined, "can't tell"), strings.Index(joined, "goes back"); !strings.Contains(joined, "Site: ") || (back >= 0 && (warn < 0 || warn > back)) {
				t.Fatalf("warning not right under the site\n%s", strings.Join(text, "\n"))
			}
			for _, row := range text {
				for _, word := range strings.Fields(row) {
					if !strings.Contains(joined, " "+word+" ") && !strings.HasPrefix(joined, word+" ") && !strings.HasSuffix(joined, " "+word) {
						t.Fatalf("row %q splits a word", row)
					}
				}
			}
			if strings.Contains(joined, "Ctrl+O") != m.browserDialog.receiveShown {
				t.Fatalf("footer and offer disagree\n%s", strings.Join(text, "\n"))
			}
			offered := m.browserDialog.receiveShown
			if width == 100 && !offered {
				t.Fatal("a wide window should offer Receive")
			}
			if width == 30 && offered {
				t.Fatal("a 30-column window cannot show the warning whole")
			}
			if !offered {
				// Ctrl+O does nothing and the prompt stays.
				if cmd, handled := m.browserKey(tea.Key{Code: 'o', Mod: tea.ModCtrl}); !handled || cmd != nil || m.currentBrowserPrompt() == nil {
					t.Fatalf("Ctrl+O acted while not offered (cmd=%v)", cmd != nil)
				}
			}
		})
	}
}
