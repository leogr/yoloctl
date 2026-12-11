package chatstream

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestRealAIRCHumanViewRestoresOnlyChosenChannels(t *testing.T) {
	launcher := clientLauncher(t)
	for _, selection := range []string{"private-only", "known-empty", "first-use", "server-refusal"} {
		t.Run(selection, func(t *testing.T) {
			f := newRealChannelFixture(t)
			f.header.NoInitialJoin = true
			f.write("human.toml", fmt.Sprintf("unix = \"endpoint/irc.sock\"\naccount = %q\nnick = %q\ntoken_file = \"token\"\nchannels = []\n", f.humanAccount, f.header.Nick))
			var ids []string
			want := "#space"
			switch selection {
			case "private-only":
				ids, want = []string{f.header.Channels[1].ID}, "#build"
				p := f.peer("#build")
				p.send("PRIVMSG #build :retained in the private channel", "PING :retained")
				p.until(t, " PONG ")
			case "known-empty":
				ids = []string{}
			case "server-refusal":
				ids = []string{f.header.Channels[1].ID, f.header.Channels[0].ID}
				p := f.peer("#build")
				p.send("MODE #build +b *!" + f.humanAccount + "@airc")
				p.until(t, " MODE #build +b ")
			}
			argv := ClientArgv(launcher, filepath.Join(f.bin, "airc"), filepath.Join(f.dir, "human.toml"), f.header.Nick, false, false)
			var selected bool
			h := f.streamWithPreference(f.header, exec.Command(argv[0], argv[1:]...), func(verified Header) ([]string, error) {
				if selected || !verified.NoInitialJoin || verified.SelfAccount != f.humanAccount {
					return nil, errors.New("unexpected or repeated startup preference read")
				}
				selected = true
				return ids, nil
			})
			h.next(t, "empty registration", func(e Event) bool {
				return e.Kind == "connection" && e.Connected && e.NoInitialJoin
			})
			if selection == "known-empty" {
				h.next(t, "default remains left", func(e Event) bool {
					return e.Kind == "membership" && e.Channel == "#space" && e.State == "left"
				})
				if e := h.act(t, "join", "#space", nil); e.State != "confirmed" {
					t.Fatalf("explicit JOIN from the empty view: %+v", e)
				}
				return
			}
			if selection == "server-refusal" {
				refused := h.next(t, "first saved JOIN refused", func(e Event) bool { return e.Kind == "restore-error" })
				if refused.Channel != "#build" || !strings.Contains(refused.Err.Error(), "474") {
					t.Fatalf("unexpected start refusal: %+v", refused)
				}
			}
			seeded := false
			h.next(t, "selected channel joined", func(e Event) bool {
				if e.MembershipChange != nil && e.MembershipChange.Seed {
					seeded = true
				}
				if e.Kind == "membership" && e.State == "joined" {
					if e.Channel != want {
						t.Fatalf("restored %s, want only %s", e.Channel, want)
					}
					return true
				}
				return false
			})
			if seeded != (selection == "first-use") {
				t.Fatalf("preference seeded=%v for %s", seeded, selection)
			}
			if selection == "private-only" {
				message := h.next(t, "private channel history", func(e Event) bool {
					return e.Kind == "message" && e.Channel == want && e.Message.Text == "retained in the private channel"
				})
				h.older <- HistoryRequest{ID: "saved-link", Channel: want, Lookup: message.Message.ID}
				found := h.next(t, "saved message link", func(e Event) bool {
					return e.Kind == "history-lookup" && e.ID == "saved-link"
				})
				if found.Err != nil || found.Message.ID != message.Message.ID {
					t.Fatalf("restored private channel link: %+v", found)
				}
			}
			if e := h.deliver(t, want, "restored channel is usable"); e.State != "confirmed" {
				t.Fatalf("restored stream did not send: %+v", e)
			}
		})
	}
}

// One human session per saved nickname on the pinned AIRC, through the
// production launcher. A second view is refused distinctly (NICK_HELD)
// without disturbing the first. An explicit take-over closes the first view
// loudly and for good, and the new view holds the saved nickname. A different
// account holding it stays an ordinary 433, even for a take-over.
func TestRealAIRCHumanViewTakeOver(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the client launcher's inherited /proc/self/fd descriptor is Linux-only")
	}
	launcher := clientLauncher(t)
	f := newRealChannelFixture(t)
	p := f.peer("#space")
	human, err := headerHuman(f.header)
	if err != nil {
		t.Fatal(err)
	}
	view := func(takeOver bool, stderr *bytes.Buffer) *channelStream {
		t.Helper()
		argv := ClientArgv(launcher, filepath.Join(f.bin, "airc"), filepath.Join(f.dir, "human.toml"), human.Nick, takeOver, false)
		client := exec.Command(argv[0], argv[1:]...)
		client.Stderr = stderr
		return f.stream(f.header, client)
	}
	connected := func(h *channelStream, what string) {
		t.Helper()
		h.next(t, what+" connection", func(e Event) bool { return e.Kind == "connection" && e.Connected })
		h.next(t, what+" #space membership", func(e Event) bool {
			return e.Kind == "membership" && e.Channel == "#space" && e.State == "joined"
		})
	}
	refused := func(h *channelStream, stderr *bytes.Buffer, what, want string) {
		t.Helper()
		select {
		case err := <-h.done:
			// Wait for exec.Cmd to finish draining stderr before inspecting it.
			h.close()
			if err == nil || !strings.Contains(stderr.String(), want) {
				t.Fatalf("%s: registration must fail visibly with %q: %v: %s", what, want, err, stderr)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("%s: the refused view did not end", what)
		}
	}

	var first bytes.Buffer
	a := view(false, &first)
	connected(a, "first view")
	if e := a.deliver(t, "#space", "from the first view"); e.State != "confirmed" {
		t.Fatalf("first view send was not confirmed: %+v", e)
	}
	p.until(t, ":"+human.Nick+"!"+f.humanAccount+"@airc PRIVMSG #space from the first view")

	// Without the user's take-over the second view only learns it is held.
	var second bytes.Buffer
	refused(view(false, &second), &second, "second view", "IRC registration failed (NICK_HELD)")
	if e := a.deliver(t, "#space", "first view unaffected"); e.State != "confirmed" {
		t.Fatalf("a refused view disturbed the live one: %+v", e)
	}

	// Take over: the first view ends with ErrTakenOver and stays down.
	var third bytes.Buffer
	c := view(true, &third)
	connected(c, "take-over view")
	select {
	case err := <-a.done:
		if !errors.Is(err, ErrTakenOver) {
			t.Fatalf("the replaced view must end as taken over: %v: %s", err, first.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the replaced view did not end")
	}
	a.close()
	p.until(t, ":"+human.Nick+"!"+f.humanAccount+"@airc QUIT Session taken over")
	if e := c.deliver(t, "#space", "from the take-over view"); e.State != "confirmed" {
		t.Fatalf("take-over view send was not confirmed: %+v", e)
	}
	p.until(t, ":"+human.Nick+"!"+f.humanAccount+"@airc PRIVMSG #space from the take-over view")

	// Another account holding the nickname is never taken over.
	c.close()
	p.until(t, " QUIT ")
	p.send("NICK " + human.Nick)
	p.until(t, ":opus!"+f.peerAccount+"@airc NICK "+human.Nick)
	var fourth bytes.Buffer
	refused(view(true, &fourth), &fourth, "take-over of another account's nickname", "IRC registration failed (433)")
}

func TestRealAIRCHumanChannelsAfterServerRestart(t *testing.T) {
	f := newRealChannelFixture(t)
	f.header.NoInitialJoin = true
	f.write("human.toml", fmt.Sprintf("unix = \"endpoint/irc.sock\"\naccount = %q\nnick = %q\ntoken_file = \"token\"\nchannels = []\n", f.humanAccount, f.header.Nick))
	picked := []string{f.header.Channels[0].ID, f.header.Channels[1].ID}
	open := func() *channelStream {
		client := exec.Command(filepath.Join(f.bin, "airc"), "--config", filepath.Join(f.dir, "human.toml"), "--jsonl", "2")
		return f.streamWithPreference(f.header, client, func(Header) ([]string, error) { return picked, nil })
	}
	usable := func(view *channelStream, stage string) {
		t.Helper()
		buildReady := false
		view.next(t, stage+" completed channel restore", func(e Event) bool {
			if e.Kind == "members" && e.Channel == "#build" && e.ListenerComplete {
				buildReady = true
			}
			return e.Kind == "channels-restored"
		})
		if !buildReady {
			t.Fatalf("%s opened sending before the second channel's WHO completed", stage)
		}
		for _, channel := range []string{"#space", "#build"} {
			id := stage + "-" + strings.TrimPrefix(channel, "#")
			view.outgoing <- Send{ID: id, Channel: channel, Text: id}
			e := view.next(t, id, func(e Event) bool { return e.Kind == "delivery" && e.ID == id })
			if e.State != "confirmed" {
				t.Fatalf("%s %s: %v", stage, channel, e.Err)
			}
		}
	}
	first := open()
	usable(first, "fresh")
	f.stopServer()
	select {
	case err := <-first.done:
		if err == nil {
			t.Fatal("server loss ended the stream without a disconnect error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server loss did not end the stream")
	}
	first.close()
	f.startServer()
	usable(open(), "reopened")
}
