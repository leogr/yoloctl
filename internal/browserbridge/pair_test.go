package browserbridge

import (
	"encoding/json"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/leogr/yoloctl/internal/vmwire"
)

func TestBrowserPairSelectsBothPeersForOneArchitecture(t *testing.T) {
	files := fstest.MapFS{}
	artifacts := map[string]artifact{}
	for arch, target := range map[string]string{"amd64": "x86_64-unknown-linux-musl", "arm64": "aarch64-unknown-linux-musl"} {
		bridge, shim, observe := []byte("bridge for "+arch), []byte("shim for "+arch), []byte("reporter for "+arch)
		files["embedded/"+arch+"/browser-bridge"] = &fstest.MapFile{Data: bridge}
		files["embedded/"+arch+"/open-url"] = &fstest.MapFile{Data: shim}
		files["embedded/"+arch+"/agent-observe"] = &fstest.MapFile{Data: observe}
		agy := []byte("agy launcher for " + arch)
		files["embedded/"+arch+"/"+agyName] = &fstest.MapFile{Data: agy}
		installer := []byte("native release installer for " + arch)
		files["embedded/"+arch+"/"+NativeReleaseInstallName] = &fstest.MapFile{Data: installer}
		relay := []byte("relay for " + arch)
		files["embedded/"+arch+"/"+relayName] = &fstest.MapFile{Data: relay}
		chatLaunch := []byte("chat client launcher for " + arch)
		files["embedded/"+arch+"/"+chatLaunchName] = &fstest.MapFile{Data: chatLaunch}
		board := []byte("board tool for " + arch)
		files["embedded/"+arch+"/"+TeamToolName] = &fstest.MapFile{Data: board}
		artifacts[arch] = artifact{TeamTool: digest(board), Target: target, Bridge: digest(bridge), Shim: digest(shim), Observe: digest(observe), AgyLaunch: digest(agy), Relay: digest(relay), ChatClientLaunch: digest(chatLaunch), NativeReleaseInstall: digest(installer)}
	}
	image := []byte("image-paste for amd64")
	info := artifacts["amd64"]
	info.ImagePaste = digest(image)
	artifacts["amd64"] = info
	files["embedded/amd64/image-paste"] = &fstest.MapFile{Data: image}
	record, err := json.Marshal(map[string]any{"compiler": "rustc 1.95.0", "artifacts": artifacts})
	if err != nil {
		t.Fatal(err)
	}
	for arch := range artifacts {
		files["embedded/"+arch+"/manifest.json"] = &fstest.MapFile{Data: record}
	}
	first, err := readPair(files, "amd64")
	if err != nil || string(first.shim) != "shim for amd64" || string(first.bridge) != "bridge for amd64" || !info.matchesImage(first) {
		t.Fatalf("amd64 selection: %q, %q, %v", first.shim, first.bridge, err)
	}
	second, err := readPair(files, "arm64")
	if err != nil || string(second.shim) != "shim for arm64" || string(second.bridge) != "bridge for arm64" || first.identity == second.identity {
		t.Fatalf("arm64 selection: %q, %q, %v", second.shim, second.bridge, err)
	}
	if string(first.teamTool) != "board tool for amd64" || string(second.teamTool) != "board tool for arm64" {
		t.Fatalf("yolo-team selection: %q, %q", first.teamTool, second.teamTool)
	}
	boardKey := "embedded/arm64/" + TeamToolName
	board := files[boardKey]
	delete(files, boardKey)
	if _, err := readPair(files, "arm64"); err == nil {
		t.Fatal("accepted a new companion without yolo-team")
	}
	files[boardKey] = files["embedded/amd64/"+TeamToolName]
	if _, err := readPair(files, "arm64"); err == nil {
		t.Fatal("accepted yolo-team from the other architecture")
	}
	files[boardKey] = board
	if len(second.image) != 0 {
		t.Fatal("enabled image paste on an older receipt")
	}
	if string(first.observe) != "reporter for amd64" || string(second.observe) != "reporter for arm64" {
		t.Fatalf("reporter selection: %q, %q", first.observe, second.observe)
	}
	if string(first.agy) != "agy launcher for amd64" || string(second.agy) != "agy launcher for arm64" {
		t.Fatalf("agy launcher selection: %q, %q", first.agy, second.agy)
	}
	launcher := files["embedded/arm64/"+agyName]
	files["embedded/arm64/"+agyName] = files["embedded/amd64/"+agyName]
	if _, err := readPair(files, "arm64"); err == nil {
		t.Fatal("accepted an agy launcher from the other architecture")
	}
	files["embedded/arm64/"+agyName] = launcher
	if string(first.chatLaunch) != "chat client launcher for amd64" || string(second.chatLaunch) != "chat client launcher for arm64" {
		t.Fatalf("chat client launcher selection: %q, %q", first.chatLaunch, second.chatLaunch)
	}
	chatLaunch := files["embedded/arm64/"+chatLaunchName]
	files["embedded/arm64/"+chatLaunchName] = files["embedded/amd64/"+chatLaunchName]
	if _, err := readPair(files, "arm64"); err == nil {
		t.Fatal("accepted a chat client launcher from the other architecture")
	}
	files["embedded/arm64/"+chatLaunchName] = chatLaunch
	files["embedded/amd64/"+relayName], files["embedded/arm64/"+relayName] = files["embedded/arm64/"+relayName], files["embedded/amd64/"+relayName]
	if _, err := readPair(files, "amd64"); err == nil {
		t.Fatal("accepted relay from other architecture")
	}
	files["embedded/amd64/"+relayName], files["embedded/arm64/"+relayName] = files["embedded/arm64/"+relayName], files["embedded/amd64/"+relayName]
	reporter := files["embedded/arm64/agent-observe"]
	files["embedded/arm64/agent-observe"] = files["embedded/amd64/agent-observe"]
	if _, err := readPair(files, "arm64"); err == nil {
		t.Fatal("accepted a reporter from the other architecture")
	}
	delete(files, "embedded/arm64/agent-observe")
	if _, err := readPair(files, "arm64"); err == nil {
		t.Fatal("accepted a companion without the reporter")
	}
	files["embedded/arm64/agent-observe"] = reporter
	files["embedded/amd64/image-paste"] = &fstest.MapFile{Data: []byte("wrong image-paste")}
	if _, err := readPair(files, "amd64"); err == nil {
		t.Fatal("accepted an image-paste helper with the wrong digest")
	}
	files["embedded/arm64/open-url"] = files["embedded/amd64/open-url"]
	if _, err := readPair(files, "arm64"); err == nil {
		t.Fatal("accepted a shim from the other architecture")
	}
}

func TestNamedInstallerRefusesOtherBytesWithItsRemedy(t *testing.T) {
	installer := []byte("native release installer")
	if got, err := namedInstaller(installer, digest(installer)); err != nil || string(got) != string(installer) {
		t.Fatalf("matching installer: %q, %v", got, err)
	}
	other := digest([]byte("an earlier installer"))
	if _, err := namedInstaller(installer, other); err == nil || !strings.Contains(err.Error(), other) ||
		!strings.Contains(err.Error(), "run the command again") {
		t.Fatalf("changed installer: %v", err)
	}
}

func TestChatArtifactLimitUsesTheVerifiedRelayReceipt(t *testing.T) {
	entry := artifact{Target: "x86_64-unknown-linux-musl", Bridge: digest([]byte("bridge")), Shim: digest([]byte("shim")), Relay: digest([]byte("relay"))}
	receipt := func(a artifact) []byte {
		raw, err := json.Marshal(map[string]any{"compiler": "rustc 1.95.0", "artifacts": map[string]artifact{"amd64": a}})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	old, oldID, err := readReceipt(receipt(entry), "amd64")
	if err != nil || old.RelayMaxBytes != 0 {
		t.Fatalf("old relay receipt: %v", err)
	}
	entry.RelayMaxBytes = vmwire.ChatArtifactLimit
	next, nextID, err := readReceipt(receipt(entry), "amd64")
	if err != nil || next.RelayMaxBytes != vmwire.ChatArtifactLimit || nextID == oldID {
		t.Fatalf("new relay receipt: %v", err)
	}
	entry.Relay = ""
	if _, _, err := readReceipt(receipt(entry), "amd64"); err == nil {
		t.Fatal("accepted a limit without a relay hash")
	}
}
