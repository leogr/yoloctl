package chatstream

import "testing"

func TestRestoreChannelsContinuesAfterCorrelatedNativeDenial(t *testing.T) {
	for _, matched := range []bool{true, false} {
		d, events, requests := channelDriverFixture(t)
		build, space := d.channels["#build"], d.channels["#space"]
		build.membership, space.membership = "left", "left"
		d.joinedPreference = func(Header) ([]string, error) { return []string{build.id, space.id}, nil }
		d.selectRestore(d.catalog)
		exchange := d.wire.exchangeFn
		d.wire.exchangeFn = func(request Request) (envelope, error) {
			if request.Channel == "#build" {
				channel := "#space"
				if matched {
					channel = request.Channel
				}
				return envelope{ID: request.ID, Operation: request.Op, Channel: channel, Code: JoinAccessDenied, Error: "access was revoked"}, nil
			}
			return exchange(request)
		}
		err := d.joinNext()
		if !matched {
			if err == nil || len(*events) != 0 || len(*requests) != 0 {
				t.Fatalf("uncorrelated refusal settled a request: %v, %v, %v", err, *events, *requests)
			}
			continue
		}
		if err != nil || len(*events) != 1 || (*events)[0].Kind != "restore-error" || (*events)[0].Channel != "#build" || build.membership != "left" {
			t.Fatalf("correlated refusal abandoned the stream: %v, %v", err, *events)
		}
		if err := d.joinNext(); err != nil || len(*requests) != 1 || (*requests)[0].Channel != "#space" {
			t.Fatalf("other channel was not joined on the same connection: %v, %v", err, *requests)
		}
		if err := d.record(selfRecord(d, "JOIN", "#space")); err != nil {
			t.Fatal(err)
		}
		if space.membership != "joined" || d.control != nil {
			t.Fatal("the later JOIN did not complete")
		}
		for _, event := range *events {
			if event.MembershipChange != nil {
				t.Fatal("automatic restore wrote a membership preference")
			}
		}
	}
}

func TestJoinedPreferenceNeedsConfirmedMembership(t *testing.T) {
	d, events, _ := channelDriverFixture(t)
	channel := d.channels["#build"]
	channel.membership = "left"
	d.joinedPreference = func(Header) ([]string, error) { return nil, nil }
	if err := d.action(Action{ID: "manual", Kind: "join", Channel: "#build"}); err != nil {
		t.Fatal(err)
	}
	if len(*events) != 1 || (*events)[0].MembershipChange != nil {
		t.Fatal("the queue acknowledgement changed the joined preference")
	}
	if err := d.record(selfRecord(d, "JOIN", "#build")); err != nil {
		t.Fatal(err)
	}
	if err := d.record(record{Command: "KICK", Prefix: "peer!peer@airc", Params: []string{"#build", d.wire.header.Nick, "leave"}}); err != nil {
		t.Fatal(err)
	}
	var changes []MembershipChange
	for _, e := range *events {
		if e.MembershipChange != nil {
			changes = append(changes, *e.MembershipChange)
		}
	}
	if len(changes) != 2 || changes[0] != (MembershipChange{ChannelID: channel.id, Joined: true}) || changes[1] != (MembershipChange{ChannelID: channel.id}) {
		t.Fatalf("JOIN and KICK outcomes %v", changes)
	}
}
