package main

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmwire"
)

func TestChatServiceTranslatesOnlyFixedClientOperations(t *testing.T) {
	const client = "/usr/local/bin/airc"
	const config = managedchat.HumanMount + "/client.toml"
	const artifact = "11111111-1111-1111-1111-111111111111"
	sha := strings.Repeat("a", 64)
	stream := chatstream.ClientArgv(browserbridge.ChatClientLaunchCommand, client, config, "person", true, false)
	upload := []string{client, "artifact", "upload", "--config", config, "--channel", "#space", "--name", "paste-1.png", "--stdin", "--stage",
		"--expect-bytes", "6", "--expect-sha256", sha, "--report-failure"}
	download := []string{browserbridge.RelayCommand, config, artifact, "6", sha}
	for _, tc := range []struct {
		argv []string
		want vmwire.ChatClientRequest
	}{
		{[]string{client, "features"}, vmwire.ChatClientRequest{Operation: vmwire.ChatClientFeatures}},
		{stream, vmwire.ChatClientRequest{Operation: vmwire.ChatClientStream, Nick: "person", TakeOver: true}},
		{upload, vmwire.ChatClientRequest{Operation: vmwire.ChatClientUpload, Channel: "#space", Name: "paste-1.png", Stage: true, Bytes: new(int64(6)), SHA256: sha}},
		{[]string{browserbridge.RelayCommand, config, artifact, "0", sha, "--report-unavailable"}, vmwire.ChatClientRequest{Operation: vmwire.ChatClientExportDownload, Artifact: artifact, Bytes: new(int64(0)), SHA256: sha}},
		{download, vmwire.ChatClientRequest{Operation: vmwire.ChatClientDownload, Artifact: artifact, Bytes: new(int64(6)), SHA256: sha}},
	} {
		got, err := chatServiceClientOperation(tc.argv)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("operation %s not preserved: %+v %v", tc.want.Operation, got, err)
		}
		got.DiskID, got.RoomID, got.LaunchID = strings.Repeat("1", 32), strings.Repeat("2", 32), strings.Repeat("3", 32)
		if err := got.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	other := slices.Clone(stream)
	other[0] = "/tmp/launcher"
	for _, count := range []string{"0", "+1", "01"} {
		bad := slices.Clone(upload)
		bad[12] = count
		if _, err := chatServiceClientOperation(bad); err == nil {
			t.Fatalf("accepted upload size %q", count)
		}
	}
	if _, err := chatServiceClientOperation(upload[:15]); err == nil {
		t.Fatal("accepted an upload without its failure report")
	}
	upload[10] = "--other"
	for _, count := range []string{"0", "+1", "01"} {
		bad := slices.Clone(download)
		bad[3] = count
		if _, err := chatServiceClientOperation(bad); err == nil {
			t.Fatalf("accepted preview size %q", count)
		}
	}
	if _, err := chatServiceClientOperation(append(slices.Clone(download), "--other")); err == nil {
		t.Fatal("accepted unknown download mode")
	}
	download[1] = "/tmp/credentials"
	for _, args := range [][]string{{client, "features", "--other"}, other, upload, download, {"sh", "-c", "echo"}} {
		if _, err := chatServiceClientOperation(args); err == nil {
			t.Fatal("noncanonical argv gained a guest operation")
		}
	}
}
