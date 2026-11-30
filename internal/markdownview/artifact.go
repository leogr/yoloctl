package markdownview

import (
	"strings"

	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/layout"
)

const ArtifactPrefix = "yoloctl://artifact/"

// ArtifactLocator names a publication. It conveys no access or artifact metadata.
type ArtifactLocator struct {
	Room, Channel, Message, Artifact string
}

func (a ArtifactLocator) String() string {
	return ArtifactPrefix + a.Room + "/" + a.Channel + "/" + a.Message + "/" + a.Artifact
}

// ParseArtifactLocator accepts only the spelling emitted by Copy Markdown image.
func ParseArtifactLocator(raw string) (ArtifactLocator, bool) {
	path, ok := strings.CutPrefix(raw, ArtifactPrefix)
	if !ok {
		return ArtifactLocator{}, false
	}
	parts := strings.SplitN(path, "/", 5)
	if len(parts) != 4 || layout.ValidateIdentity(parts[0]) != nil || layout.ValidateIdentity(parts[1]) != nil ||
		!chatstream.ValidArtifactID(parts[2]) || !chatstream.ValidArtifactID(parts[3]) {
		return ArtifactLocator{}, false
	}
	return ArtifactLocator{Room: parts[0], Channel: parts[1], Message: parts[2], Artifact: parts[3]}, true
}
