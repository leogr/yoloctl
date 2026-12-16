package vmwire

import (
	"encoding/hex"
	"errors"
	"path"
	"strconv"
	"strings"

	"github.com/leogr/yoloctl/internal/layout"
)

const (
	GuestChatClientControl   = "/run/yoloctl-vm/chat-client.sock"
	ChatClientAction         = "chat-client"
	ChatClientFeatures       = "features"
	ChatClientStream         = "stream"
	ChatClientUpload         = "upload"
	ChatClientDownload       = "download"
	ChatClientExportDownload = "export-download"
	ChatArtifactDefaultLimit = 4 << 20
	ChatArtifactLimit        = 8 << 20

	// ChatClientCapabilityAction asks the guest init whether its stream
	// accepts SystemMessages. An older init refuses the action before any
	// effect, so its controller never sends the field there.
	ChatClientCapabilityAction    = "chat-client-capability"
	ChatClientCapability          = "yoloctl-chat-client/system-messages"
	ChatExportCapabilityAction    = "chat-export-capability"
	ChatExportCapability          = "yoloctl-chat-client/export-download"
	ChatArtifact8CapabilityAction = "chat-artifact-8mib-capability"
	ChatArtifact8Capability       = "yoloctl-chat-client/artifact-8mib"

	// ChatClientFailureExit is the guest's exit status when the confined
	// AIRC client itself exited with status 1, its handled upload failure.
	// Every other outcome keeps the guest's own statuses, so a failure
	// report on stdout is read only when the client wrote it.
	ChatClientFailureExit = 101
)

// ChatClientExit is a confined client's own nonzero exit status, carried
// through the guest. The controller reads a failure report only with it.
type ChatClientExit struct{ Status int }

// ExitStatus is the status, as an SSH exit error reports it.
func (e ChatClientExit) ExitStatus() int { return e.Status }

func (e ChatClientExit) Error() string {
	return "confined chat client exited with status " + strconv.Itoa(e.Status)
}

// ChatUploadLimit interprets an omitted upload limit from a saved room or an
// older chat header. The reader ceiling is independent of the selected cap.
func ChatUploadLimit(maxBytes int) int {
	if maxBytes == ChatArtifactLimit {
		return maxBytes
	}
	return ChatArtifactDefaultLimit
}

// ChatClientRequest is data for a fixed AIRC operation. The controller cannot
// select an executable, file path, credential or arbitrary arguments.
type ChatClientRequest struct {
	DiskID    string `json:"disk_id"`
	RoomID    string `json:"room_id"`
	LaunchID  string `json:"launch_id"`
	Operation string `json:"operation"`
	Nick      string `json:"nick,omitempty"`
	TakeOver  bool   `json:"take_over,omitempty"`
	// SystemMessages opts the stream in to typed SYSTEM records. Only a
	// controller that reads them sets it, and only for a guest whose init
	// answers ChatClientCapability; omitted when false, as older guests
	// accept no other field.
	SystemMessages bool   `json:"system_messages,omitempty"`
	Channel        string `json:"channel,omitempty"`
	Name           string `json:"name,omitempty"`
	Stage          bool   `json:"stage,omitempty"`
	Artifact       string `json:"artifact,omitempty"`
	Bytes          *int64 `json:"bytes,omitempty"`
	SHA256         string `json:"sha256,omitempty"`
}

func lowerHex(s string, size int) bool {
	_, err := hex.DecodeString(s)
	return len(s) == size && err == nil && s == strings.ToLower(s)
}

func (r ChatClientRequest) Validate() error {
	if layout.ValidateIdentity(r.DiskID) != nil || layout.ValidateIdentity(r.RoomID) != nil || layout.ValidateIdentity(r.LaunchID) != nil {
		return errors.New("chat client requires exact disk, room and service launch identities")
	}
	want := ChatClientRequest{DiskID: r.DiskID, RoomID: r.RoomID, LaunchID: r.LaunchID, Operation: r.Operation}
	switch r.Operation {
	case ChatClientFeatures:
	case ChatClientStream:
		if r.Nick == "" || len(r.Nick) > 24 {
			return errors.New("invalid chat client nickname")
		}
		for i, c := range r.Nick {
			letter := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
			suffix := i > 0 && (c >= '0' && c <= '9' || c == '-')
			if !letter && c != '_' && !suffix {
				return errors.New("invalid chat client nickname")
			}
		}
		want.Nick, want.TakeOver, want.SystemMessages = r.Nick, r.TakeOver, r.SystemMessages
	case ChatClientUpload:
		// An upload is a stage with the input's expected size and digest,
		// which the client checks before it sends the file.
		if len(r.Channel) < 2 || len(r.Channel) > 64 || r.Channel[0] != '#' || !safeChatArgument(r.Channel) ||
			r.Name == "" || len(r.Name) > 128 || path.Base(r.Name) != r.Name || r.Name == "." || r.Name == ".." || !safeChatArgument(r.Name) ||
			!r.Stage || r.Bytes == nil || *r.Bytes < 1 || *r.Bytes > ChatArtifactLimit || !lowerHex(r.SHA256, 64) {
			return errors.New("invalid chat artifact upload")
		}
		want.Channel, want.Name, want.Stage, want.Bytes, want.SHA256 = r.Channel, r.Name, r.Stage, r.Bytes, r.SHA256
	case ChatClientDownload, ChatClientExportDownload:
		if len(r.Artifact) != 36 || r.Artifact[8] != '-' || r.Artifact[13] != '-' || r.Artifact[18] != '-' || r.Artifact[23] != '-' ||
			!lowerHex(strings.ReplaceAll(r.Artifact, "-", ""), 32) || r.Bytes == nil || *r.Bytes < 0 || *r.Bytes > ChatArtifactLimit || (*r.Bytes == 0 && r.Operation != ChatClientExportDownload) || !lowerHex(r.SHA256, 64) {
			return errors.New("invalid chat artifact download")
		}
		want.Artifact, want.Bytes, want.SHA256 = r.Artifact, r.Bytes, r.SHA256
	default:
		return errors.New("unknown chat client operation")
	}
	if want != r {
		return errors.New("unexpected fields for chat client operation")
	}
	return nil
}

func safeChatArgument(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' || r == '\\' })
}
