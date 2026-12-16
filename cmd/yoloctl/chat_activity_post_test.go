package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/chatpublish"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
)

func TestChatActivityClassificationMatchesControllerRegistry(t *testing.T) {
	box := strings.Fields("box.create box.copy box.start box.stop box.restart box.cache.clear box.destroy box.recreate box.reconcile box.edit.apply box.set box.exec box.attach chat.connect chat.disconnect")
	wantBox := make(map[string]bool)
	for _, name := range box {
		wantBox[name] = true
		if !controllerOperations[name].Mutates {
			t.Errorf("missing box method %s", name)
		}
	}
	mutations := 0
	for method, op := range controllerOperations {
		var want controller.ChatActivityScope
		if op.Mutates {
			mutations++
			// Image preparation reports its result through the CLI and Activity.
			// The chat stream is the person's own view, which shows its outcome.
			if method != "image.prepare" && method != "chat.stream" {
				want = controller.ChatActivitySpace
			}
			if !chatActivityMethod(method) {
				t.Errorf("registered method would fail the receiver's check: %s", method)
			}
		}
		if wantBox[method] {
			want = controller.ChatActivityBox
		}
		if got := controller.ChatActivityMethod(method); got != want {
			t.Errorf("%s classification = %v, want %v", method, got, want)
		}
	}
	if mutations != 56 {
		t.Errorf("registry has %d mutating methods; review Activity publication when adding a command", mutations)
	}
	for _, method := range []string{"image.job", "image.cleanup", "trigger.run", "box.future", "account.future"} {
		if got := controller.ChatActivityMethod(method); got != 0 {
			t.Errorf("silent method %s classification = %v", method, got)
		}
	}
}

func TestChatActivityProducerMatchesRealPairFixtures(t *testing.T) {
	// The pinned daemon's offline account fixture checks historical payload
	// compatibility. Its configured membership selector predates live joins.
	raw, err := os.ReadFile("../../internal/chatstream/testdata/activity-posts.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	room, load := activityPostRoom()
	for _, tc := range []struct {
		name, id, method, target string
		asker                    string
	}{
		{name: "all", id: "AAAABBBBCCCCDDDDEEEE", method: "audit.disable"},
		{name: "offline account", id: "FFFFGGGGHHHHIIIIJJJJ", method: "box.start", target: "qa-1", asker: "opus"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failure := controller.ChatActivityFailure{ID: tc.id, Method: tc.method, Target: tc.target, Asker: tc.asker, Exit: 2, Duration: 3 * time.Second}
			post, err := buildChatActivity(room, failure, load)
			if err != nil {
				t.Fatal(err)
			}
			want := struct {
				Kind, Severity, Text string
				Data                 map[string]any
			}{}
			if err := json.Unmarshal(fixtures[tc.name], &want); err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(post.Data)
			if err != nil {
				t.Fatal(err)
			}
			wantData, err := json.Marshal(want.Data)
			if err != nil {
				t.Fatal(err)
			}
			if post.Kind != want.Kind || post.Severity != want.Severity || post.Text != want.Text || string(data) != string(wantData) {
				t.Fatalf("producer: %+v, fixture: %+v", post, want)
			}
			record := chatstream.SystemRecord{Origin: "local", Publisher: chatstream.ActivitySource, Kind: post.Kind, Data: data}
			if line := chatActivity(&record, post.Text); line == nil || line.Operation != failure.ID {
				t.Fatalf("produced record rejected by the view: %+v", line)
			}
		})
	}
}

func activityPostRoom() (*managedchat.Room, func(string) (*agentbox.Config, error)) {
	enroll := func(name string) managedchat.Member {
		return managedchat.Member{ID: managedchat.NewID(), Name: name, BoxID: managedchat.NewID()}
	}
	room := &managedchat.Room{
		Human:  managedchat.Member{ID: managedchat.NewID(), Name: "leogr"},
		Server: managedchat.Box{ID: managedchat.NewID(), Name: "chat-server"},
		Members: []managedchat.Member{
			enroll("qa-1"), enroll("opus"), enroll("revoked"), enroll("replacement"),
		},
	}
	room.Members[2].Revoked = true
	load := func(name string) (*agentbox.Config, error) {
		if name == "unenrolled" {
			return &agentbox.Config{Name: name, ID: managedchat.NewID()}, nil
		}
		for _, member := range room.Members {
			if member.Name == name {
				id := member.BoxID
				if name == "replacement" {
					id = managedchat.NewID()
				}
				return &agentbox.Config{Name: name, ID: id, Account: "SENTINEL-native-account"}, nil
			}
		}
		return nil, fs.ErrNotExist
	}
	return room, load
}

func TestChatActivityUsesOnlyVerifiedRoomAccounts(t *testing.T) {
	room, load := activityPostRoom()
	qa, _ := managedchat.AuthAccount(room.Members[0].ID)
	opus, _ := managedchat.AuthAccount(room.Members[1].ID)
	operator := "opus"
	for _, tc := range []struct {
		name, target, actor string
		asker               string
		trigger             bool
		to                  chatpublish.SystemTarget
	}{
		{name: "target alone even with separate asker", target: "qa-1", actor: "@opus", asker: operator, to: chatpublish.SystemTarget{JoinedAccount: qa}},
		{name: "operator targets self", target: operator, actor: "@opus", asker: operator, to: chatpublish.SystemTarget{JoinedAccount: opus}},
		{name: "human displayed", target: "qa-1", actor: "leogr", to: chatpublish.SystemTarget{JoinedAccount: qa}},
		{name: "unenrolled box", target: "unenrolled", asker: operator},
		{name: "chat server", target: "chat-server", asker: operator},
		{name: "missing box targeted by operator", target: "missing", asker: operator},
		{name: "missing box targeted by human", target: "missing"},
		{name: "revoked outside chat", target: "revoked", asker: operator},
		{name: "mismatched declaration", target: "replacement", asker: operator},
		{name: "outside operator display", target: "qa-1", actor: "outside", asker: "outside", to: chatpublish.SystemTarget{JoinedAccount: qa}},
		{name: "trigger label", target: "qa-1", actor: "trigger on opus", asker: operator, trigger: true, to: chatpublish.SystemTarget{JoinedAccount: qa}},
		{name: "self trigger label", target: operator, actor: "trigger on opus", asker: operator, trigger: true, to: chatpublish.SystemTarget{JoinedAccount: opus}},
		{name: "trigger targets missing box", target: "missing", asker: operator, trigger: true},
		{name: "space method", actor: "@opus", asker: operator, to: chatpublish.SystemTarget{All: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			post, err := buildChatActivity(room, controller.ChatActivityFailure{Target: tc.target, Asker: tc.asker, Trigger: tc.trigger, Method: "box.start",
				ID: "test-request-0123456789", Exit: 5, Recovered: true, Duration: time.Minute + time.Second}, load)
			if err != nil || !reflect.DeepEqual(post.To, tc.to) {
				t.Fatalf("post = %+v, error %v, want audience %+v", post, err, tc.to)
			}
			if tc.actor == "" {
				if post.Text != "" || post.Data != nil {
					t.Fatalf("unexpected post: %+v", post)
				}
				return
			}
			if !strings.HasSuffix(post.Text, "failed (exit 5) · recovered · by "+tc.actor+" · 1 m 01 s") || strings.Contains(post.Text, "SENTINEL") {
				t.Fatalf("unexpected text: %q", post.Text)
			}
			gotTarget, hasTarget := post.Data["target"]
			wantFields := 4
			if tc.target != "" {
				wantFields++
			}
			if hasTarget != (tc.target != "") || hasTarget && gotTarget != tc.target || len(post.Data) != wantFields {
				t.Fatalf("unexpected data: %+v", post.Data)
			}
		})
	}
	for _, nick := range []string{"ALL", "hErE"} {
		room.Members[1].Nickname = nick
		post, err := buildChatActivity(room, controller.ChatActivityFailure{Target: "qa-1", Asker: operator}, load)
		if err != nil || !strings.Contains(post.Text, " · by @"+opus+" · ") {
			t.Fatalf("reserved nickname %q: %+v, %v", nick, post, err)
		}
	}
	readError := errors.New("SENTINEL-decode")
	post, err := buildChatActivity(room, controller.ChatActivityFailure{Target: "qa-1", Asker: operator}, func(name string) (*agentbox.Config, error) {
		if name == "qa-1" {
			return nil, readError
		}
		return load(name)
	})
	if !errors.Is(err, readError) || post.Text != "" {
		t.Fatalf("unreadable declaration created a post: %+v, %v", post, err)
	}
}
