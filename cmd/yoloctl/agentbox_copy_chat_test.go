package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
)

// P6: only an active enrollment of the source declaration produces the copy
// notice; it names the source's extra channels and grants nothing.
func TestCopyChatNoticeOnlyForAnEnrolledSource(t *testing.T) {
	src := &agentbox.Config{Name: "coder", ID: agentbox.NewIdentity(), Space: "work"}
	member := managedchat.Member{ID: managedchat.NewID(), Name: "coder", BoxID: src.ID}
	other := managedchat.Member{ID: managedchat.NewID(), Name: "peer", BoxID: agentbox.NewIdentity()}
	r := &managedchat.Room{Channel: managedchat.DefaultChannel, Members: []managedchat.Member{member, other}, Channels: []managedchat.Channel{
		{Name: managedchat.DefaultChannel, Members: []string{member.ID, other.ID}},
		{Name: "#build", Members: []string{member.ID}},
		{Name: "#ops", Members: []string{other.ID}},
	}}
	chat := chatEnrollmentOf(r, src)
	if chat == nil || len(chat.Channels) != 1 || chat.Channels[0] != "#build" {
		t.Fatalf("source enrollment = %+v", chat)
	}
	notice := copyChatNotice("coder", "work", "coder-copy", "dev", chat)
	for _, want := range []string{
		"box coder is enrolled in the chat room of space work",
		"were not copied",
		"beyond the default channel it can use #build",
		"yoloctl chat enroll coder-copy --space dev",
		"If it should use a channel, grant it after enrollment: yoloctl chat channel add coder-copy build --space dev",
	} {
		if !strings.Contains(notice, want) {
			t.Fatalf("notice lacks %q: %s", want, notice)
		}
	}
	if general := copyChatNotice("coder", "work", "coder-copy", "dev", &copySourceChat{}); strings.Contains(general, "beyond") ||
		!strings.Contains(general, "yoloctl chat channel add coder-copy CHANNEL --space dev") {
		t.Fatalf("general notice = %s", general)
	}
	// A reused name with another declaration, a revoked member, no room and
	// an absent lookup produce no notice.
	reused := *src
	reused.ID = agentbox.NewIdentity()
	if chatEnrollmentOf(r, &reused) != nil || chatEnrollmentOf(nil, src) != nil || copyChatNotice("coder", "work", "c", "dev", nil) != "" {
		t.Fatal("a non-enrolled source produced a notice")
	}
	r.Members[0].Revoked = true
	if chatEnrollmentOf(r, src) != nil {
		t.Fatal("a revoked enrollment produced a notice")
	}
	// A cross-space copy uses only what the source controller sent.
	ctx := context.WithValue(t.Context(), copySourceKey{}, src)
	if copySourceChatFor(ctx, "work", src) != nil {
		t.Fatal("a cross-space copy without a sent enrollment produced one")
	}
	ctx = context.WithValue(ctx, copySourceChatKey{}, chat)
	if copySourceChatFor(ctx, "work", src) != chat {
		t.Fatal("a cross-space copy lost the sent enrollment")
	}
}

// P6: the cross-space envelope keeps the declaration size a copy accepted
// before it: a raw manifest above 768 KiB, base64-encoded, still decodes.
func TestCopySourceEnvelopeKeepsTheRawManifestSize(t *testing.T) {
	var manifest strings.Builder
	fmt.Fprintf(&manifest, "schema_version: %d\nname: coder\nspace: work\nenv:\n", agentbox.SchemaVersion)
	for i := range 8 {
		fmt.Fprintf(&manifest, "  BIG_%d: %s\n", i, strings.Repeat("x", 100<<10))
	}
	raw := []byte(manifest.String())
	if len(raw) <= 768<<10 {
		t.Fatalf("manifest is only %d bytes", len(raw))
	}
	chat := &copySourceChat{Channels: []string{"#build"}}
	payload, err := json.Marshal(copySourceDocument{Manifest: raw, Chat: chat})
	if err != nil {
		t.Fatal(err)
	}
	if len(payload) <= controller.MaxDocument {
		t.Fatalf("envelope is only %d bytes; the control needs more than the document limit", len(payload))
	}
	source, got, err := decodeCopySource(payload)
	if err != nil {
		t.Fatalf("a %d-byte manifest in a %d-byte envelope was refused: %v", len(raw), len(payload), err)
	}
	if source.Name != "coder" || len(source.Env) != 8 || got == nil || got.Channels[0] != "#build" {
		t.Fatalf("decoded %q with %d env values and chat %+v", source.Name, len(source.Env), got)
	}
	if _, _, err := decodeCopySource([]byte(`{"manifest":"","chat":{},"extra":1}`)); err == nil {
		t.Fatal("an unknown envelope field was accepted")
	}
}
