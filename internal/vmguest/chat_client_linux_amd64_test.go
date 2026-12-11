package vmguest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmwire"
)

func clientRequest() vmwire.ChatClientRequest {
	return vmwire.ChatClientRequest{
		DiskID: strings.Repeat("1", 32), RoomID: strings.Repeat("2", 32), LaunchID: strings.Repeat("3", 32),
		Operation: vmwire.ChatClientFeatures,
	}
}

func TestChatClientAdmissionRejectsReplacedOrStoppingUnit(t *testing.T) {
	req := clientRequest()
	spec, err := vmwire.ChatServiceUnit(req.DiskID, req.RoomID)
	if err != nil {
		t.Fatal(err)
	}
	process, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	unit := &managedUnit{spec: spec, cmd: &exec.Cmd{Process: process}, launchID: strings.Repeat("4", 32)}
	registry := &unitRegistry{boot: vmwire.Boot{DiskID: req.DiskID}, units: map[string]*managedUnit{spec.Name: unit}}
	assertRefusal := func() {
		t.Helper()
		err := registry.runChatClient(t.Context(), req, nil)
		if err == nil || err.Error() != "chat service launch changed before client admission" {
			t.Fatalf("stale client reached preparation: %v", err)
		}
	}
	assertRefusal()
	unit.launchID, unit.stopping = req.LaunchID, true
	assertRefusal()
	unit.stopping, unit.retiring = false, true
	assertRefusal()
}

func TestChatClientStreamDescriptors(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close(); _ = writer.Close() })
	if err := verifyChatClientFiles([]*os.File{reader, writer, writer}); err != nil {
		t.Fatal(err)
	}
	f, err := os.CreateTemp(t.TempDir(), "guest-secret-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	for _, files := range [][]*os.File{{writer, writer, writer}, {reader, f, writer}, {reader, reader, writer}, {reader, writer}} {
		if err := verifyChatClientFiles(files); err == nil {
			t.Fatal("accepted unexpected descriptor")
		}
	}
}

func TestChatClientPacketAcceptsOnlyFixedOperations(t *testing.T) {
	req := clientRequest()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := parseChatClient(raw); err != nil || got != req {
		t.Fatalf("fixed operation: %+v %v", got, err)
	}
	for _, data := range []string{string(raw) + "{}", strings.TrimSuffix(string(raw), "}") + `,"argv":["shell"]}`} {
		if _, err := parseChatClient([]byte(data)); err == nil {
			t.Fatal("accepted trailing or executable data")
		}
	}
	req.Nick = "person"
	raw, err = json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseChatClient(raw); err == nil {
		t.Fatal("features accepted stream fields")
	}
}

func TestChatClientConfigPinsHumanAndPublicEndpoints(t *testing.T) {
	raw := []byte(`unix = "` + managedchat.EndpointMount + `/irc.sock"
artifact_unix = "` + managedchat.EndpointMount + `/artifacts.sock"
account = "human"
nick = "person"
token_file = "token"
channels = []
`)
	c, err := parsePublishedChatConfig(raw, "human")
	if err != nil || c.Account != "human" || c.Regain || len(c.Channels) != 0 {
		t.Fatalf("published configuration: %+v %v", c, err)
	}
	private, err := privateChatStreamConfig(c, vmwire.ChatClientRequest{Operation: vmwire.ChatClientStream, Nick: "different"})
	if err != nil || !bytes.Contains(private, []byte("channels = []")) || !bytes.Contains(private, []byte("nick = 'different'")) {
		t.Fatalf("service stream private config lost the empty selection: %s (%v)", private, err)
	}
	for _, bad := range []string{
		strings.ReplaceAll(string(raw), "\"human\"", "\"other\""),
		strings.ReplaceAll(string(raw), "\"token\"", "\"/etc/shadow\""),
		strings.ReplaceAll(string(raw), "irc.sock", "control.sock"),
		string(raw) + "regain = true\n",
	} {
		if _, err := parsePublishedChatConfig([]byte(bad), "human"); err == nil {
			t.Fatal("accepted unexpected client configuration")
		}
	}
}

func TestChatArtifactReplyWritesOneFrame(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close(); _ = writer.Close() }()
	header, body := []byte{0, 0, 0, 3}, []byte("png")
	if err := writeChatArtifact(t.Context(), writer, header, body); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	got, err := io.ReadAll(reader)
	if err != nil || string(got) != string(header)+string(body) {
		t.Fatalf("reply %q, %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := writeChatArtifact(ctx, writer, header, body); err == nil {
		t.Fatal("accepted unavailable output")
	}
}

func TestChatArchiveChecksWriterEvenWithoutBoxes(t *testing.T) {
	req := clientRequest()
	spec, err := vmwire.ChatServiceUnit(req.DiskID, req.RoomID)
	if err != nil {
		t.Fatal(err)
	}
	unit := &managedUnit{spec: spec, done: make(chan struct{}), stop: make(chan struct{})}
	registry := &unitRegistry{boot: vmwire.Boot{DiskID: req.DiskID}, units: map[string]*managedUnit{spec.Name: unit}, names: make(map[string]*unitName)}
	_, err = registry.manage(vmwire.UnitRequest{Action: vmwire.ChatArchiveCheckAction, Unit: spec})
	if err == nil || !strings.Contains(err.Error(), "--stop") || unit.stopping {
		t.Fatalf("archive did not refuse an active writer without stopping it: %v", err)
	}
}

func TestChatArchiveRequiresProofOfEmptyGroup(t *testing.T) {
	root := t.TempDir()
	group := filepath.Join(root, "unit")
	if err := chatArchiveGroupEmpty(group); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(group, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := chatArchiveGroupEmpty(group); err == nil {
		t.Fatal("existing group without events is uncertain")
	}
	for _, data := range []string{"populated 1\nfrozen 0\n", "frozen 0\n", "populated 0\nfrozen 0\n"} {
		err := os.WriteFile(filepath.Join(group, "cgroup.events"), []byte(data), 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if err := chatArchiveGroupEmpty(group); (err == nil) != strings.HasPrefix(data, "populated 0") {
			t.Fatalf("group %q: %v", data, err)
		}
	}
}

// The stream opts in to SYSTEM records only when the request asks. An older
// controller's request, which has no such field, gets the plain stream its
// reader expects; the field belongs to a stream only; and the init answers
// the read-only capability query, which an older init refuses, for the
// chat unit alone.
func TestChatClientStreamOptsInOnlyWhenAsked(t *testing.T) {
	plain := []string{"--config", "/tmp/client.toml", "--jsonl", "2"}
	if got := chatStreamArgv("/tmp/client.toml", false); !slices.Equal(got, plain) {
		t.Fatalf("unasked: %q", got)
	}
	if got := chatStreamArgv("/tmp/client.toml", true); !slices.Equal(got, append(slices.Clone(plain), "--system-messages")) {
		t.Fatalf("asked: %q", got)
	}
	older := `{"disk_id":"` + strings.Repeat("1", 32) + `","room_id":"` + strings.Repeat("2", 32) + `","launch_id":"` + strings.Repeat("3", 32) + `","operation":"stream","nick":"person"}`
	if req, err := parseChatClient([]byte(older)); err != nil || req.SystemMessages || req.Nick != "person" {
		t.Fatalf("an older controller's stream: %+v %v", req, err)
	}
	asked := strings.TrimSuffix(older, "}") + `,"system_messages":true}`
	if req, err := parseChatClient([]byte(asked)); err != nil || !req.SystemMessages {
		t.Fatalf("an opted-in stream: %+v %v", req, err)
	}
	features := clientRequest()
	features.SystemMessages = true
	raw, err := json.Marshal(features)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseChatClient(raw); err == nil {
		t.Fatal("features accepted the stream opt-in")
	}
	chat, err := vmwire.ChatServiceUnit(strings.Repeat("1", 32), strings.Repeat("2", 32))
	if err != nil {
		t.Fatal(err)
	}
	unitManager.Lock()
	before := len(unitManager.units)
	unitManager.Unlock()
	reply, err := manageUnit(vmwire.UnitRequest{Action: vmwire.ChatClientCapabilityAction, Unit: vmwire.Unit{Name: chat.Name}})
	if err != nil || reply != vmwire.ChatClientCapability {
		t.Fatal(reply, err)
	}
	reply, err = manageUnit(vmwire.UnitRequest{Action: vmwire.ChatExportCapabilityAction, Unit: vmwire.Unit{Name: chat.Name}})
	if err != nil || reply != vmwire.ChatExportCapability {
		t.Fatal(reply, err)
	}
	unitManager.Lock()
	after := len(unitManager.units)
	unitManager.Unlock()
	if after != before {
		t.Fatal("the capability query changed managed services")
	}
	for _, unit := range []vmwire.Unit{{Name: vmwire.AuditUnitName}, {Name: chat.Name, Args: chat.Args}, {Name: chat.Name, Restart: true}, {Name: chat.Name, Description: "x"}} {
		if _, err := manageUnit(vmwire.UnitRequest{Action: vmwire.ChatClientCapabilityAction, Unit: unit}); err == nil {
			t.Fatal("an unbounded capability query", unit)
		}
	}
}

func TestChatClientExportDownload(t *testing.T) {
	const emptySHA = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	req := clientRequest()
	req.Operation, req.Artifact, req.Bytes, req.SHA256 = vmwire.ChatClientExportDownload, "01234567-89ab-cdef-0123-456789abcdef", new(int64(0)), emptySHA
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseChatClient(raw); err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{"", `"bytes":null,`} {
		if _, err := parseChatClient([]byte(strings.Replace(string(raw), `"bytes":0,`, change, 1))); err == nil {
			t.Fatal("accepted missing or null byte count")
		}
	}
	const emptyReceipt = `echo '{"bytes":0,"sha256":"` + emptySHA + `"}'`
	for _, tc := range []struct {
		name, body string
		frame      []byte
		fail       bool
	}{
		{"empty", `umask 077; : > "$6"; ` + emptyReceipt, []byte{0, 0, 0, 0}, false},
		{"found", `umask 077; printf x > "$6"; echo '{"bytes":1,"sha256":"2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881"}'`, []byte{0, 0, 0, 1, 'x'}, false},
		{"expired", `echo '{"unavailable":true}'`, nil, false},
		{"503", `echo '503 Service Unavailable' >&2; exit 1`, nil, true},
		{"failed child", `echo '{"unavailable":true}'; exit 1`, nil, true},
		{"residue", `ln -s nowhere "$6"; echo '{"unavailable":true}'`, nil, true},
		{"extra field", `echo '{"unavailable":true,"bytes":0}'`, nil, true},
		{"wrong hash", `umask 077; : > "$6"; echo '{"bytes":0,"sha256":"other"}'`, nil, true},
		{"missing count", `umask 077; : > "$6"; echo '{"sha256":"` + emptySHA + `"}'`, nil, true},
		{"null count", `umask 077; : > "$6"; echo '{"bytes":null,"sha256":"` + emptySHA + `"}'`, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := req
			if tc.name == "found" {
				in.Bytes = new(int64(1))
				in.SHA256 = "2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881"
			}
			dir := t.TempDir()
			client := filepath.Join(dir, "client")
			path := filepath.Join(dir, "artifact")
			if err := os.WriteFile(client, []byte("#!/bin/sh\n"+`[ "$1 $2 $3 $4 $5 $7" = "artifact download --config /config `+req.Artifact+` --report-unavailable" ] || exit 4`+"\n"+tc.body), 0700); err != nil {
				t.Fatal(err)
			}
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			err = runChatDownload(t.Context(), in, client, "/config", path, w)
			_ = w.Close()
			if (err != nil) != tc.fail {
				t.Fatal(err)
			}
			data, err := io.ReadAll(r)
			if err != nil || !bytes.Equal(data, tc.frame) {
				t.Fatalf("frame %x error %v", data, err)
			}
			if !tc.fail {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatalf("stage remained: %v", err)
				}
			}
		})
	}
}

func TestChatArtifact8CapabilityDoesNotNeedARunningService(t *testing.T) {
	req := vmwire.UnitRequest{Action: vmwire.ChatArtifact8CapabilityAction}
	if got, err := manageUnit(req); got != vmwire.ChatArtifact8Capability || err != nil {
		t.Fatal(got, err)
	}
	req.Unit.Name = vmwire.AuditUnitName
	if _, err := manageUnit(req); err == nil {
		t.Fatal("accepted a service identity in the read-only capability request")
	}
}
