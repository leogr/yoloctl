//go:build libkrun

package libkrun

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/vmapi"
)

const (
	fixtureDataUUID   = "11111111-1111-4111-8111-111111111111"
	fixtureSystemUUID = "22222222-2222-4222-8222-222222222222"
)

func TestLaunchFixture(t *testing.T) {
	want, err := os.ReadFile("testdata/launch.json")
	if err != nil {
		t.Fatal(err)
	}
	spec := vmapi.Spec{CPUs: 2, Memory: "4GiB", Mounts: make([]vmapi.Mount, 6)}
	spec.Mounts[0] = vmapi.Mount{Location: "/private/project", Writable: true}
	sockets := Sockets{Network: "/tmp/k/net", SSH: "/tmp/k/ssh", Forward: "/tmp/k/forward"}
	now := time.Unix(1700000000, 0)
	got, err := launchLine(spec, 1000, 1000, sockets, now, fixtureDataUUID, fixtureSystemUUID, "amd64", false)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("launch %q, err %v, want %q", got, err, want)
	}

	// A nested grant retains its own rights and position between its
	// parent and a writable child. Host folder names never travel on stdin.
	spec.Mounts = append(spec.Mounts[:1], vmapi.Mount{Location: "/private/project/docs"}, vmapi.Mount{Location: "/private/project/docs/work", Writable: true})
	// Give these disks different identities from the fixture.
	const data, system = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	raw, err := launchLine(spec, 501, 20, sockets, now, data, system, "arm64", true)
	if err != nil {
		t.Fatal(err)
	}
	var line Launch
	if err := json.Unmarshal(raw, &line); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(line.Cmdline, " yoloctl.data_uuid="+data+" yoloctl.system_uuid="+system+" ") {
		t.Fatalf("arm64 disk identities in %q", line.Cmdline)
	}
	if !line.RefuseSharedFileMemory || len(line.Shares) != 3 ||
		line.Shares[1] != (LaunchShare{"share1", 9, true}) || line.Shares[2] != (LaunchShare{"share2", 10, false}) ||
		!strings.HasPrefix(line.Cmdline, "console=hvc0 ") || !strings.HasSuffix(line.Cmdline, " transparent_hugepage=madvise") ||
		bytes.Contains(raw, []byte("/private/project")) {
		t.Fatalf("arm64 nested launch %s", raw)
	}
}

func TestLaunchRejectsInvalidInputs(t *testing.T) {
	spec := vmapi.Spec{CPUs: 2, Memory: "1GiB"}
	sockets := Sockets{Network: "/n", SSH: "/s", Forward: "/f"}
	for _, bad := range []vmapi.Spec{
		{CPUs: 256, Memory: spec.Memory}, {CPUs: 0, Memory: spec.Memory},
		{CPUs: 1, Memory: "1025KiB"}, {CPUs: 1, Memory: "4194304GiB"},
	} {
		if _, err := LaunchLine(bad, 1, 1, sockets, time.Now(), fixtureDataUUID, fixtureSystemUUID, false); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	for _, path := range []string{"", "rel", "/n", "/tmp/../s", "/s\x00", "/\xff", "/" + strings.Repeat("x", 108)} {
		bad := sockets
		bad.SSH = path
		if _, err := LaunchLine(spec, 1, 1, bad, time.Now(), fixtureDataUUID, fixtureSystemUUID, false); err == nil {
			t.Errorf("accepted socket %q", path)
		}
	}
}
