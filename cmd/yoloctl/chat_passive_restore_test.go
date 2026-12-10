package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
)

func TestChatPassiveRestoreReadsStatusOnly(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{Human: "human", backend: managedchat.ServerBackendFirecracker}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		status managedchat.Status
	}{
		{name: "missing"},
		{name: "stopped", status: managedchat.Status{Room: room, SetupRequired: true}},
		{name: "unconfirmed", status: managedchat.Status{Room: room}},
		{name: "ready", status: managedchat.Status{Room: room, ServerReady: true}},
		{name: "old human leaf", status: managedchat.Status{Room: room, ServerReady: true, HumanBootstrapPending: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var methods []string
			initial := tc.status
			target := controllerTarget{Space: "work", Call: func(_ context.Context, req controller.Request, i controller.ClientIO) error {
				methods = append(methods, req.Method)
				switch req.Method {
				case "chat.status":
					return json.NewEncoder(i.Out).Encode(initial)
				case "chat.ensure":
					var open chatEnsurePayload
					if err := json.Unmarshal(req.Payload, &open); err != nil || !open.ExplicitOpen {
						t.Fatalf("explicit reopen lost authority: %s, %v", req.Payload, err)
					}
					return json.NewEncoder(i.Out).Encode(managedchat.Status{Room: room, ServerReady: true})
				default:
					t.Fatalf("unexpected request %s", req.Method)
					return nil
				}
			}}
			cmd := newChatCmd()
			cmd.SetIn(strings.NewReader(""))
			h, err := openChatHeader(t.Context(), cmd, &target, true)
			if !slices.Equal(methods, []string{"chat.status"}) {
				t.Fatalf("passive restore requested %v", methods)
			}
			if tc.status.HumanBootstrapPending {
				if err == nil || !strings.Contains(err.Error(), "chat ensure") || h.RoomID != "" {
					t.Fatalf("passive restore did not surface the republish remedy: %v, %v", h, err)
				}
			} else if tc.status.ServerReady {
				if err != nil || h.RoomID != room.ID {
					t.Fatalf("ready room refused: %v, %v", h, err)
				}
			} else if !errors.Is(err, errChatRestoreNotReady) || h.RoomID != "" {
				t.Fatalf("non-ready room did not wait for Reopen chat: %v, %v", h, err)
			}
			if tc.name == "missing" || tc.name == "stopped" || tc.status.HumanBootstrapPending {
				h, err = openChatHeader(t.Context(), cmd, &target, false)
				want := []string{"chat.status", "chat.status", "chat.ensure"}
				if err != nil || h.RoomID != room.ID || !slices.Equal(methods, want) {
					t.Fatalf("explicit reopen: methods=%v, header=%+v, error=%v", methods, h, err)
				}
			}
		})
	}
}

func TestChatPassiveRestoreLosingReadinessOffersReopen(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{Human: "human", backend: managedchat.ServerBackendFirecracker}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	var methods []string
	target := controllerTarget{Space: "work", Call: func(_ context.Context, req controller.Request, i controller.ClientIO) error {
		methods = append(methods, req.Method)
		if req.Method == "chat.status" {
			return json.NewEncoder(i.Out).Encode(managedchat.Status{Room: room, ServerReady: true})
		}
		if req.Method == "chat.stream" {
			return errChatServiceStopped // the unit stopped after status, before stream admission
		}
		return errors.New("unexpected effect during passive restore")
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	header, err := openChatHeader(ctx, newChatCmd(), &target, true)
	if err != nil {
		t.Fatal(err)
	}
	m := chatui.New(chatui.Options{Space: target.Space, Channel: header.Channel, PassiveRestore: true, Reconnect: func() tea.Cmd { return nil }})
	defer m.CloseLinks()
	session := chatSession{ctx: ctx, target: target, header: header}
	session.program = tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(nil), tea.WithoutRenderer(), tea.WithOutput(io.Discard), tea.WithoutSignals())
	programDone := make(chan error, 1)
	go func() {
		_, err := session.program.Run()
		programDone <- err
	}()
	defer session.program.Quit()
	session.start(false)
	select {
	case <-session.current().done:
	case <-ctx.Done():
		t.Fatal("failed stream did not end")
	}
	session.program.Quit()
	if err := <-programDone; err != nil {
		t.Fatal(err)
	}
	// The headless program has no terminal size; paint its final model in
	// the same geometry as an actual chat pane.
	m.Update(tea.WindowSizeMsg{Width: 55, Height: 24})
	if frame := ansi.Strip(m.View().Content); !strings.Contains(frame, " Reopen chat  · Shift+Tab focus") {
		t.Fatalf("lost readiness did not offer an explicit reopen:\n%s", frame)
	}
	if !slices.Equal(methods, []string{"chat.status", "chat.stream"}) {
		t.Fatalf("lost readiness requested %v", methods)
	}
}
