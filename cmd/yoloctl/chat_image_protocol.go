package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/hostintegration"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmwire"
)

const chatImageLimit = vmwire.ChatArtifactLimit
const chatImageReplyLimit = 8192

// chatImageRequest carries no filenames, URLs, credentials or image bytes.
// PublicationToken is caller-random correlation, not an idempotency key.
type chatImageRequest struct {
	RoomID           string `json:"room_id"`
	DiskID           string `json:"disk_id"`
	HumanID          string `json:"human_id"`
	ChannelID        string `json:"channel_id"`
	AIRCID           string `json:"airc_id,omitempty"`
	Channel          string `json:"channel"`
	PublicationToken string `json:"publication_token"`
	Bytes            int64  `json:"bytes"`
	SHA256           string `json:"sha256"`
}

// chatImageResult is live-only. Controller receipts retain status, never this
// stdout payload. A confirmed stage has ID, digest, size and Staged. A typed
// failure has Kind instead: AIRC's own report of this upload, or
// chatImageNeedsUpgrade, yoloctl's refusal before any effect. Neither
// carries client text; the view words each one itself.
type chatImageResult struct {
	RequestID        string `json:"request_id"`
	PublicationToken string `json:"publication_token"`
	ID               string `json:"id,omitempty"`
	SHA256           string `json:"sha256,omitempty"`
	Bytes            int64  `json:"bytes,omitempty"`
	Staged           bool   `json:"staged,omitempty"`
	chatImageFailure
	// Backend and Server pick the action after no_answer: the room's
	// backend, and the server box on the legacy box backend.
	Backend string `json:"backend,omitempty"`
	Server  string `json:"server,omitempty"`
}

// chatImageFailure is AIRC's typed upload failure (`--report-failure`).
// UploadID is never the controller request ID or the publication token.
type chatImageFailure struct {
	Kind     string `json:"kind,omitempty"`
	Phase    string `json:"phase,omitempty"`
	UploadID string `json:"upload_id,omitempty"`
	Status   int    `json:"status,omitempty"`
	Code     string `json:"code,omitempty"`
	MsgID    string `json:"msgid,omitempty"`
}

// chatImageNeedsUpgrade is yoloctl's refusal at upload admission: the
// running client and server pair lacks upload IDs. Nothing was sent.
const chatImageNeedsUpgrade = "needs_upgrade"

const (
	chatImageBackendService = "service"
	chatImageBackendBox     = "box"
)

// chatImageReportLimit bounds AIRC's failure report, LF included.
const chatImageReportLimit = 1024

// chatImageFailurePhases lists the phases AIRC reports for each kind.
var chatImageFailurePhases = map[string][]string{
	"not_sent":        {"input", "begin"},
	"refused":         {"begin", "put"},
	"not_stored":      {"resolve"},
	"consumed":        {"resolve"},
	"resolve_refused": {"resolve"},
	"no_answer":       {"begin", "resolve"},
	"invalid_receipt": {"put", "resolve"},
	"unconfirmed":     {"put", "resolve"},
}

// decodeChatImageFailure accepts AIRC's report only as one complete JSON
// object and LF of at most 1,024 bytes with exactly its six keys, whose kind,
// phase, upload ID, status and code agree. Anything else is unverified.
func decodeChatImageFailure(raw []byte) (chatImageFailure, error) {
	var f chatImageFailure
	invalid := errors.New("unverified upload failure report")
	if len(raw) == 0 || len(raw) > chatImageReportLimit || raw[len(raw)-1] != '\n' || bytes.Count(raw, []byte("\n")) != 1 {
		return f, invalid
	}
	var wire struct {
		Kind     *string `json:"kind"`
		Phase    *string `json:"phase"`
		UploadID *string `json:"upload_id"`
		Status   *int    `json:"status"`
		Code     *string `json:"code"`
		MsgID    *string `json:"msgid"`
	}
	var keys map[string]json.RawMessage
	if json.Unmarshal(raw, &keys) != nil || len(keys) != 6 || decodeBoundedJSON(bytes.NewReader(raw), &wire, chatImageReportLimit) != nil {
		return f, invalid
	}
	for _, key := range []string{"kind", "phase", "upload_id", "status", "code", "msgid"} {
		if _, ok := keys[key]; !ok {
			return f, invalid
		}
	}
	if wire.Kind == nil || wire.Phase == nil || !slices.Contains(chatImageFailurePhases[*wire.Kind], *wire.Phase) {
		return f, invalid
	}
	f.Kind, f.Phase = *wire.Kind, *wire.Phase
	if wire.UploadID != nil {
		f.UploadID = *wire.UploadID
	}
	if wire.Status != nil {
		if *wire.Status < 100 || *wire.Status > 599 {
			return f, invalid
		}
		f.Status = *wire.Status
	}
	if wire.Code != nil {
		f.Code = *wire.Code
	}
	if wire.MsgID != nil {
		f.MsgID = *wire.MsgID
	}
	if err := f.validate(); err != nil {
		return chatImageFailure{}, invalid
	}
	return f, nil
}

// validate checks the fields together, as both the controller and the host
// read them. The upload ID exists once the server reserved the upload, so
// from PUT on; before it nothing names one.
func (f chatImageFailure) validate() error {
	invalid := errors.New("inconsistent upload failure")
	if !slices.Contains(chatImageFailurePhases[f.Kind], f.Phase) {
		return invalid
	}
	switch f.Phase {
	case "input", "begin":
		if f.UploadID != "" {
			return invalid
		}
	default:
		if !validUploadID(f.UploadID) {
			return invalid
		}
	}
	if f.Code != "" && !validRefusalCode(f.Code) {
		return invalid
	}
	if f.Code == "channel-replaced" && (f.Kind != "resolve_refused" || f.Status != 404) {
		return invalid
	}
	if (f.MsgID != "") != (f.Kind == "consumed") || f.MsgID != "" && !chatstream.ValidArtifactID(f.MsgID) {
		return invalid
	}
	switch f.Kind {
	case "refused", "resolve_refused":
		if f.Status < 400 || f.Code == "" {
			return invalid
		}
	case "not_stored":
		if f.Status != 200 || f.Code != "not-stored" {
			return invalid
		}
	case "consumed":
		if f.Status != 200 || f.Code != "" {
			return invalid
		}
	case "no_answer":
		if f.Status != 0 || f.Code != "" {
			return invalid
		}
	case "not_sent":
		// AIRC never codes it: a coded refusal is kind refused. Only an
		// invalid reservation reply at begin carries its HTTP status.
		if f.Code != "" || f.Phase != "begin" && f.Status != 0 {
			return invalid
		}
	}
	return nil
}

// validUploadID is AIRC's printable upload ID: two canonical lowercase UUIDs
// joined by one dot.
func validUploadID(id string) bool {
	client, server, ok := strings.Cut(id, ".")
	return ok && canonicalUUID(client) && canonicalUUID(server)
}

func canonicalUUID(s string) bool {
	return chatstream.ValidArtifactID(s) && s == strings.ToLower(s)
}

// validRefusalCode is a fixed AIRC refusal code, never response text.
func validRefusalCode(code string) bool {
	if code == "" || len(code) > 64 {
		return false
	}
	for _, c := range code {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

func (r chatImageRequest) validate() error {
	for _, id := range []string{r.RoomID, r.DiskID, r.HumanID, r.ChannelID, r.PublicationToken} {
		if layout.ValidateIdentity(id) != nil {
			return errors.New("invalid image publication identity")
		}
	}
	if r.AIRCID != "" && managedchat.ValidateAIRCChannelID(r.AIRCID) != nil {
		return errors.New("invalid image publication channel lifecycle")
	}
	if err := managedchat.ValidateChannelName(r.Channel); err != nil {
		return err
	}
	if r.Bytes < 1 || r.Bytes > chatImageLimit || !chatstream.ValidArtifactHash(r.SHA256) {
		return errors.New("image publication needs a SHA256 and a nonempty PNG of at most 8 MiB")
	}
	return nil
}

func decodeChatImageRequest(req controller.Request) (chatImageRequest, error) {
	var input chatImageRequest
	if req.Method != "chat.artifact.upload" || len(req.Args) != 0 || len(req.Flags) != 0 || req.Terminal || req.View || req.Session != nil || req.Cwd != "" || req.Term != "" || req.Rows != 0 || req.Cols != 0 || len(req.Payload) > 2048 {
		return input, errors.New("image publication accepts only typed metadata and bounded stdin")
	}
	if err := decodeBoundedJSON(bytes.NewReader(req.Payload), &input, 2048); err != nil {
		return input, errors.New("invalid image publication metadata")
	}
	return input, input.validate()
}

func (r chatImageRequest) filename() string { return "paste-" + r.PublicationToken + ".png" }

func (r chatImageRequest) matchesRoom(room *managedchat.Room) error {
	if room == nil || room.ID != r.RoomID || room.DiskID != r.DiskID || room.Human.ID != r.HumanID || !room.Prepared || !room.RuntimeEnabled {
		return errors.New("image draft room, disk or human identity changed; paste again after reconnecting")
	}
	for _, channel := range room.ChannelCatalog() {
		if channel.ID != r.ChannelID || channel.Name != r.Channel {
			continue
		}
		if room.Schema == managedchat.LiveAccessRoomSchema && r.AIRCID != "" && channel.AIRCID == r.AIRCID ||
			room.Schema != managedchat.LiveAccessRoomSchema && r.AIRCID == "" && slices.Contains(channel.Members, r.HumanID) {
			return checkChatImageUploadLimit(r.Bytes, room.ArtifactMaxBytes)
		}
	}
	return errors.New("image draft channel identity or access changed; paste again after reconnecting")
}

func checkChatImageUploadLimit(size int64, maxBytes int) error {
	limit := vmwire.ChatUploadLimit(maxBytes)
	if size > int64(limit) {
		return fmt.Errorf("this room accepts files up to %d MiB; paste a smaller PNG", limit>>20)
	}
	return nil
}

func validateChatImage(p []byte) error {
	if len(p) == 0 || len(p) > chatImageLimit {
		return errors.New("chat image must be a nonempty PNG of at most 8 MiB")
	}
	return hostintegration.ValidateImage(p)
}

func chatImageHash(p []byte) string {
	sum := sha256.Sum256(p)
	return hex.EncodeToString(sum[:])
}

// One length-prefixed frame and EOF prevent partial or extra data from reaching
// an upload process. The controller calls this before any publish-capable action.
func readChatImage(in io.Reader, req chatImageRequest) ([]byte, error) {
	var prefix [4]byte
	if _, err := io.ReadFull(in, prefix[:]); err != nil {
		return nil, errors.New("incomplete image publication frame")
	}
	size := int64(binary.BigEndian.Uint32(prefix[:]))
	if size < 1 || size > chatImageLimit || size != req.Bytes {
		return nil, errors.New("image publication frame exceeds its bound or mismatches metadata")
	}
	p := make([]byte, int(size))
	if _, err := io.ReadFull(in, p); err != nil {
		return nil, errors.New("incomplete image publication bytes")
	}
	var extra [1]byte
	if n, err := in.Read(extra[:]); n != 0 || err != io.EOF {
		return nil, errors.New("image publication requires exactly one complete frame")
	}
	if err := validateChatImage(p); err != nil {
		return nil, err
	}
	if chatImageHash(p) != req.SHA256 {
		return nil, errors.New("image publication bytes do not match their SHA256")
	}
	return p, nil
}

func chatImageFrame(p []byte) io.Reader {
	var prefix [4]byte
	binary.BigEndian.PutUint32(prefix[:], uint32(len(p)))
	return io.MultiReader(bytes.NewReader(prefix[:]), bytes.NewReader(p))
}

// decodeChatImageStageReply accepts only a staged reply: no announcement
// message and no URL, with the requested size and digest.
func decodeChatImageStageReply(raw []byte, req chatImageRequest, requestID string) (chatImageResult, error) {
	var wire struct {
		ID     string `json:"id"`
		SHA256 string `json:"sha256"`
		Bytes  int64  `json:"bytes"`
		Staged bool   `json:"staged"`
	}
	if err := decodeBoundedJSON(bytes.NewReader(raw), &wire, chatImageReplyLimit); err != nil {
		return chatImageResult{}, errors.New("invalid artifact staging reply")
	}
	if !chatstream.ValidArtifactID(wire.ID) || !wire.Staged || wire.SHA256 != req.SHA256 || wire.Bytes != req.Bytes {
		return chatImageResult{}, errors.New("artifact staging reply does not match this image")
	}
	return chatImageResult{RequestID: requestID, PublicationToken: req.PublicationToken, ID: wire.ID, SHA256: wire.SHA256, Bytes: wire.Bytes, Staged: true}, nil
}

// decodeChatImageResult checks the controller's reply on the host: a
// confirmed stage of exactly these bytes, or one typed failure.
func decodeChatImageResult(raw []byte, req chatImageRequest, requestID string) (chatImageResult, error) {
	var result chatImageResult
	if err := decodeBoundedJSON(bytes.NewReader(raw), &result, chatImageReplyLimit); err != nil {
		return result, errors.New("invalid image staging result")
	}
	mismatch := fmt.Errorf("image staging result does not match request %s", requestID)
	if result.RequestID != requestID || result.PublicationToken != req.PublicationToken {
		return chatImageResult{}, mismatch
	}
	if result.Kind == "" {
		if result.SHA256 != req.SHA256 || result.Bytes != req.Bytes || !chatstream.ValidArtifactID(result.ID) || !result.Staged || result.chatImageFailure != (chatImageFailure{}) || result.Backend != "" || result.Server != "" {
			return chatImageResult{}, mismatch
		}
		return result, nil
	}
	if result.ID != "" || result.SHA256 != "" || result.Bytes != 0 || result.Staged {
		return chatImageResult{}, mismatch
	}
	if result.Kind == chatImageNeedsUpgrade {
		if result.chatImageFailure != (chatImageFailure{Kind: chatImageNeedsUpgrade}) || result.Backend != "" || result.Server != "" {
			return chatImageResult{}, mismatch
		}
		return result, nil
	}
	if result.validate() != nil || !validChatImageAction(result) {
		return chatImageResult{}, mismatch
	}
	return result, nil
}

// validChatImageAction: only no_answer names the backend, and the box
// backend its server box.
func validChatImageAction(r chatImageResult) bool {
	if r.Kind != "no_answer" {
		return r.Backend == "" && r.Server == ""
	}
	switch r.Backend {
	case chatImageBackendService:
		return r.Server == ""
	case chatImageBackendBox:
		return layout.ValidateName("agentbox", r.Server) == nil
	}
	return false
}

func chatImagePayload(req chatImageRequest) []byte {
	raw, _ := json.Marshal(req) // only strings and an integer
	return raw
}
