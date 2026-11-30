package vmguest

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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
channels = ["#space"]
`)
	if c, err := parsePublishedChatConfig(raw, "human"); err != nil || c.Account != "human" || c.Regain {
		t.Fatalf("published configuration: %+v %v", c, err)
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
