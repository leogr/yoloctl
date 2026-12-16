package managedchat

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
)

const s5ChannelID = "11111111-1111-4111-8111-111111111111"
const s5Incarnation = "22222222-2222-4222-8222-222222222222"

func s5Applied() Applied {
	applied, _ := appliedFixture()
	applied.Schema = InviteAccessSchema
	applied.Features.Features = []string{"unix-listeners", "control-reload", "server-presence", "invite-access", "control-invite-access"}
	applied.Generation = 1
	applied.Incarnation = s5Incarnation
	applied.ConfigSHA256 = strings.Repeat("ab", 32)
	return applied
}

func loadS5Fixtures(t *testing.T, name, digest string) map[string]json.RawMessage {
	t.Helper()
	data, err := os.ReadFile("testdata/s5-channel-" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != digest {
		t.Fatal("AIRC socket fixtures differ from the frozen review")
	}
	var fixtures map[string]json.RawMessage
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	return fixtures
}

func s5Socket(t *testing.T, want string, reply json.RawMessage) Control {
	t.Helper()
	var compact bytes.Buffer
	if err := json.Compact(&compact, reply); err != nil {
		t.Fatal(err)
	}
	compact.WriteByte('\n')
	return testControlSocket(t, func(conn *net.UnixConn) {
		line, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil || line != want+"\n" {
			t.Errorf("private request = %q, %v; want %s", line, err, want)
		}
		_, _ = conn.Write(compact.Bytes())
	})
}

func TestChannelStatusMatchesFrozenAIRCControlFixtures(t *testing.T) {
	fixtures := loadS5Fixtures(t, "status", "9e7cc1132c1f1a5f813f909cfac5fa34b542b90552a38fe7f95da466b2dcb2ab")
	for name, wire := range fixtures {
		t.Run(name, func(t *testing.T) {
			applied := s5Applied()
			if name == "absent" {
				applied.Generation = 2
			}
			control := s5Socket(t, `{"op":"channel_status","channel":"#space"}`, wire)
			got, err := control.ChannelStatus(t.Context(), "#space", applied)
			if name == "too_large" {
				var refusal *ControlRefusal
				if !errors.As(err, &refusal) || refusal.Code != "REPLY_TOO_LARGE" || !strings.Contains(refusal.Message, "MODE #space +I") {
					t.Fatalf("oversized reply = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			switch name {
			case "open":
				if got.ID != s5ChannelID || *got.Mode != ChannelOpen || len(got.Grants) != 1 || got.Joined[2].Account != "dave" {
					t.Fatalf("open reply lost grant or unlisted presence: %+v", got)
				}
			case "closed":
				if got.ID != s5ChannelID || *got.Mode != ChannelClosed || len(got.Grants) != 4 || !*got.Grants[3].Pending || got.Joined[1].Sessions != 2 {
					t.Fatalf("closed reply lost pending or session counts: %+v", got)
				}
			case "absent":
				if got.State != "absent" || got.ID != "" || got.Mode != nil || len(got.Grants) != 0 || len(got.Joined) != 0 {
					t.Fatalf("absent reply = %+v", got)
				}
			default:
				t.Fatalf("unexpected frozen status fixture %q", name)
			}
		})
	}
}

func s5Selection(applied Applied) ChannelStatus {
	return ChannelStatus{Channel: "#space", ID: s5ChannelID, State: "active",
		Generation: applied.Generation, Digest: applied.ConfigSHA256, Incarnation: applied.Incarnation}
}

func TestChannelAccessMatchesFrozenAIRCControlFixtures(t *testing.T) {
	fixtures := loadS5Fixtures(t, "access", "c227d3c906bb5aee9c2022edf7fd0a2cd93263a8874cf470a87ac124059ef746")
	applied := s5Applied()
	for _, tc := range []struct {
		name    string
		action  ChannelAccessAction
		account string
		refusal string
	}{
		{name: "invite_joined", action: ChannelInvite, account: "bob"},
		{name: "invite_joined_pending", action: ChannelInvite, account: "bob"},
		{name: "invite_offline", action: ChannelInvite, account: "eve"},
		{name: "remove", action: ChannelRemove, account: "bob"},
		{name: "close", action: ChannelCloseKeepJoined},
		{name: "open", action: ChannelOpenAccess},
		{name: "open_remove", action: ChannelRemove, account: "bob", refusal: "CHANNEL_OPEN"},
		{name: "protected_founder", action: ChannelRemove, account: "alice", refusal: "PROTECTED_FOUNDER"},
		{name: "replaced", action: ChannelInvite, account: "eve", refusal: "CHANNEL_REPLACED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := `{"op":"channel_access","channel":"#space","id":"` + s5ChannelID + `","action":"` + string(tc.action) + `"`
			if tc.account != "" {
				want += `,"account":"` + tc.account + `"`
			}
			control := s5Socket(t, want+"}", fixtures[tc.name])
			got, err := control.ChannelAccess(t.Context(), s5Selection(applied), tc.action, tc.account, applied)
			if tc.refusal != "" {
				var refusal *ControlRefusal
				if !errors.As(err, &refusal) || refusal.Code != tc.refusal {
					t.Fatalf("wanted %s, got %v", tc.refusal, err)
				}
				return
			}
			if err != nil || got.Action != tc.action || got.Account != tc.account {
				t.Fatalf("decision = %+v, %v", got, err)
			}
			if tc.name == "invite_joined_pending" && (!*got.Pending || *got.JoinedSessions != 1 || *got.KickedSessions != 0) {
				t.Fatalf("joined invite lost its pending offer: %+v", got)
			}
			if tc.name == "close" && strings.Join(got.NewlyRetained, ",") != "bob,carol" {
				t.Fatalf("close did not report the accounts retained in its actor turn: %+v", got)
			}
		})
	}
}

func TestChannelAccessRejectsMismatchedProofAndAccount(t *testing.T) {
	fixtures := loadS5Fixtures(t, "access", "c227d3c906bb5aee9c2022edf7fd0a2cd93263a8874cf470a87ac124059ef746")
	base := fixtures["invite_joined"]
	applied := s5Applied()
	for _, tc := range []struct{ field, old, updated string }{
		{"generation", `"applied_generation": 1`, `"applied_generation": 2`},
		{"digest", applied.ConfigSHA256, strings.Repeat("cd", 32)},
		{"incarnation", applied.Incarnation, "33333333-3333-4333-8333-333333333333"},
		{"channel", "#space", "#other"},
		{"UUID", s5ChannelID, "44444444-4444-4444-8444-444444444444"},
		{"account", `"bob"`, `"eve"`},
		{"pending proof", `"pending": false`, `"pending": null`},
	} {
		t.Run(tc.field, func(t *testing.T) {
			raw := bytes.Replace(base, []byte(tc.old), []byte(tc.updated), 1)
			want := `{"op":"channel_access","channel":"#space","id":"` + s5ChannelID + `","action":"invite","account":"bob"}`
			control := s5Socket(t, want, raw)
			if _, err := control.ChannelAccess(t.Context(), s5Selection(applied), ChannelInvite, "bob", applied); err == nil {
				t.Fatal("a mismatched committed reply was accepted")
			}
		})
	}
}
