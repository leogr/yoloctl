package chatpublish

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/managedchat"
)

func testControlSocket(t *testing.T, serve func(*net.UnixConn)) managedchat.Control {
	t.Helper()
	dir, err := os.MkdirTemp("", "yc-publish-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "control.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := listener.AcceptUnix()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		serve(conn)
	}()
	t.Cleanup(func() { _ = listener.Close(); <-done })
	return managedchat.Control{Socket: path, VerifyPeer: func(*net.UnixConn) error { return nil }}
}

func TestSystemPublishWire(t *testing.T) {
	for _, tc := range []struct {
		name string
		to   SystemTarget
		wire string
	}{
		{"all", SystemTarget{All: true}, `{"all":true}`},
		{"accounts", SystemTarget{Accounts: []string{"alice", "bob"}}, `{"accounts":["alice","bob"]}`},
		{"joined account", SystemTarget{JoinedAccount: "alice"}, `{"joined_account":"alice"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := make(chan string, 1)
			c := testControlSocket(t, func(conn *net.UnixConn) {
				line, _ := bufio.NewReader(conn).ReadString('\n')
				requests <- line
				_, _ = conn.Write([]byte(`{"ok":true,"result":{"time":"2026-12-11T15:00:00.123Z","records":[{"channel":"#space","msgid":"example-id"}]}}` + "\n"))
			})
			post := SystemPost{Kind: "test.status", Severity: "info", Text: "Fixture", Data: map[string]any{"exit": 0}, To: tc.to}
			receipt, err := SystemPublish(t.Context(), c, post)
			if err != nil || len(receipt.Records) != 1 || receipt.Records[0] != (SystemRecord{Channel: "#space", MsgID: "example-id"}) || receipt.Time.Nanosecond() != 123000000 {
				t.Fatalf("publish: %+v, %v", receipt, err)
			}
			want := `{"op":"system_publish","version":1,"source":"yoloctl","kind":"test.status","severity":"info","text":"Fixture","data":{"exit":0},"to":` + tc.wire + "}\n"
			if got := <-requests; got != want {
				t.Fatalf("wire = %q, want %q", got, want)
			}
		})
	}
	for _, target := range []SystemTarget{
		{},
		{All: true, Accounts: []string{"alice"}},
		{All: true, JoinedAccount: "alice"},
		{Accounts: []string{"alice"}, JoinedAccount: "bob"},
		{All: true, Accounts: []string{"alice"}, JoinedAccount: "bob"},
	} {
		if _, err := SystemPublish(t.Context(), managedchat.Control{}, SystemPost{To: target}); err == nil || !strings.Contains(err.Error(), "exactly one target form") {
			t.Fatalf("invalid target: %v", err)
		}
	}
}

func TestSystemPublishOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name, reply, refusal string
	}{
		{"rate", `{"ok":false,"code":"RATE_LIMITED","error":"private diagnostic"}` + "\n", "RATE_LIMITED"},
		{"old daemon", `{"ok":false,"code":"INVALID_REQUEST","error":"private diagnostic"}` + "\n", "INVALID_REQUEST"},
		{"target", `{"ok":false,"code":"INVALID_TARGET","error":"private diagnostic"}` + "\n", "INVALID_TARGET"},
		{"storage", `{"ok":false,"code":"STORE_FAILED","error":"private diagnostic"}` + "\n", "STORE_FAILED"},
		{"lost", "", ""},
		{"truncated", `{"ok":true`, ""},
		{"oversized", strings.Repeat("x", managedchat.ControlResponseLimit) + "\n", ""},
		{"invalid JSON", "[\n", ""},
		{"missing ok", `{"code":"RATE_LIMITED","error":"private diagnostic"}` + "\n", ""},
		{"invalid refusal", `{"ok":false,"code":"RATE_LIMITED","error":true}` + "\n", ""},
		{"unknown refusal", `{"ok":false,"code":"UNEXPECTED","error":"private diagnostic"}` + "\n", ""},
		{"empty code for all channels", `{"ok":false,"code":"NO_JOINED_CHANNELS","error":"private diagnostic"}` + "\n", ""},
		{"missing receipt", `{"ok":true}` + "\n", ""},
		{"missing record id", `{"ok":true,"result":{"time":"2026-12-11T15:00:00Z","records":[{"channel":"#space"}]}}` + "\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testControlSocket(t, func(conn *net.UnixConn) {
				_, _ = bufio.NewReader(conn).ReadString('\n')
				_, _ = conn.Write([]byte(tc.reply))
			})
			_, err := SystemPublish(t.Context(), c, SystemPost{To: SystemTarget{All: true}})
			var refusal *SystemPublishRefusal
			if tc.refusal == "" {
				if !errors.Is(err, ErrSystemPublishUncertain) || errors.As(err, &refusal) {
					t.Fatalf("wanted an uncertain result, got %v", err)
				}
			} else if !errors.As(err, &refusal) || refusal.Code != tc.refusal || strings.Contains(err.Error(), "private diagnostic") {
				t.Fatalf("wanted refusal %s, got %v", tc.refusal, err)
			}
		})
	}
}

func TestSystemPublishJoinedAccountEmptyResult(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		want        error
	}{
		{"confirmed empty", `{"ok":false,"code":"NO_JOINED_CHANNELS","error":"no joins"}`, ErrNoJoinedChannels},
		{"malformed refusal", `{"ok":false,"code":"NO_JOINED_CHANNELS"}`, ErrSystemPublishUncertain},
		{"empty success", `{"ok":true,"result":{"time":"2026-12-11T15:00:00Z","records":[]}}`, ErrSystemPublishUncertain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testControlSocket(t, func(conn *net.UnixConn) {
				_, _ = bufio.NewReader(conn).ReadString('\n')
				_, _ = conn.Write([]byte(tc.reply + "\n"))
			})
			receipt, err := SystemPublish(t.Context(), c, SystemPost{To: SystemTarget{JoinedAccount: "alice"}})
			if !errors.Is(err, tc.want) || !receipt.Time.IsZero() || len(receipt.Records) != 0 {
				t.Fatalf("publish: %+v, %v", receipt, err)
			}
		})
	}
}

func TestSystemPublishPeerProofAndCancellation(t *testing.T) {
	post := SystemPost{To: SystemTarget{All: true}}
	t.Run("peer mismatch does not write", func(t *testing.T) {
		bytesRead := make(chan int, 1)
		c := testControlSocket(t, func(conn *net.UnixConn) { n, _ := conn.Read(make([]byte, 1)); bytesRead <- n })
		unverified := errors.New("wrong peer")
		c.VerifyPeer = func(*net.UnixConn) error { return unverified }
		_, err := SystemPublish(t.Context(), c, post)
		if !errors.Is(err, unverified) || errors.Is(err, ErrSystemPublishUncertain) || <-bytesRead != 0 {
			t.Fatalf("unverified exchange: %v", err)
		}
	})
	t.Run("cancel while waiting for acknowledgment", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		c := testControlSocket(t, func(conn *net.UnixConn) {
			_, _ = bufio.NewReader(conn).ReadString('\n')
			cancel()
		})
		_, err := SystemPublish(ctx, c, post)
		if !errors.Is(err, context.Canceled) || !errors.Is(err, ErrSystemPublishUncertain) {
			t.Fatalf("publish canceled after sending: %v", err)
		}
	})
}
