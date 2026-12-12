package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/chatpublish"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spacelock"
)

func posterControlFixture(t *testing.T, replies ...string) (managedchat.Control, <-chan string, *int) {
	t.Helper()
	dir, err := os.MkdirTemp("", "yc-poster-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "control.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan string, len(replies))
	go func() {
		defer close(requests)
		for _, reply := range replies {
			conn, err := listener.AcceptUnix()
			if err != nil {
				return
			}
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			line, _ := bufio.NewReader(conn).ReadString('\n')
			requests <- line
			_, _ = conn.Write([]byte(reply))
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		for range requests {
		}
	})
	var verified int
	return managedchat.Control{Socket: path, VerifyPeer: func(*net.UnixConn) error { verified++; return nil }}, requests, &verified
}

func postFixtureStatus(t *testing.T, incarnation string, feature bool) string {
	t.Helper()
	a := managedchat.Applied{
		Features:    managedchat.Features{Protocol: 1, Features: []string{"unix-listeners", "control-reload", "acl-revoke", "server-presence"}},
		Incarnation: incarnation, Generation: 1, ConfigSHA256: strings.Repeat("a", 64),
		Listeners: managedchat.Listeners{IRC: "unix", Artifacts: "unix"},
	}
	if feature {
		a.Features.Features = append(a.Features.Features, chatpublish.SystemLocalFeature)
	}
	wire, err := json.Marshal(map[string]any{"ok": true, "result": a})
	if err != nil {
		t.Fatal(err)
	}
	return string(wire) + "\n"
}

func TestChatSystemPosterUsesSelectedBackendWithoutSpaceLock(t *testing.T) {
	for _, backend := range []managedchat.ServerBackend{"", managedchat.ServerBackendFirecracker, managedchat.ServerBackendVM} {
		t.Run("backend="+string(backend), func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			store, inventory := roomRuntimeFixture(t)
			room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "human", backend: backend}, inventory)
			if err != nil {
				t.Fatal(err)
			}
			if !backend.IsService() {
				cfg := agentbox.Config{Name: room.Server.Name, ID: room.Server.ID, Space: "work", Agent: "none", Account: "none", Image: defaultAgentboxImage,
					Workdir: agentbox.NewEphemeralWorkdir(room.Server.Name), Features: []string{"yolo.chat.skill"}, SessionCommand: managedServerArgv()}
				if err := cfg.Save(); err != nil {
					t.Fatal(err)
				}
			}
			before := managedchat.NewID()
			status := postFixtureStatus(t, before, true)
			control, requests, verified := posterControlFixture(t, status,
				`{"ok":true,"result":{"time":"2026-12-11T15:00:00Z","records":[{"channel":"#space","msgid":"example-id"}]}}`+"\n")
			oldStore, oldService, oldServer := nativeChatStoreFn, statusServiceControlFn, statusServerControlFn
			t.Cleanup(func() {
				nativeChatStoreFn, statusServiceControlFn, statusServerControlFn = oldStore, oldService, oldServer
			})
			nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
			statusServiceControlFn = func(_ context.Context, space string, r *managedchat.Room) (managedchat.Control, error) {
				if !backend.IsService() || space != "work" || r.Backend != backend || r.ID != room.ID {
					t.Fatalf("wrong service route: %s %+v", space, r)
				}
				return control, nil
			}
			statusServerControlFn = func(_ context.Context, r *managedchat.Room, cfg *agentbox.Config) (managedchat.Control, *container.Details, error) {
				if backend.IsService() || r.ID != room.ID || cfg.Name != room.Server.Name || cfg.ID != room.Server.ID || cfg.Space != "work" {
					t.Fatalf("wrong box route: %+v %+v", r, cfg)
				}
				return control, nil, nil
			}
			unlock, err := spacelock.Acquire(t.Context(), "work", true)
			if err != nil {
				t.Fatal(err)
			}
			defer unlock()
			var logs bytes.Buffer
			poster := &chatSystemPoster{space: "work", log: slog.New(slog.NewTextHandler(&logs, nil))}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			poster.post(ctx, chatpublish.SystemPost{Kind: "test.status", Severity: "info", Text: "Fixture", To: chatpublish.SystemTarget{All: true}})
			if *verified != 2 || logs.Len() != 0 {
				t.Fatalf("verified exchanges=%d, log: %s", *verified, &logs)
			}
			var ops []string
			for line := range requests {
				var request struct{ Op string }
				if err := json.Unmarshal([]byte(line), &request); err != nil {
					t.Fatal(err)
				}
				ops = append(ops, request.Op)
			}
			if !reflect.DeepEqual(ops, []string{"status", "system_publish"}) {
				t.Fatalf("ops = %v", ops)
			}
		})
	}
}

func TestChatSystemPosterDropsWithoutRetry(t *testing.T) {
	store, inventory := roomRuntimeFixture(t)
	if _, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "human", backend: managedchat.ServerBackendVM}, inventory); err != nil {
		t.Fatal(err)
	}
	oldStore, oldService := nativeChatStoreFn, statusServiceControlFn
	t.Cleanup(func() { nativeChatStoreFn, statusServiceControlFn = oldStore, oldService })
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
	incarnation := managedchat.NewID()
	unsupported := postFixtureStatus(t, incarnation, false)
	supported := postFixtureStatus(t, incarnation, true)
	for _, tc := range []struct {
		name         string
		replies      []string
		posts        int
		log, missing string
	}{
		{"stopped", nil, 1, "post dropped", "publish outcome is uncertain"},
		{"old feature set", []string{unsupported, unsupported}, 2, "lacks system-local", "outcome is uncertain"},
		{"rate refusal", []string{supported, `{"ok":false,"code":"RATE_LIMITED","error":"Retry in 42 ms"}` + "\n"}, 1, "RATE_LIMITED", "outcome is uncertain"},
		{"lost acknowledgment", []string{supported, ""}, 1, "publish outcome is uncertain", "post dropped"},
		{"malformed acknowledgment", []string{supported, `{"code":"RATE_LIMITED","error":"refused"}` + "\n"}, 1, "publish outcome is uncertain", "RATE_LIMITED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			control, _, verified := posterControlFixture(t, tc.replies...)
			statusServiceControlFn = func(context.Context, string, *managedchat.Room) (managedchat.Control, error) {
				if len(tc.replies) == 0 {
					return managedchat.Control{}, errChatServiceStopped
				}
				return control, nil
			}
			var logs bytes.Buffer
			poster := &chatSystemPoster{space: "work", log: slog.New(slog.NewTextHandler(&logs, nil))}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			for range tc.posts {
				poster.post(ctx, chatpublish.SystemPost{To: chatpublish.SystemTarget{All: true}})
			}
			if *verified != len(tc.replies) || strings.Count(logs.String(), "\n") != 1 || !strings.Contains(logs.String(), tc.log) || strings.Contains(logs.String(), tc.missing) {
				t.Fatalf("verified exchanges=%d, log: %s", *verified, &logs)
			}
		})
	}
}
