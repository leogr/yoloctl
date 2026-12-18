package main

import (
	"bytes"
	"fmt"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/controller"
)

// copySourceDocument transports the source declaration for a cross-space copy.
// The destination resolves its own membership from its final settings.
type copySourceDocument struct {
	Manifest []byte `json:"manifest"`
}

// The request frame bounds this envelope, preserving the declaration size
// accepted by copy before the manifest is base64-encoded.
func decodeCopySource(payload []byte) (*agentbox.Config, error) {
	var doc copySourceDocument
	if err := decodeBoundedJSON(bytes.NewReader(payload), &doc, controller.MaxFrame); err != nil {
		return nil, err
	}
	return agentbox.ParseManifest(doc.Manifest)
}

// copyChatNotice reports the resolved destination after successful creation.
func copyChatNotice(name string, team bool) string {
	if team {
		return fmt.Sprintf("box %s was enrolled as a new member and invited to #space; channel access of the source was not copied", name)
	}
	return fmt.Sprintf("box %s has no chat membership", name)
}
