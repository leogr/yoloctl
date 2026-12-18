package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/controller"
)

func TestCopyChatNoticeReportsDestinationMode(t *testing.T) {
	if notice := copyChatNotice("coder-copy", true); notice != "box coder-copy was enrolled as a new member and invited to #space; channel access of the source was not copied" {
		t.Fatal(notice)
	}
	if notice := copyChatNotice("coder-copy", false); notice != "box coder-copy has no chat membership" {
		t.Fatal(notice)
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
	payload, err := json.Marshal(copySourceDocument{Manifest: raw})
	if err != nil {
		t.Fatal(err)
	}
	if len(payload) <= controller.MaxDocument {
		t.Fatalf("envelope is only %d bytes; the control needs more than the document limit", len(payload))
	}
	source, err := decodeCopySource(payload)
	if err != nil {
		t.Fatalf("a %d-byte manifest in a %d-byte envelope was refused: %v", len(raw), len(payload), err)
	}
	if source.Name != "coder" || len(source.Env) != 8 {
		t.Fatalf("decoded %q with %d env values", source.Name, len(source.Env))
	}
	if _, err := decodeCopySource([]byte(`{"manifest":"","chat":{},"extra":1}`)); err == nil {
		t.Fatal("an unknown envelope field was accepted")
	}
}
