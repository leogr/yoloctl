package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmwire"
)

func TestChoiceOperatorsInHostChat(t *testing.T) {
	store, inventory, room, _ := attachObserveFixture(t)
	operator := room.Members[0]
	room, err := store.SetOperators(map[string]bool{operator.ID: true}, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := store.Render(room)
	if err != nil {
		t.Fatal(err)
	}
	account, _ := managedchat.AuthAccount(operator.ID)
	frame, calls := choiceOperatorHostFixture(t, store, room, account)
	if op := controllerOperations["chat.choice-operators"]; op.BoxAllowed || op.Mutates || operatorChatMethod("chat.choice-operators") {
		t.Fatalf("unexpected operator or mutation admission: %+v", op)
	}
	operatorCtx := withControllerPrincipal(t.Context(), controller.Principal{Box: "coder"})
	if err := runControllerChoiceOperators(operatorCtx, controller.Request{}, nil); err == nil {
		t.Fatal("operator principal reached the host-only read")
	}
	refused := errors.New("reload acknowledgment lost")
	if err := recordAppliedChoiceOperators(t.Context(), managedchat.Control{}, store, room, proof, refused); !errors.Is(err, refused) {
		t.Fatal("lost acknowledgment was masked", err)
	}
	if frame := frame(0); strings.Contains(frame, "closed · ✓ Recorded") {
		t.Fatal("desired role was treated as applied")
	}
	if err := recordAppliedChoiceOperators(t.Context(), managedchat.Control{}, store, room, proof, nil); err != nil {
		t.Fatal(err)
	}
	if frame := frame(1); strings.Count(frame, "closed · ✓ Recorded · coder") != 1 || strings.Count(frame, "closed · ✓ Recorded") != 1 {
		t.Fatalf("host did not distinguish the verified operator from the ordinary peer:\n%s", frame)
	}
	if *calls != 2 {
		t.Fatalf("choice operator reads = %d", *calls)
	}
}

// choiceOperatorHostFixture opens a fresh host view through its catalog event
// and real typed history read. The fixture replaces only the controller bridge.
func choiceOperatorHostFixture(t *testing.T, store managedchat.Store, room *managedchat.Room, account string) (func(uint64) string, *int) {
	t.Helper()
	oldStore := nativeChatStoreFn
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
	t.Cleanup(func() { nativeChatStoreFn = oldStore })
	header, err := chatstream.RoomHeader(room)
	if err != nil {
		t.Fatal(err)
	}
	channel := room.ChannelCatalog()[0]
	link := &chatLink{id: 1, ctx: t.Context()}
	calls := 0
	target := controllerTarget{Space: "work", Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
		calls++
		if req.Method != "chat.choice-operators" {
			t.Fatalf("unexpected request %q", req.Method)
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > chatOptionalObservationTimeout {
			t.Fatal("optional read has no link deadline")
		}
		return runControllerChoiceOperators(ctx, req, streams.Out)
	}}
	session := &chatSession{link: link, header: header, target: target}
	identities, _ := chatIdentities(header)
	model := chatui.New(chatui.Options{
		RoomID: header.RoomID, Channel: header.Channel, Account: header.SelfAccount, Nick: header.Nick,
		Identities: identities, YourCall: chatYourCall(header), LoadChoiceOperators: session.loadChoiceOperators,
	})
	model.Update(tea.WindowSizeMsg{Width: 120, Height: 25})
	model.Update(chatui.RefreshLinkMsg{Link: link.id})
	model.Update(chatui.ConnectionMsg{Connected: true})
	feed := func(id, account, nick, text string) {
		model.Update(chatui.IncomingMsg{Message: chatui.Message{ID: id, Channel: channel.Name, Account: account, Nick: nick,
			ChannelID: channel.ID, RoomID: room.ID, Text: text}})
	}
	feed("00000000-0000-0000-0000-000000000001", "worker", "worker", "```choices\nShip it?\n- Yes\n```")
	feed("00000000-0000-0000-0000-000000000002", "worker", "worker", "```choices\nCut the tag?\n- Yes\n```")
	feed("00000000-0000-0000-0000-000000000003", account, "coder", "```choices:recorded\nm:AAAAAAAAAAAAAAAAAAAAAQ\n```")
	feed("00000000-0000-0000-0000-000000000004", "ordinary", "coordinator", "```choices:recorded\nm:AAAAAAAAAAAAAAAAAAAAAg\n```")
	event := func(sequence uint64) chatstream.Event {
		return chatstream.Event{Kind: "catalog", Catalog: &chatstream.Catalog{Header: header, Read: chatstream.CatalogRead{Link: link.id, Sequence: sequence}}}
	}
	deliver := func(msg tea.Msg) {
		t.Helper()
		_, cmd := model.Update(msg)
		if cmd == nil {
			t.Fatal("expected an optional controller read")
		}
		var run func(tea.Msg)
		run = func(result tea.Msg) {
			switch batch := result.(type) {
			case tea.BatchMsg:
				for _, piece := range batch {
					run(piece())
				}
			default:
				model.Update(result)
			}
		}
		run(cmd())
	}
	return func(sequence uint64) string {
		deliver(session.viewEvent(link, event(sequence)))
		return ansi.Strip(model.View().Content)
	}, &calls
}

func TestChoiceOperatorsFirstSeedViaMatchingEnsure(t *testing.T) {
	for _, sizeBound := range []bool{false, true} {
		name := "legacy"
		if sizeBound {
			name = "full compact archive catalog"
		}
		t.Run(name, func(t *testing.T) {
			store, inventory, room := choiceOperatorFixture(t)
			operator := room.Members[0]
			var err error
			room, err = store.SetOperators(map[string]bool{operator.ID: true}, room.Generation, inventory)
			if err != nil {
				t.Fatal(err)
			}
			if sizeBound {
				room = fullChoiceOperatorRoom(t, store, inventory, room)
			}
			before, err := os.ReadFile(filepath.Join(store.Disk, layout.ChatManifest))
			if err != nil {
				t.Fatal(err)
			}
			proof, err := store.Render(room)
			if err != nil {
				t.Fatal(err)
			}
			scope := choiceOperatorScope{DiskID: room.DiskID, RoomID: room.ID, ChannelIDs: []string{room.ChannelCatalog()[0].ID}}
			history, err := readChoiceOperators(store, scope)
			if err != nil || len(history.Accounts[scope.ChannelIDs[0]]) != 0 {
				t.Fatal("desired data seeded history", history, err)
			}
			control, reads := choiceOperatorStatusControl(t, proof)
			previousObserve, previousControl := observeEnsureChatService, ensureChatServiceControl
			t.Cleanup(func() { observeEnsureChatService, ensureChatServiceControl = previousObserve, previousControl })
			observeEnsureChatService = func(context.Context, *container.Client, *managedchat.Room) (vmwire.UnitProcess, error) {
				return vmwire.UnitProcess{State: "active"}, nil
			}
			ensureChatServiceControl = func(context.Context, string, *managedchat.Room) (managedchat.Control, error) { return control, nil }
			err = ensureManagedChatService(held(t.Context()), "work", store, room, nil)
			if err != nil || reads.Load() != 1 {
				t.Fatal("matching ensure did not use one verified status", reads.Load(), err)
			}
			after, err := os.ReadFile(filepath.Join(store.Disk, layout.ChatManifest))
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("ensure changed desired room bytes or generation", err)
			}
			account, _ := managedchat.AuthAccount(operator.ID)
			frame, calls := choiceOperatorHostFixture(t, store, room, account)
			if rendered := frame(0); !strings.Contains(rendered, "closed · ✓ Recorded · coder") || *calls != 1 {
				t.Fatalf("first catalog did not recognize the seeded operator (%d reads):\n%s", *calls, rendered)
			}
		})
	}
}

// Use archived rosters to reach the compact room document limit.
func fullChoiceOperatorRoom(t *testing.T, store managedchat.Store, inventory managedchat.Inventory, room *managedchat.Room) *managedchat.Room {
	t.Helper()
	for n := 1; n < 32; n++ {
		name := fmt.Sprintf("fixture-%02d", n)
		inventory.Declarations[name] = managedchat.NewID()
		var err error
		room, err = store.Enroll(managedchat.Box{Name: name, ID: inventory.Declarations[name]}, room.Generation, inventory)
		if err != nil {
			t.Fatal(err)
		}
	}
	var err error
	room, err = store.CreateChannel(room.ID, "#other", room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	appendArchive := func(boxes, namePadding int) {
		index := len(room.ArchivedChannels)
		members := []string{room.Human.ID}
		for _, member := range room.Members[:boxes] {
			members = append(members, member.ID)
		}
		slices.Sort(members)
		room.ArchivedChannels = append(room.ArchivedChannels, managedchat.ArchivedChannel{
			Channel: managedchat.Channel{
				ID: managedchat.NewID(), Name: fmt.Sprintf("#archive-%04d%s", index, strings.Repeat("x", namePadding)), Members: members,
			},
			AIRCID: fmt.Sprintf("00000000-0000-0000-0001-%012x", index),
		})
	}
	appendArchive(0, 0)
	first, err := room.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	entry, err := json.Marshal(room.ArchivedChannels[0])
	if err != nil {
		t.Fatal(err)
	}
	const memberBytes = 35 // a 32-byte ID, quotes and a comma
	emptySize := len(entry) + 1
	fullSize := emptySize + len(room.Members)*memberBytes
	remaining := managedchat.MaxDocument - len(first)
	for remaining >= fullSize+emptySize {
		appendArchive(len(room.Members), 0)
		remaining -= fullSize
	}
	// Leave enough for the final entry. Its name absorbs up to one member's
	// worth of bytes within the channel-name limit.
	if remaining >= fullSize+memberBytes {
		appendArchive(0, 0)
		remaining -= emptySize
	}
	last := remaining - emptySize
	appendArchive(last/memberBytes, last%memberBytes)
	raw, err := room.Marshal()
	if err != nil || len(raw) != managedchat.MaxDocument {
		t.Fatal("compact archive fixture size", len(raw), err)
	}
	if err := os.WriteFile(filepath.Join(store.Disk, layout.ChatManifest), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return room
}

func choiceOperatorStatusControl(t *testing.T, proof managedchat.Rendered) (managedchat.Control, *atomic.Int32) {
	t.Helper()
	socket := filepath.Join(shortSocketDir(t), "control.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	status := managedchat.Applied{
		Features:    managedchat.Features{Protocol: 1, Features: []string{"unix-listeners", "control-reload", "acl-revoke", "server-presence"}},
		Incarnation: managedchat.NewID(), Generation: proof.Generation, ConfigSHA256: proof.ConfigSHA256,
		Listeners: managedchat.Listeners{IRC: "unix", Artifacts: "unix"}, ConfiguredAccounts: uint64(len(proof.Accounts)),
	}
	var reads atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.AcceptUnix()
			if err != nil {
				return
			}
			var req struct{ Op string }
			if err := json.NewDecoder(conn).Decode(&req); err != nil || req.Op != "status" {
				t.Errorf("expected a status read without reload, got %q: %v", req.Op, err)
				_ = conn.Close()
				continue
			}
			reads.Add(1)
			_ = json.NewEncoder(conn).Encode(map[string]any{"ok": true, "result": status})
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
	})
	return managedchat.Control{Socket: socket, VerifyPeer: func(*net.UnixConn) error { return nil }}, &reads
}
