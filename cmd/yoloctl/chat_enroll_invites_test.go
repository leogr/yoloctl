package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/spf13/cobra"
)

func TestReviewedChatEnrollmentCLISelectsInvitations(t *testing.T) {
	for _, tc := range []struct {
		name, flags, want                            string
		active, fails, incomplete, reused, innerLost bool
	}{
		{name: "default", want: "#space"},
		{name: "explicit only", flags: "--channel #trial", want: "#trial"},
		{name: "ordered multiple", flags: "--channel #trial --channel #space", want: "#trial,#space"},
		{name: "active repeat", active: true},
		{name: "incomplete proof does not connect", flags: "--connect", want: "#space", incomplete: true},
		{name: "lost invitation retains operation and both causes", flags: "--connect", want: "#space", innerLost: true},
		{name: "reused name keeps old member revoke", flags: "--channel #trial", active: true, fails: true, reused: true},
		{name: "active explicit refusal", flags: "--channel #trial", active: true, fails: true},
		{name: "explicit empty", flags: "--channel=", fails: true},
		{name: "duplicates", flags: "--channel trial --channel #Trial", fails: true},
		{name: "removed flag", flags: "--no-invite", fails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boxID, memberID, humanID := managedchat.NewID(), managedchat.NewID(), managedchat.NewID()
			room := &managedchat.Room{Schema: managedchat.LiveAccessRoomSchema, ID: managedchat.NewID(), DiskID: managedchat.NewID(),
				Human: managedchat.Member{ID: humanID, Name: "person"}, Server: managedchat.Box{Name: "chat", ID: managedchat.NewID()},
				Channel: "#space", Generation: 9, Prepared: true, RuntimeEnabled: true,
				Channels: []managedchat.Channel{
					{ID: managedchat.NewID(), Name: "#space", AIRCID: "865b5771-fc77-43f6-8ca6-146aec047692"},
					{ID: managedchat.NewID(), Name: "#trial", AIRCID: "9a96836b-d47f-41b6-9d35-384be18ba450"},
				}}
			catalog := chatDesiredCatalog{LiveAccess: true, RuntimeUnobserved: true, RoomID: room.ID, DiskID: room.DiskID,
				DefaultChannel: "#space", Generation: room.Generation, Channels: room.Channels}
			if tc.active {
				catalog.Identities = []managedchat.BootstrapIdentity{{ID: memberID, BoxID: boxID, Name: "worker", Role: "member"}}
			}
			if tc.reused {
				catalog.Identities[0].BoxID = managedchat.NewID()
			}
			eligible := true
			var sent []string
			writes, observations := 0, 0
			var operation string
			old := controllerTargetForCommand
			t.Cleanup(func() { controllerTargetForCommand = old })
			controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
				return controllerTarget{Space: "work", Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
					out := json.NewEncoder(streams.Out)
					switch req.Method {
					case "chat.channel.catalog":
						return out.Encode(catalog)
					case "box.inventory":
						return out.Encode([]controllerBoxView{{Config: &agentbox.Config{Name: "worker", ID: boxID, Space: "work"}, ChatDeclared: &eligible}})
					case "chat.channel.list":
						observations++
						return out.Encode(chatChannelSnapshot{RoomID: room.ID, DiskID: room.DiskID, Generation: room.Generation,
							LiveAccess: true, Channels: room.Channels, Identities: []managedchat.BootstrapIdentity{
								{ID: memberID, BoxID: boxID, Name: "worker", Role: "member"},
							}, ChannelAccess: map[string]compactChatChannelAccess{room.Channels[0].ID: {Unavailable: "offline fixture"}}})
					case "chat.enroll":
						writes++
						operation = req.ID
						payload, err := decodeChatEnrollment(req.Payload)
						if err != nil || payload.Review.BoxID != boxID || payload.Review.RoomID != room.ID {
							t.Fatalf("enrollment did not carry immutable review: %+v, %v", payload, err)
						}
						if tc.active && payload.Review.MemberID != memberID || !tc.active && payload.Review.MemberID != "" {
							t.Fatalf("membership review: %+v", payload.Review)
						}
						var invited *chatEnrollmentInvitations
						if !tc.active {
							ids := payload.Channels
							if ids == nil {
								ids = []string{room.Channels[0].ID}
							}
							granted, pending, sessions, noKicks, mode := true, true, uint64(1), uint64(0), managedchat.ChannelClosed
							account, _ := managedchat.AuthAccount(memberID)
							invited = &chatEnrollmentInvitations{Proof: &channelGroupProof{Generation: room.Generation,
								Digest: strings.Repeat("a", 64), Incarnation: "invitation-fixture"}}
							if tc.incomplete {
								invited.Proof = &channelGroupProof{Generation: room.Generation + 1}
							}
							for _, id := range ids {
								channel, err := room.ActiveChannel(id)
								if err != nil {
									t.Fatal(err)
								}
								sent = append(sent, channel.Name)
								destination := enrollmentInvitationTarget{channel.ID, channel.AIRCID, channel.Name}
								row := enrollmentInvitationDecision{
									enrollmentInvitationTarget: destination,
									channelInvitationOutcome: channelInvitationOutcome{ChannelMember: managedchat.ChannelMember{MemberID: memberID, BoxID: boxID},
										State: "applied", Box: "worker", Account: account, Decision: &channelInvitationDecision{
											Granted: &granted, Readable: &granted, Pending: &pending, Joined: &sessions, Kicked: &noKicks, Mode: mode,
										}},
								}
								if tc.innerLost {
									row.State, row.Cause, row.ObservationError = "unresolved", "fixture write lost", "fixture observation failed"
									row.Decision = nil
									invited.Failed = &row
									break
								}
								invited.Completed = append(invited.Completed, row)
							}
						}
						room.Members = []managedchat.Member{{ID: memberID, Name: "worker", BoxID: boxID}}
						err = out.Encode(chatEnrollmentReply{Status: managedchat.Status{Room: room, RuntimeApplied: true},
							Target:      chatConnectTarget{Space: "work", DiskID: room.DiskID, RoomID: room.ID, MemberID: memberID, BoxID: boxID, Box: "worker", State: boxstate.RuntimeMissing},
							Invitations: invited})
						if err == nil && tc.innerLost {
							return &controller.ExitError{Status: 1, Message: "fixture invitation was not confirmed"}
						}
						return err
					default:
						t.Fatalf("unexpected controller call %s", req.Method)
					}
					return errors.New("unexpected request")
				}}, nil
			}
			cmd := newChatCmd()
			cmd.SilenceUsage = true
			cmd.SetArgs(append([]string{"enroll", "worker", "--json"}, strings.Fields(tc.flags)...))
			var out, notice bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&notice)
			err := cmd.ExecuteContext(t.Context())
			if tc.fails {
				if err == nil || writes != 0 {
					t.Fatalf("bad selection reached enrollment: %v, %d", err, writes)
				}
				if tc.reused && !strings.Contains(err.Error(), "chat revoke "+memberID) {
					t.Fatalf("wrong remedy: %v", err)
				}
				if want := "worker is already enrolled. To invite it, run yoloctl chat channel add --space work worker '#trial'"; tc.active && !tc.reused && err.Error() != want {
					t.Fatalf("wrong remedy: %v, want %s", err, want)
				}
				return
			}
			if tc.innerLost {
				var result chatEnrollConnectResult
				if decodeErr := json.Unmarshal(out.Bytes(), &result); decodeErr != nil {
					t.Fatalf("read partial invitation: %v, %s", decodeErr, &out)
				}
				group := result.Invitations
				if err == nil || observations != 0 || writes != 1 || group == nil || group.OperationID != operation ||
					group.Failed == nil || group.Failed.Cause != "fixture write lost" || group.Failed.ObservationError != "fixture observation failed" {
					t.Fatalf("lost invitation lost its evidence: %+v, %v, observations=%d", group, err, observations)
				}
				var plain bytes.Buffer
				if err := printEnrollmentInvitations(&plain, "worker", memberID, group, true); err != nil ||
					!strings.Contains(plain.String(), operation) || !strings.Contains(plain.String(), "fixture write lost") ||
					!strings.Contains(plain.String(), "fixture observation failed") {
					t.Fatalf("plain outcome lost evidence: %s (%v)", &plain, err)
				}
				return
			}
			if tc.incomplete {
				if err == nil || !strings.Contains(err.Error(), "enrollment operation ") || !strings.Contains(err.Error(), "offline fixture") ||
					writes != 1 || observations != 1 {
					t.Fatalf("incomplete reply continued: %v writes=%d observations=%d", err, writes, observations)
				}
				return
			}
			if err != nil || writes != 1 || strings.Join(sent, ",") != tc.want {
				t.Fatalf("wrong enrollment: writes=%d sent=%v err=%v\n%s", writes, sent, err, &notice)
			}
			if (strings.Contains(out.String(), "\"invitations\"")) != !tc.active {
				t.Fatalf("wrong observed invitation result: %s", &out)
			}
		})
	}
}

// The worker's refusal names the space too: the command it advises runs as
// printed.
func TestAlreadyEnrolledNamesTheSpaceForEachChannel(t *testing.T) {
	room := &managedchat.Room{Schema: managedchat.LiveAccessRoomSchema, Channels: []managedchat.Channel{
		{ID: managedchat.NewID(), Name: "#space", AIRCID: "865b5771-fc77-43f6-8ca6-146aec047692"},
		{ID: managedchat.NewID(), Name: "#trial", AIRCID: "9a96836b-d47f-41b6-9d35-384be18ba450"},
	}}
	err := alreadyEnrolledInvitations(room, "work", "worker", []string{room.Channels[0].ID, room.Channels[1].ID})
	want := "worker is already enrolled. To invite it, run yoloctl chat channel add --space work worker '#space'\n" +
		"worker is already enrolled. To invite it, run yoloctl chat channel add --space work worker '#trial'"
	if err == nil || err.Error() != want {
		t.Fatalf("%v, want %s", err, want)
	}
}

func TestEnrollmentDestinationWireRejectsOmittedReviewAndExplicitEmptySelections(t *testing.T) {
	roomID, diskID, boxID, channelID := managedchat.NewID(), managedchat.NewID(), managedchat.NewID(), managedchat.NewID()
	review := chatEnrollmentReview{DiskID: diskID, RoomID: roomID, BoxID: boxID}
	base := chatEnrollmentRequest{chatRuntimeRequest: chatRuntimeRequest{Box: "worker", Generation: 4}, Review: &review}
	for _, key := range []string{"channels", "Channels", "CHANNELS"} {
		for _, values := range []string{"null", "[]", "[\"" + channelID + "\",\"" + channelID + "\"]"} {
			raw, err := json.Marshal(base)
			if err != nil {
				t.Fatal(err)
			}
			malformed := strings.TrimSuffix(string(raw), "}") + ",\"" + key + "\":" + values + "}"
			if _, err := decodeChatEnrollment([]byte(malformed)); err == nil {
				t.Fatalf("accepted %s as omitted: %s", values, malformed)
			}
		}
	}
	base.Channels = []string{channelID}
	raw, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeChatEnrollment(raw)
	if err != nil || !slices.Equal(got.Channels, base.Channels) {
		t.Fatalf("lost valid destination: %+v, %v", got, err)
	}
}
