package chatstream

import (
	"slices"
	"testing"
)

func TestListenerRosterBootstrapAndConnectionEpoch(t *testing.T) {
	for _, capable := range []bool{false, true} {
		name := "unsupported"
		if capable {
			name = "capable"
		}
		t.Run(name, func(t *testing.T) {
			d, events, _ := channelDriverFixture(t)
			d.wire.listener = capable
			for _, ch := range d.channels {
				ch.adapter.listener = capable
			}
			var cursor uint64
			push := func(r record) {
				t.Helper()
				cursor++
				r.Cursor = cursor
				if err := d.record(r); err != nil {
					t.Fatal(err)
				}
			}
			peer := func(nick, account, command string, params ...string) record {
				return record{Command: command, Prefix: nick + "!" + account + "@airc", Params: params}
			}
			lastRoster := func(channel string) Event {
				t.Helper()
				for _, e := range slices.Backward(*events) {
					if e.Kind == "members" && e.Channel == channel {
						return e
					}
				}
				t.Fatalf("no roster emitted for %s", channel)
				return Event{}
			}
			assertListener := func(channel, nick, want string) {
				t.Helper()
				e := lastRoster(channel)
				i := slices.IndexFunc(e.Members, func(m Member) bool { return m.Nick == nick })
				if i < 0 || e.Members[i].Listener != want {
					t.Fatalf("%s listener for %s should be %q: %+v", channel, nick, want, e)
				}
			}
			on, off := "", ""
			if capable {
				on, off = "on", "off"
			}
			for _, channel := range []string{"#space", "#build"} {
				push(selfRecord(d, "JOIN", channel))
				push(peer("opus", "agent", "LISTENER", "on"))
				push(peer("other-channel", "other", "LISTENER", "on"))
				push(numericRecord(d, "353", "=", channel, "opus silent old leo"))
				push(numericRecord(d, "366", channel, "End of NAMES"))
				if e := lastRoster(channel); e.ListenerComplete || len(e.Members) != 4 {
					t.Fatalf("NAMES did not produce the expected incomplete roster: %+v", e)
				}
				unverified := lastRoster(channel)
				i := slices.IndexFunc(unverified.Members, func(m Member) bool { return m.Nick == "opus" })
				if i < 0 || unverified.Members[i].Account != "" || unverified.Members[i].Listener != "" {
					t.Fatalf("listener snapshot supplied availability identity before WHO: %+v", unverified)
				}
				push(peer("opus", "agent", "LISTENER", "on"))
				if got := lastRoster(channel); got.Members[i].Account != "" || got.Members[i].Listener != "" {
					t.Fatalf("listener update supplied availability identity after NAMES: %+v", got)
				}
				wantAfterWHO := on
				if channel == "#build" {
					message := peer("opus", "agent", "PRIVMSG", channel, "live during bootstrap")
					message.Tags = map[string]string{"account": "agent", "msgid": "during-bootstrap"}
					push(message)
					push(peer("opus", "agent", "LISTENER", "off"))
					assertListener(channel, "opus", off)
					wantAfterWHO = off
				}
				for _, m := range []struct{ nick, account string }{
					{"opus", "agent"}, {"silent", "agent"}, {"old", "old"}, {"leo", d.wire.header.SelfAccount},
				} {
					flags := "H"
					if m.nick == "opus" {
						flags = "G"
					}
					push(numericRecord(d, "352", channel, m.account, "airc", d.serverPrefix(), m.nick, flags, "0 peer"))
				}
				push(numericRecord(d, "315", channel, "End of WHO"))
				if e := lastRoster(channel); e.ListenerComplete != capable {
					t.Fatalf("wrong listener capability after WHO: %+v", e)
				}
				assertListener(channel, "opus", wantAfterWHO)
				if e := lastRoster(channel); !e.Members[i].Away || e.Members[i].Account != "agent" {
					t.Fatalf("WHO did not supply the listener's paired account and away flags: %+v", e)
				}
				assertListener(channel, "silent", "")
				assertListener(channel, "old", "")
				assertListener(channel, "leo", "")
			}

			assertListener("#space", "opus", off)
			push(peer("opus", "agent", "LISTENER", "on"))
			push(peer("opus", "wrong", "LISTENER", "off"))
			push(record{Command: "LISTENER", Prefix: "opus!agent@elsewhere", Params: []string{"off"}})
			assertListener("#space", "opus", on)
			push(peer("opus", "agent", "LISTENER", "off"))
			assertListener("#space", "opus", off)
			assertListener("#build", "opus", off)
			push(peer("silent", "agent", "LISTENER", "on"))
			push(peer("silent", "agent", "PART", "#space"))
			assertListener("#build", "silent", on)
			push(peer("silent", "agent", "QUIT"))
			push(peer("silent", "agent", "JOIN", "#build"))
			assertListener("#build", "silent", "")
			push(peer("opus", "agent", "LISTENER", "on"))
			push(peer("opus", "agent", "JOIN", "#space"))
			assertListener("#space", "opus", "")
			assertListener("#build", "opus", on)

			d.gap()
			push(peer("opus", "agent", "LISTENER", "on"))
			for _, channel := range d.channels {
				if channel.adapter.listenerComplete || len(channel.adapter.roster) != 0 || len(channel.adapter.listenerBootstrap) != 0 {
					t.Fatalf("gap left listener evidence behind: %+v", channel.adapter)
				}
			}
			for _, e := range *events {
				if e.Kind == "message" && e.Message.ID != "during-bootstrap" || e.Kind == "availability" && e.State != "unknown" {
					t.Fatalf("listener reports generated a message or availability transition: %+v", e)
				}
			}
		})
	}
}
