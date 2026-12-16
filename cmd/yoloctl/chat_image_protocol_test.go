package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/hostintegration"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmwire"
)

func chatImageFixture(t *testing.T) ([]byte, chatImageRequest, *managedchat.Room) {
	t.Helper()
	pixels := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	pixels.Set(0, 0, color.NRGBA{R: 255, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, pixels); err != nil {
		t.Fatal(err)
	}
	room := &managedchat.Room{Schema: 1, ID: managedchat.NewID(), DiskID: managedchat.NewID(), Generation: 1, Channel: "#space", Prepared: true, RuntimeEnabled: true,
		Human: managedchat.Member{ID: managedchat.NewID(), Name: "human"}, Server: managedchat.Box{ID: managedchat.NewID(), Name: "chat"}}
	input := chatImageRequest{RoomID: room.ID, DiskID: room.DiskID, HumanID: room.Human.ID, ChannelID: managedchat.LegacyChannelID(room.ID),
		Channel: "#space", PublicationToken: managedchat.NewID(), Bytes: int64(b.Len()), SHA256: chatImageHash(b.Bytes())}
	return b.Bytes(), input, room
}

// chatUploadReply is AIRC's verified stage reply for input.
func chatUploadReply(input chatImageRequest) []byte {
	raw, _ := json.Marshal(map[string]any{"id": "616fd98a-70e3-470a-b182-bd6e44f99e83", "bytes": input.Bytes, "sha256": input.SHA256, "staged": true})
	return raw
}

func TestChatImageTypedHostOnlyRequest(t *testing.T) {
	_, input, _ := chatImageFixture(t)
	request := controller.Request{ID: "0123456789abcdef0123456789abcdef", Method: "chat.artifact.upload", Space: "work", Dash: -1, Payload: chatImagePayload(input)}
	if decoded, err := decodeChatImageRequest(request); err != nil || decoded != input {
		t.Fatal(decoded, err)
	}
	op := controllerOperations[request.Method]
	if !op.Mutates || !op.EffectGated || op.BoxAllowed || operatorChatMethod(request.Method) {
		t.Fatal("artifact operation must be an admitted host-only mutation", op)
	}
	if err := controller.Authorize(controller.Principal{Box: "caller", Incarnation: "live"}, request, "work", controllerOperations); err == nil {
		t.Fatal("operator upload accepted")
	}
	for _, mutate := range []func(*controller.Request){
		func(r *controller.Request) { r.Args = []string{"file.png"} },
		func(r *controller.Request) { r.Flags = map[string][]string{"url": {"https://example.com"}} },
		func(r *controller.Request) { r.Terminal = true },
		func(r *controller.Request) { r.View = true },
		func(r *controller.Request) { r.Payload = append(r.Payload, []byte("{}")...) },
		func(r *controller.Request) { r.Payload = []byte(`{"filename":"/secret.png"}`) },
	} {
		changed := request
		mutate(&changed)
		if _, err := decodeChatImageRequest(changed); err == nil {
			t.Fatal("extraneous request surface accepted")
		}
	}
	for _, mutate := range []func(*chatImageRequest){
		func(r *chatImageRequest) { r.RoomID = "" },
		func(r *chatImageRequest) { r.DiskID = "other" },
		func(r *chatImageRequest) { r.ChannelID = "" },
		func(r *chatImageRequest) { r.Channel = "#Space" },
		func(r *chatImageRequest) { r.PublicationToken = "../private" },
		func(r *chatImageRequest) { r.Bytes = chatImageLimit + 1 },
		func(r *chatImageRequest) { r.SHA256 = strings.Repeat("A", 64) },
	} {
		changed := input
		mutate(&changed)
		if err := changed.validate(); err == nil {
			t.Fatal("invalid request metadata accepted", changed)
		}
	}
}

func TestChatImagePNGAndFramingBeforeEffects(t *testing.T) {
	p, input, _ := chatImageFixture(t)
	got, err := readChatImage(chatImageFrame(p), input)
	if err != nil || !bytes.Equal(got, p) {
		t.Fatal(err)
	}
	badCRC := bytes.Clone(p)
	badCRC[len(badCRC)-1] ^= 1
	hugePixels := bytes.Clone(p)
	binary.BigEndian.PutUint32(hugePixels[16:20], hostintegration.MaxImagePixels+1)
	binary.BigEndian.PutUint32(hugePixels[29:33], crc32.ChecksumIEEE(hugePixels[12:29]))
	for _, bad := range [][]byte{nil, []byte("/secret.png"), []byte("file:///secret.png"), p[:len(p)-4], badCRC, hugePixels, make([]byte, chatImageLimit+1)} {
		if validateChatImage(bad) == nil {
			t.Fatal("invalid PNG accepted", len(bad))
		}
	}
	frame, _ := io.ReadAll(chatImageFrame(p))
	for _, bad := range [][]byte{frame[:3], frame[:len(frame)-1], append(bytes.Clone(frame), 0)} {
		if _, err := readChatImage(bytes.NewReader(bad), input); err == nil {
			t.Fatal("incomplete or extra frame data accepted")
		}
	}
	oversized := bytes.Clone(frame)
	binary.BigEndian.PutUint32(oversized, chatImageLimit+1)
	reader := bytes.NewReader(oversized)
	if _, err := readChatImage(reader, input); err == nil || reader.Len() != len(p) {
		t.Fatal("oversized frame read its body", err, reader.Len())
	}
	input.SHA256 = strings.Repeat("0", 64)
	if _, err := readChatImage(bytes.NewReader(frame), input); err == nil {
		t.Fatal("mismatched hash accepted")
	}
}

func TestChatImageImmutableIdentityAndNewerGeneration(t *testing.T) {
	_, input, room := chatImageFixture(t)
	room.Generation++
	if err := input.matchesRoom(room); err != nil {
		t.Fatal("a newer generation with unchanged identity invalidated draft", err)
	}
	for _, mutate := range []func(*managedchat.Room){
		func(r *managedchat.Room) { r.ID = managedchat.NewID() },
		func(r *managedchat.Room) { r.DiskID = managedchat.NewID() },
		func(r *managedchat.Room) { r.Human.ID = managedchat.NewID() },
		func(r *managedchat.Room) { r.RuntimeEnabled = false },
		func(r *managedchat.Room) { r.Prepared = false },
		func(r *managedchat.Room) {
			r.Schema = 2
			r.Channels = []managedchat.Channel{{ID: managedchat.NewID(), Name: input.Channel, Members: []string{input.HumanID}}}
		},
	} {
		changed := *room
		mutate(&changed)
		if input.matchesRoom(&changed) == nil {
			t.Fatal("stale image identity accepted", changed)
		}
	}
}

func TestChatImageReplyValidation(t *testing.T) {
	_, input, _ := chatImageFixture(t)
	reply := chatUploadReply(input)
	good, err := decodeChatImageStageReply(reply, input, "request1")
	if err != nil || good.PublicationToken != input.PublicationToken || good.Bytes != input.Bytes || !good.Staged {
		t.Fatal(good, err)
	}
	for _, replacement := range []struct{ from, to string }{
		{input.SHA256, strings.Repeat("0", 64)},
		{"616fd98a-70e3-470a-b182-bd6e44f99e83", "../../secret"},
		{`"staged":true`, `"staged":false`},
	} {
		bad := bytes.ReplaceAll(reply, []byte(replacement.from), []byte(replacement.to))
		if _, err := decodeChatImageStageReply(bad, input, "request1"); err == nil {
			t.Fatal("forged reply accepted")
		}
	}
	for _, bad := range [][]byte{append(bytes.Clone(reply), []byte("{}")...), append(reply, bytes.Repeat([]byte(" "), chatImageReplyLimit)...), []byte(`{"id":"fake"}`)} {
		if _, err := decodeChatImageStageReply(bad, input, "request1"); err == nil {
			t.Fatal("invalid/oversized reply accepted")
		}
	}
	raw, _ := json.Marshal(good)
	if _, err := decodeChatImageResult(raw, input, "request1"); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeChatImageResult(raw, input, "request2"); err == nil {
		t.Fatal("reply from another request accepted")
	}
	input.PublicationToken = managedchat.NewID()
	if _, err := decodeChatImageResult(raw, input, "request1"); err == nil {
		t.Fatal("reply from another publication accepted")
	}
}

const testUploadID = "6ba7b810-9dad-11d1-80b4-00c04fd430c8.616fd98a-70e3-470a-b182-bd6e44f99e83"

// failureReport is one report line as AIRC writes it, with the given
// fields replacing the defaults.
func failureReport(fields map[string]any) []byte {
	report := map[string]any{"kind": "resolve_refused", "phase": "resolve", "upload_id": testUploadID, "status": 403, "code": "forbidden", "msgid": nil}
	for k, v := range fields {
		report[k] = v
	}
	raw, _ := json.Marshal(report)
	return append(raw, '\n')
}

// AIRC's report is accepted only whole, within its bound, with exactly its
// six keys and fields that agree with each other.
func TestChatImageFailureReportValidation(t *testing.T) {
	for name, fields := range map[string]map[string]any{
		"refused lookup":      nil,
		"channel replaced":    {"status": 404, "code": "channel-replaced"},
		"access lost":         {"status": 404, "code": "not-found"},
		"not sent at input":   {"kind": "not_sent", "phase": "input", "upload_id": nil, "status": nil, "code": nil},
		"invalid reservation": {"kind": "not_sent", "phase": "begin", "upload_id": nil, "status": 500, "code": nil},
		"begin without reply": {"kind": "not_sent", "phase": "begin", "upload_id": nil, "status": nil, "code": nil},
		"refused at begin":    {"kind": "refused", "phase": "begin", "upload_id": nil, "status": 409, "code": "upgrade-required"},
		"refused at put":      {"kind": "refused", "phase": "put", "status": 413, "code": "too-large"},
		"not stored":          {"kind": "not_stored", "status": 200, "code": "not-stored"},
		"consumed":            {"kind": "consumed", "status": 200, "code": nil, "msgid": "66eb4b77-cfbd-4b90-aec6-538014c4108d"},
		"no answer at begin":  {"kind": "no_answer", "phase": "begin", "upload_id": nil, "status": nil, "code": nil},
		"no answer resolve":   {"kind": "no_answer", "status": nil, "code": nil},
		"invalid receipt":     {"kind": "invalid_receipt", "phase": "put", "status": 200, "code": nil},
		"unconfirmed":         {"kind": "unconfirmed", "status": nil, "code": nil},
	} {
		if _, err := decodeChatImageFailure(failureReport(fields)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	good := failureReport(nil)
	bad := map[string][]byte{
		"no LF":            bytes.TrimSuffix(good, []byte("\n")),
		"two lines":        append(bytes.Clone(good), good...),
		"incomplete":       good[:len(good)/2],
		"over the bound":   append(bytes.TrimSuffix(good, []byte("}\n")), []byte(`,"pad":"`+strings.Repeat("x", 1024)+`"}`+"\n")...),
		"extra key":        append(bytes.TrimSuffix(good, []byte("}\n")), []byte(`,"cause":"x"}`+"\n")...),
		"missing key":      []byte(`{"kind":"resolve_refused","phase":"resolve","upload_id":"` + testUploadID + `","status":403,"code":"forbidden"}` + "\n"),
		"forged upload ID": failureReport(map[string]any{"upload_id": "request1"}),
		"uppercase ID":     failureReport(map[string]any{"upload_id": strings.ToUpper(testUploadID)}),
		"one UUID":         failureReport(map[string]any{"upload_id": "616fd98a-70e3-470a-b182-bd6e44f99e83"}),
		"ID before PUT":    failureReport(map[string]any{"kind": "no_answer", "phase": "begin", "status": nil, "code": nil}),
		"no ID after PUT":  failureReport(map[string]any{"upload_id": nil}),
		"unknown kind":     failureReport(map[string]any{"kind": "maybe"}),
		"kind and phase":   failureReport(map[string]any{"kind": "not_stored", "phase": "begin", "upload_id": nil, "status": 200, "code": "not-stored"}),
		"refused at input": failureReport(map[string]any{"kind": "refused", "phase": "input", "upload_id": nil}),
		"status range":     failureReport(map[string]any{"status": 99}),
		"refusal text":     failureReport(map[string]any{"code": "No such channel"}),
		"refused no code":  failureReport(map[string]any{"code": nil}),
		"msgid elsewhere":  failureReport(map[string]any{"msgid": "66eb4b77-cfbd-4b90-aec6-538014c4108d"}),
		"consumed no msg":  failureReport(map[string]any{"kind": "consumed", "status": 200, "code": nil}),
		"no answer status": failureReport(map[string]any{"kind": "no_answer", "status": 504, "code": nil}),
		"not stored 404":   failureReport(map[string]any{"kind": "not_stored", "status": 404, "code": "not-stored"}),
		"coded not sent":   failureReport(map[string]any{"kind": "not_sent", "phase": "begin", "upload_id": nil, "status": 409, "code": "upgrade-required"}),
		"not sent status":  failureReport(map[string]any{"kind": "not_sent", "phase": "input", "upload_id": nil, "status": 500, "code": nil}),
	}
	for _, other := range []map[string]any{
		{"kind": "refused", "phase": "put", "status": 404},
		{"status": 403},
		{"kind": "unconfirmed", "status": 404},
		{"kind": "invalid_receipt", "phase": "resolve", "status": 404},
		{"kind": "refused", "phase": "begin", "upload_id": nil, "status": 404},
	} {
		other["code"] = "channel-replaced"
		bad[fmt.Sprint("channel-replaced with ", other)] = failureReport(other)
	}
	for name, raw := range bad {
		if _, err := decodeChatImageFailure(raw); err == nil {
			t.Errorf("%s: accepted %s", name, raw)
		}
	}
}

// The host accepts a typed failure only for its own request, without stage
// fields, and the backend only with no_answer.
func TestChatImageHostDecodesTypedFailures(t *testing.T) {
	_, input, _ := chatImageFixture(t)
	result := func(change func(*chatImageResult)) []byte {
		r := chatImageResult{RequestID: "request1", PublicationToken: input.PublicationToken,
			chatImageFailure: chatImageFailure{Kind: "no_answer", Phase: "resolve", UploadID: testUploadID}, Backend: chatImageBackendBox, Server: "chat-server"}
		change(&r)
		raw, _ := json.Marshal(r)
		return raw
	}
	for name, raw := range map[string][]byte{
		"no answer on the box backend": result(func(*chatImageResult) {}),
		"no answer on the VM service":  result(func(r *chatImageResult) { r.Backend, r.Server = chatImageBackendService, "" }),
		"needs upgrade": result(func(r *chatImageResult) {
			r.chatImageFailure, r.Backend, r.Server = chatImageFailure{Kind: chatImageNeedsUpgrade}, "", ""
		}),
	} {
		if _, err := decodeChatImageResult(raw, input, "request1"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, raw := range map[string][]byte{
		"other request": result(func(r *chatImageResult) { r.RequestID = "request2" }),
		"with a stage":  result(func(r *chatImageResult) { r.ID, r.Staged = "616fd98a-70e3-470a-b182-bd6e44f99e83", true }),
		"backend elsewhere": result(func(r *chatImageResult) {
			r.Kind, r.Phase, r.Status, r.Code = "resolve_refused", "resolve", 403, "forbidden"
		}),
		"unknown backend":     result(func(r *chatImageResult) { r.Backend = "lima" }),
		"service with server": result(func(r *chatImageResult) { r.Backend = chatImageBackendService }),
		"invalid server name": result(func(r *chatImageResult) { r.Server = "../x" }),
		"upgrade with fields": result(func(r *chatImageResult) {
			r.chatImageFailure, r.Backend, r.Server = chatImageFailure{Kind: chatImageNeedsUpgrade, Code: "x"}, "", ""
		}),
		"inconsistent failure": result(func(r *chatImageResult) { r.Phase = "begin" }),
	} {
		if _, err := decodeChatImageResult(raw, input, "request1"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// padChatTestPNG inserts a valid ancillary chunk before IEND without changing decoded pixels.
func padChatTestPNG(small []byte, size int) []byte {
	end := len(small) - 12
	pngBytes := make([]byte, size)
	copy(pngBytes, small[:end])
	binary.BigEndian.PutUint32(pngBytes[end:], uint32(size-len(small)-12))
	copy(pngBytes[end+4:], "paDd")
	crcAt := size - 16
	binary.BigEndian.PutUint32(pngBytes[crcAt:], crc32.ChecksumIEEE(pngBytes[end+4:crcAt]))
	copy(pngBytes[size-12:], small[end:])
	return pngBytes
}

func TestChatImageArtifactUploadCap(t *testing.T) {
	small, input, room := chatImageFixture(t)
	for _, size := range []int{vmwire.ChatArtifactDefaultLimit + 1, chatImageLimit, chatImageLimit + 1} {
		pngBytes := padChatTestPNG(small, size)
		input.Bytes, input.SHA256 = int64(size), chatImageHash(pngBytes)
		room.ArtifactMaxBytes = 0
		if err := input.matchesRoom(room); err == nil {
			t.Fatalf("4 MiB room admitted %d bytes", size)
		}
		room.ArtifactMaxBytes = chatImageLimit
		want := size <= chatImageLimit
		if err := input.matchesRoom(room); (err == nil) != want {
			t.Fatalf("8 MiB room, size %d: %v", size, err)
		}
		if _, err := readChatImage(chatImageFrame(pngBytes), input); (err == nil) != want {
			t.Fatalf("image frame, size %d: %v", size, err)
		}
	}
}
