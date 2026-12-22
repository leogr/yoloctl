package chatstream

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/managedchat"
)

// channelStream drives RunChannels exactly as the controller relay does:
// trusted header, then the real `airc --jsonl 2` stdout; requests pass through
// FilterChannels into its stdin. The authorizer is a static trusted catalog
// here; the relay's native-manifest authorization is covered elsewhere.
type channelStream struct {
	events   chan Event
	outgoing chan Send
	older    chan HistoryRequest
	actions  chan Action
	done     chan error
	serial   int
	// close ends this view as a closing chat view does, then reaps its client.
	close func()
}

// realChannelFixture is a schema-2 room with #space and #build, a control
// socket for reloads, and a raw operator peer ("opus") in both channels.
type realChannelFixture struct {
	t                         *testing.T
	dir, bin                  string
	room                      *managedchat.Room
	header                    Header
	humanAccount, peerAccount string
	stopServer                func()
}

func newRealChannelFixture(t *testing.T) *realChannelFixture {
	bin := os.Getenv("YOLOCTL_TEST_AIRC_BIN_DIR")
	if bin == "" {
		t.Skip("set YOLOCTL_TEST_AIRC_BIN_DIR to the directory holding aircd and airc")
	}
	// Unix socket paths must stay short.
	dir, err := os.MkdirTemp("", "yc-chs-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	room := &managedchat.Room{Schema: 2, ID: managedchat.NewID(), DiskID: managedchat.NewID(), Generation: 1, Channel: managedchat.DefaultChannel,
		Human: managedchat.Member{ID: managedchat.NewID(), Name: "leogr"}, Members: []managedchat.Member{{ID: managedchat.NewID(), Name: "opus", BoxID: managedchat.NewID()}}}
	members := []string{room.Human.ID, room.Members[0].ID}
	slices.Sort(members)
	room.Channels = []managedchat.Channel{
		{ID: managedchat.LegacyChannelID(room.ID), Name: managedchat.DefaultChannel, Members: members},
		{ID: managedchat.NewID(), Name: "#build", Members: members},
	}
	header, err := RoomHeader(room)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := managedchat.AuthAccount(room.Members[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	f := &realChannelFixture{t: t, dir: dir, bin: bin, room: room, header: header, humanAccount: header.SelfAccount, peerAccount: peer}
	for _, name := range []string{"endpoint", "control"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	f.write("token", aircTestToken)
	f.serverConfig(1, []string{f.humanAccount, f.peerAccount}, []string{f.humanAccount, f.peerAccount})
	f.startServer()
	f.write("human.toml", fmt.Sprintf("unix = \"endpoint/irc.sock\"\naccount = %q\nnick = %q\ntoken_file = \"token\"\nchannels = [\"#space\"]\n", f.humanAccount, header.Nick))
	return f
}

func (f *realChannelFixture) startServer() {
	t := f.t
	t.Helper()
	server := exec.Command(filepath.Join(f.bin, "aircd"), "serve", "--config", filepath.Join(f.dir, "server.toml"))
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = server.Wait(); close(done) }()
	f.stopServer = sync.OnceFunc(func() {
		_ = server.Process.Kill()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("aircd fixture did not stop")
		}
	})
	t.Cleanup(f.stopServer)
	for deadline := time.Now().Add(10 * time.Second); ; {
		if _, err := f.control().Call(t.Context(), "status"); err == nil {
			break
		}
		select {
		case <-done:
			t.Fatal("aircd exited before its control socket was ready")
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("aircd control socket did not become ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (f *realChannelFixture) write(name, text string) {
	if err := os.WriteFile(filepath.Join(f.dir, name), []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// serverConfig writes the AIRC server document with the managed server name
// the driver requires. #build's ACL and operators vary; #space never does.
func (f *realChannelFixture) serverConfig(generation uint64, build, operators []string) {
	sum := sha256.Sum256([]byte(aircTestToken))
	hash := hex.EncodeToString(sum[:])
	list := func(accounts []string) string {
		quoted := make([]string, len(accounts))
		for i, account := range accounts {
			quoted[i] = fmt.Sprintf("%q", account)
		}
		return "[" + strings.Join(quoted, ", ") + "]"
	}
	f.write("server.toml", fmt.Sprintf(`server_name = %q
listen_unix = "endpoint/irc.sock"
control_unix = "control/control.sock"
membership_generation = %d
database = "airc.sqlite3"

[[accounts]]
name = %q
token_sha256 = %q

[[accounts]]
name = %q
token_sha256 = %q

[[channels]]
name = "#space"
members = [%q, %q]
operators = [%q]

[[channels]]
name = "#build"
members = %s
operators = %s
`, "yoloctl-"+f.room.ID[:12], generation, f.humanAccount, hash, f.peerAccount, hash, f.humanAccount, f.peerAccount, f.peerAccount, list(build), list(operators)))
}

func (f *realChannelFixture) control() managedchat.Control {
	return managedchat.Control{Socket: filepath.Join(f.dir, "control", "control.sock"), VerifyPeer: func(*net.UnixConn) error {
		return nil // Local test stub only; this is not live-container proof.
	}}
}

// revoke removes an account's access to a channel, as yoloctl does on a
// server that owns channel access: a reload no longer changes a roster.
func (f *realChannelFixture) revoke(channel, account string) {
	f.t.Helper()
	control := f.control()
	applied, err := control.Call(f.t.Context(), "status")
	if err != nil {
		f.t.Fatal(err)
	}
	selected, err := control.ChannelStatus(f.t.Context(), channel, applied)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := control.ChannelAccess(f.t.Context(), selected, managedchat.ChannelRemove, account, applied); err != nil {
		f.t.Fatalf("remove %s from %s: %v", account, channel, err)
	}
}

func (f *realChannelFixture) peer(channels ...string) *peer {
	conn, err := net.Dial("unix", filepath.Join(f.dir, "endpoint", "irc.sock"))
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = conn.Close() })
	p := &peer{conn: conn, read: bufio.NewReader(conn)}
	p.send("PASS "+f.peerAccount+":"+aircTestToken, "NICK opus", "USER opus 0 * :peer")
	for _, channel := range channels {
		p.send("JOIN " + channel)
		p.until(f.t, " 366 opus "+channel+" ")
	}
	return p
}

func (f *realChannelFixture) human() *channelStream {
	return f.stream(f.header, exec.Command(filepath.Join(f.bin, "airc"), "--config", filepath.Join(f.dir, "human.toml"), "--jsonl", "2"))
}

// stream drives RunChannels over one client process with its trusted header.
func (f *realChannelFixture) stream(header Header, client *exec.Cmd) *channelStream {
	return f.streamWithPreference(header, client, nil)
}

func (f *realChannelFixture) streamWithPreference(header Header, client *exec.Cmd, preference func(Header) ([]string, error)) *channelStream {
	return f.streamWithOutput(header, client, preference, nil)
}

func (f *realChannelFixture) streamWithOutput(header Header, client *exec.Cmd, preference func(Header) ([]string, error), output io.Writer) *channelStream {
	stdin, err := client.StdinPipe()
	if err != nil {
		f.t.Fatal(err)
	}
	stdout, err := client.StdoutPipe()
	if err != nil {
		f.t.Fatal(err)
	}
	if err := client.Start(); err != nil {
		f.t.Fatal(err)
	}
	headerLine, _ := json.Marshal(header)
	responses, responseWriter := io.Pipe()
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		_, _ = responseWriter.Write(append(headerLine, '\n'))
		var from io.Reader = stdout
		if output != nil {
			from = io.TeeReader(stdout, output)
		}
		_, err := io.Copy(responseWriter, from)
		_ = responseWriter.CloseWithError(err)
		_ = client.Wait() // only after its stdout reads, as exec.Cmd requires
	}()
	trusted := map[string]bool{}
	for _, channel := range header.Channels {
		trusted[channel.Name] = true
	}
	requests, requestWriter := io.Pipe()
	go func() {
		err := FilterChannels(requests, stdin, func(channel string) error {
			if !trusted[channel] {
				return errors.New("channel outside the trusted catalog")
			}
			return nil
		}, false)
		_ = stdin.Close()
		_ = requests.CloseWithError(err)
	}()
	ctx, cancel := context.WithCancel(context.Background())
	h := &channelStream{events: make(chan Event, 1024), outgoing: make(chan Send, 1), older: make(chan HistoryRequest, 1), actions: make(chan Action, 1), done: make(chan error, 1)}
	go func() {
		if preference != nil {
			h.done <- RunViewChannels(ctx, responses, requestWriter, h.outgoing, h.older, h.actions, nil, preference, func(e Event) { h.events <- e })
			return
		}
		h.done <- RunChannels(ctx, responses, requestWriter, h.outgoing, h.older, h.actions, nil, func(e Event) { h.events <- e })
	}()
	var once sync.Once
	h.close = func() {
		once.Do(func() {
			// The closed stream ends the client's input; kill only a stuck one.
			cancel()
			select {
			case <-exited:
			case <-time.After(5 * time.Second):
				_ = client.Process.Kill()
				<-exited
			}
		})
	}
	f.t.Cleanup(h.close)
	return h
}

func (h *channelStream) next(t *testing.T, what string, match func(Event) bool) Event {
	t.Helper()
	timeout := time.After(20 * time.Second)
	for {
		select {
		case e := <-h.events:
			if e.Kind == "gap" && e.Err != nil && strings.Contains(e.Err.Error(), "(422)") {
				t.Fatalf("real AIRC No MOTD was misclassified as a history gap: %v", e.Err)
			}
			if match(e) {
				return e
			}
		case err := <-h.done:
			t.Fatalf("channel stream ended before %s: %v", what, err)
		case <-timeout:
			t.Fatalf("channel stream did not report %s", what)
		}
	}
}

// act submits a channel action. A local refusal while setup is pending was
// never sent, so a fresh ID may retry it; any other outcome is returned.
func (h *channelStream) act(t *testing.T, kind, channel string, topic *string) Event {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; {
		h.serial++
		id := fmt.Sprintf("%s-%d", kind, h.serial)
		h.actions <- Action{ID: id, Kind: kind, Channel: channel, Topic: topic}
		e := h.next(t, "control "+id, func(e Event) bool { return e.Kind == "control" && e.ID == id })
		if e.State != "refused" || e.Err == nil || !strings.Contains(e.Err.Error(), "pending") || time.Now().After(deadline) {
			return e
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// deliver sends text and retries only local not-sent rejections during setup.
func (h *channelStream) deliver(t *testing.T, channel, text string) Event {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; {
		h.serial++
		id := fmt.Sprintf("send-%d", h.serial)
		h.outgoing <- Send{ID: id, Channel: channel, Text: text}
		e := h.next(t, "delivery "+id, func(e Event) bool { return e.Kind == "delivery" && e.ID == id })
		if e.State != "rejected" || e.Err == nil || !strings.Contains(e.Err.Error(), "was not sent") || time.Now().After(deadline) {
			return e
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRealAIRCListenerSnapshotAndWaiterExpiry(t *testing.T) {
	f := newRealChannelFixture(t)
	f.peer("#space") // An old peer with no negotiated listener capability.
	raw, err := net.Dial("unix", filepath.Join(f.dir, "endpoint", "irc.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	silent := &peer{conn: raw, read: bufio.NewReader(raw)}
	silent.send("CAP LS 302", "CAP REQ :airc.dev/listener")
	silent.until(t, " ACK airc.dev/listener")
	silent.send("PASS "+f.peerAccount+":"+aircTestToken, "NICK silent", "USER silent 0 * :peer", "CAP END", "JOIN #space")
	silent.until(t, " 366 silent #space ")

	f.write("listener.toml", fmt.Sprintf("unix = \"endpoint/irc.sock\"\naccount = %q\nnick = \"listener\"\ntoken_file = \"token\"\nchannels = [\"#space\"]\n", f.peerAccount))
	state := filepath.Join(f.dir, "named")
	named := func(args ...string) *exec.Cmd {
		return exec.CommandContext(t.Context(), filepath.Join(f.bin, "airc"), append([]string{"--state-dir", state}, args...)...)
	}
	if out, err := named("connect", "listener", "--config", filepath.Join(f.dir, "listener.toml")).CombinedOutput(); err != nil {
		t.Fatalf("connect named listener: %v: %s", err, out)
	}
	t.Cleanup(func() {
		_ = exec.Command(filepath.Join(f.bin, "airc"), "--state-dir", state, "disconnect", "listener").Run()
	})
	if out, err := named("away", "listener", "already away").CombinedOutput(); err != nil {
		t.Fatalf("set availability before the viewer joins: %v: %s", err, out)
	}
	expiry := make(chan string, 1)
	wait := named("wait", "listener", "--wake", "mentions", "--timeout", "8")
	go func() {
		out, _ := wait.CombinedOutput()
		expiry <- string(out)
	}()
	for deadline := time.Now().Add(5 * time.Second); ; {
		out, err := named("status", "listener").CombinedOutput()
		if err != nil {
			t.Fatalf("inspect waiter: %v: %s", err, out)
		}
		if strings.Contains(string(out), "waiter: armed") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("waiter did not arm: %s", out)
		}
		time.Sleep(10 * time.Millisecond)
	}

	h := f.human()
	roster := func(value string) Event {
		return h.next(t, "complete roster with listener "+value, func(e Event) bool {
			return e.Kind == "members" && e.Channel == "#space" && e.ListenerComplete &&
				slices.ContainsFunc(e.Members, func(m Member) bool { return m.Nick == "listener" && m.Listener == value })
		})
	}
	joined := roster("on")
	if !slices.ContainsFunc(joined.Members, func(m Member) bool { return m.Nick == "listener" && m.Away && m.Listener == "on" }) {
		t.Fatalf("listener's existing away state did not accompany its registration: %+v", joined)
	}
	for _, nick := range []string{"opus", "silent", f.header.Nick} {
		i := slices.IndexFunc(joined.Members, func(m Member) bool { return m.Nick == nick })
		if i < 0 || joined.Members[i].Listener != "" {
			t.Fatalf("%s should have no listener report: %+v", nick, joined.Members)
		}
	}
	roster("off")
	if out := <-expiry; !strings.Contains(out, "wait timed out") {
		t.Fatalf("wait ended without its expected expiry: %s", out)
	}
	for _, step := range []struct {
		args   []string
		away   bool
		reason string
	}{{[]string{"back", "listener"}, false, ""}, {[]string{"away", "listener", "new away"}, true, "new away"}} {
		if out, err := named(step.args...).CombinedOutput(); err != nil {
			t.Fatalf("change listener availability: %v: %s", err, out)
		}
		h.next(t, "real availability transition", func(e Event) bool {
			return e.Kind == "members" && slices.ContainsFunc(e.Members, func(m Member) bool {
				return m.Nick == "listener" && m.Away == step.away && m.AwayReason == step.reason
			})
		})
	}
}

func retainedChannelIDs(t *testing.T, f *realChannelFixture, h *channelStream, count int) []string {
	t.Helper()
	p := f.peer("#space")
	ids := make([]string, 0, count)
	for i := 1; i <= count; i++ {
		body := fmt.Sprintf("history fixture %03d", i)
		p.send("PRIVMSG #space :" + body)
		e := h.next(t, body, func(e Event) bool { return e.Kind == "message" && e.Channel == "#space" && e.Message.Text == body })
		if e.Message.ID == "" {
			t.Fatalf("%s has no server ID", body)
		}
		ids = append(ids, e.Message.ID)
	}
	return ids
}

func TestRealAIRCReferenceHistoryLookup(t *testing.T) {
	f := newRealChannelFixture(t)
	h := f.human()
	h.next(t, "initial #space history", func(e Event) bool { return e.Channel == "#space" && e.Kind == "history-latest" && e.Err == nil })
	if e := h.act(t, "join", "#build", nil); e.State != "confirmed" {
		t.Fatalf("join: %+v", e)
	}
	h.next(t, "initial #build history", func(e Event) bool { return e.Channel == "#build" && e.Kind == "history-latest" && e.Err == nil })
	target := retainedChannelIDs(t, f, h, 270)[11]
	for i, name := range []string{"#build", "#space"} {
		h.older <- HistoryRequest{ID: fmt.Sprintf("ref-%d", i), Channel: name, Lookup: target, Preview: true}
		e := h.next(t, "lookup result", func(e Event) bool {
			if e.Kind == "history-page" || (e.Kind == "message" && e.Message.ID == target) {
				t.Fatal("lookup entered the transcript or page stream")
			}
			return e.Kind == "history-lookup"
		})
		if e.Err != nil || e.Channel != name || (name == "#space" && (e.Message.ID != target || e.Message.Text != "history fixture 012")) ||
			(name == "#build" && e.Message.ID != "") {
			t.Fatalf("lookup in %s: %+v", name, e)
		}
	}
}

// Window pages against the pinned server: AROUND holds the target with its
// neighbours, AFTER and BEFORE exclude their anchor; each page arrives whole.
func TestRealAIRCWindowPages(t *testing.T) {
	f := newRealChannelFixture(t)
	h := f.human()
	h.next(t, "initial #space history", func(e Event) bool { return e.Channel == "#space" && e.Kind == "history-latest" && e.Err == nil })
	ids := retainedChannelIDs(t, f, h, 270)
	page := func(r HistoryRequest) []string {
		t.Helper()
		h.older <- r
		e := h.next(t, "window page "+r.ID, func(e Event) bool {
			if e.Kind == "history-page" || e.Kind == "message" {
				t.Fatalf("a window page entered the transcript or page stream: %+v", e)
			}
			return e.Kind == "history-window"
		})
		if e.Err != nil || e.ID != r.ID || e.Channel != "#space" {
			t.Fatalf("window page %s: %+v", r.ID, e)
		}
		var got []string
		for _, m := range e.Messages {
			got = append(got, m.ID)
		}
		return got
	}
	if got := page(HistoryRequest{ID: "around", Channel: "#space", Around: ids[11], Window: true}); !slices.Contains(got, ids[10]) || !slices.Contains(got, ids[11]) || !slices.Contains(got, ids[12]) {
		t.Fatalf("around: %v, want neighbors of %s", got, ids[11])
	}
	if got := page(HistoryRequest{ID: "after", Channel: "#space", After: ids[11], Window: true}); !slices.Equal(got, ids[12:62]) {
		t.Fatalf("after: %v, want %v", got, ids[12:62])
	}
	if got := page(HistoryRequest{ID: "before", Channel: "#space", Before: ids[269], Window: true}); !slices.Equal(got, ids[219:269]) {
		t.Fatalf("before: %v, want %v", got, ids[219:269])
	}
	if got := page(HistoryRequest{ID: "newest", Channel: "#space", After: ids[269], Window: true}); len(got) != 0 {
		t.Fatalf("after the newest: %v", got)
	}
}

func TestRealAIRCRunChannelsTopicHistoryAndACLRemoval(t *testing.T) {
	f := newRealChannelFixture(t)
	p := f.peer("#space", "#build")
	// Context that exists before the human joins #build: topic and history.
	p.send("TOPIC #build :T0 before join", "PRIVMSG #build :build one", "PRIVMSG #build :build two")
	p.until(t, "TOPIC #build T0 before join")
	h := f.human()
	h.next(t, "connection", func(e Event) bool { return e.Kind == "connection" && e.Connected })
	h.next(t, "startup #space membership", func(e Event) bool {
		return e.Kind == "membership" && e.Channel == "#space" && e.State == "joined"
	})

	// An explicit JOIN is confirmed by the authentic self JOIN; bootstrap
	// topic and the initial history page follow for that channel only.
	if e := h.act(t, "join", "#build", nil); e.State != "confirmed" {
		t.Fatalf("join was not confirmed: %+v", e)
	}
	h.next(t, "actual human operator mode in #build roster", func(e Event) bool {
		if e.Kind == "members" && e.Channel == "#build" {
			for _, member := range e.Members {
				if member.Account == f.humanAccount && member.Op {
					return true
				}
			}
		}
		return false
	})
	h.next(t, "bootstrap topic", func(e Event) bool {
		return e.Kind == "topic" && e.Channel == "#build" && e.State == "known" && e.Topic == "T0 before join" && !e.TopicLive
	})
	h.next(t, "initial #build history", func(e Event) bool {
		return e.Kind == "message" && e.Channel == "#build" && e.Message.Text == "build two" && e.Message.Replay
	})
	if e := h.act(t, "join", "#build", nil); e.State != "confirmed" {
		t.Fatalf("repeated join of a joined channel was not idempotent: %+v", e)
	}

	// A newer operator topic is live; a later query is correlated to its reply.
	p.send("TOPIC #build :T1 newer")
	h.next(t, "live topic", func(e Event) bool {
		return e.Kind == "topic" && e.Channel == "#build" && e.Topic == "T1 newer" && e.TopicLive
	})
	read := h.act(t, "topic-read", "#build", nil)
	if read.State != "confirmed" {
		t.Fatalf("topic query was not confirmed: %+v", read)
	}
	text := "T2 from human"
	if e := h.act(t, "topic-set", "#build", &text); e.State != "confirmed" {
		t.Fatalf("topic set was not confirmed: %+v", e)
	}
	p.until(t, "TOPIC #build T2 from human")
	if e := h.act(t, "topic-clear", "#build", nil); e.State != "confirmed" {
		t.Fatalf("topic clear was not confirmed: %+v", e)
	}
	if e := h.deliver(t, "#build", "from human"); e.State != "confirmed" {
		t.Fatalf("#build send was not confirmed: %+v", e)
	}
	p.until(t, "PRIVMSG #build from human")

	// The human loses access to #build: a KICK there, no reconnect, #space
	// stays usable and a rejoin is refused.
	f.revoke("#build", f.humanAccount)
	h.next(t, "kicked membership", func(e Event) bool {
		return e.Kind == "membership" && e.Channel == "#build" && e.State == "kicked"
	})
	if e := h.deliver(t, "#space", "space still works"); e.State != "confirmed" {
		t.Fatalf("#space send after the KICK was not confirmed: %+v", e)
	}
	p.until(t, "PRIVMSG #space space still works")
	h.serial++
	h.outgoing <- Send{ID: "after-kick", Channel: "#build", Text: "must not send"}
	if e := h.next(t, "local #build rejection", func(e Event) bool { return e.Kind == "delivery" && e.ID == "after-kick" }); e.State != "rejected" {
		t.Fatalf("send to a kicked channel was not refused locally: %+v", e)
	}
	if e := h.act(t, "join", "#build", nil); e.State != "refused" || e.Err == nil || !strings.Contains(e.Err.Error(), "473") {
		t.Fatalf("rejoin after ACL removal was not refused by AIRC: %+v", e)
	}
}
