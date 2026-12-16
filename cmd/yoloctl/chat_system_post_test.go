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

func postFixtureStatus(t *testing.T, incarnation string, features ...string) string {
	t.Helper()
	a := managedchat.Applied{
		Features:    managedchat.Features{Protocol: 1, Features: []string{"unix-listeners", "control-reload", "acl-revoke", "server-presence"}},
		Incarnation: incarnation, Generation: 1, ConfigSHA256: strings.Repeat("a", 64),
		Listeners: managedchat.Listeners{IRC: "unix", Artifacts: "unix"},
	}
	a.Features.Features = append(a.Features.Features, features...)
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
			oldIncarnation, restartedIncarnation := managedchat.NewID(), managedchat.NewID()
			oldStatus := postFixtureStatus(t, oldIncarnation, chatpublish.SystemLocalFeature)
			restartedStatus := postFixtureStatus(t, restartedIncarnation, chatpublish.SystemLocalFeature)
			newStatus := postFixtureStatus(t, managedchat.NewID(), chatpublish.SystemLocalFeature, chatpublish.SystemLocalJoinedAccountFeature)
			ok := `{"ok":true,"result":{"time":"2026-12-11T15:00:00.123Z","records":[{"channel":"#dev","msgid":"example-id"}]}}` + "\n"
			control, requests, verified := posterControlFixture(t, oldStatus, ok, oldStatus, oldStatus, restartedStatus, newStatus, ok)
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
			boxPost := chatpublish.SystemPost{Kind: "test.status", Severity: "info", Text: "Fixture", To: chatpublish.SystemTarget{JoinedAccount: "qa-account"}}
			for range 4 {
				poster.post(ctx, boxPost)
			}
			if *verified != 7 {
				t.Fatalf("verified exchanges=%d, log: %s", *verified, &logs)
			}
			logText := logs.String()
			if strings.Count(logText, "\n") != 2 || strings.Count(logText, "lacks "+chatpublish.SystemLocalJoinedAccountFeature) != 2 ||
				!strings.Contains(logText, "incarnation="+oldIncarnation) || !strings.Contains(logText, "incarnation="+restartedIncarnation) {
				t.Fatalf("expected one joined-account warning per unsupported incarnation, log: %s", logText)
			}
			type controlRequest struct {
				Op string
				To json.RawMessage
			}
			var ops []controlRequest
			for line := range requests {
				var request controlRequest
				if err := json.Unmarshal([]byte(line), &request); err != nil {
					t.Fatal(err)
				}
				ops = append(ops, request)
			}
			want := []controlRequest{
				{Op: "status"},
				{Op: "system_publish", To: json.RawMessage(`{"all":true}`)},
				{Op: "status"},
				{Op: "status"},
				{Op: "status"},
				{Op: "status"},
				{Op: "system_publish", To: json.RawMessage(`{"joined_account":"qa-account"}`)},
			}
			if !reflect.DeepEqual(ops, want) {
				t.Fatalf("ops = %+v, want %+v", ops, want)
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
	unsupported := postFixtureStatus(t, incarnation)
	supported := postFixtureStatus(t, incarnation, chatpublish.SystemLocalFeature)
	joined := postFixtureStatus(t, incarnation, chatpublish.SystemLocalFeature, chatpublish.SystemLocalJoinedAccountFeature)
	for _, tc := range []struct {
		name         string
		replies      []string
		posts        int
		account      string
		log, missing string
	}{
		{name: "stopped", posts: 1, log: "post dropped", missing: "publish outcome is uncertain"},
		{name: "old feature set", replies: []string{unsupported, unsupported}, posts: 2, log: "lacks system-local", missing: "outcome is uncertain"},
		{name: "rate refusal", replies: []string{supported, `{"ok":false,"code":"RATE_LIMITED","error":"Retry in 42 ms"}` + "\n"}, posts: 1, log: "RATE_LIMITED", missing: "outcome is uncertain"},
		{name: "empty live joins", replies: []string{joined, `{"ok":false,"code":"NO_JOINED_CHANNELS","error":"no joins"}` + "\n"}, posts: 1, account: "qa-account"},
		{name: "unknown target", replies: []string{joined, `{"ok":false,"code":"INVALID_TARGET","error":"unknown account"}` + "\n"}, posts: 1, account: "qa-account", log: "INVALID_TARGET", missing: "outcome is uncertain"},
		{name: "lost acknowledgment", replies: []string{joined, ""}, posts: 1, account: "qa-account", log: "publish outcome is uncertain", missing: "post dropped"},
		{name: "malformed acknowledgment", replies: []string{supported, `{"code":"RATE_LIMITED","error":"refused"}` + "\n"}, posts: 1, log: "publish outcome is uncertain", missing: "RATE_LIMITED"},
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
				poster.post(ctx, chatpublish.SystemPost{To: chatpublish.SystemTarget{All: tc.account == "", JoinedAccount: tc.account}})
			}
			if *verified != len(tc.replies) {
				t.Fatalf("verified exchanges=%d, log: %s", *verified, &logs)
			}
			if tc.log == "" {
				if logs.Len() != 0 {
					t.Fatalf("expected quiet skip, log: %s", &logs)
				}
			} else if strings.Count(logs.String(), "\n") != 1 || !strings.Contains(logs.String(), tc.log) || strings.Contains(logs.String(), tc.missing) {
				t.Fatalf("unexpected log: %s", &logs)
			}
		})
	}
}
