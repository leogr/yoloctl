package browserbridge

import (
	"encoding/json"
	"testing"
	"testing/fstest"
)

func TestBrowserPairSelectsBothPeersForOneArchitecture(t *testing.T) {
	files := fstest.MapFS{}
	artifacts := map[string]artifact{}
	for arch, target := range map[string]string{"amd64": "x86_64-unknown-linux-musl", "arm64": "aarch64-unknown-linux-musl"} {
		bridge, shim := []byte("bridge for "+arch), []byte("shim for "+arch)
		files["embedded/"+arch+"/browser-bridge"] = &fstest.MapFile{Data: bridge}
		files["embedded/"+arch+"/open-url"] = &fstest.MapFile{Data: shim}
		artifacts[arch] = artifact{Target: target, Bridge: digest(bridge), Shim: digest(shim)}
	}
	record, err := json.Marshal(map[string]any{"compiler": "rustc 1.95.0", "artifacts": artifacts})
	if err != nil {
		t.Fatal(err)
	}
	for arch := range artifacts {
		files["embedded/"+arch+"/manifest.json"] = &fstest.MapFile{Data: record}
	}
	first, err := readPair(files, "amd64")
	if err != nil || string(first.shim) != "shim for amd64" || string(first.bridge) != "bridge for amd64" {
		t.Fatalf("amd64 selection: %q, %q, %v", first.shim, first.bridge, err)
	}
	second, err := readPair(files, "arm64")
	if err != nil || string(second.shim) != "shim for arm64" || string(second.bridge) != "bridge for arm64" || first.identity == second.identity {
		t.Fatalf("arm64 selection: %q, %q, %v", second.shim, second.bridge, err)
	}
	files["embedded/arm64/open-url"] = files["embedded/amd64/open-url"]
	if _, err := readPair(files, "arm64"); err == nil {
		t.Fatal("accepted a shim from the other architecture")
	}
}
