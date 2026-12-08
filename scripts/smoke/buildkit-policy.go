//go:build ignore

// Buildkit-policy checks, on the host, the BuildKit configuration a space VM
// printed, so the VM needs no TOML parser. The first line of stdin is the VM
// root filesystem's total blocks and block size (stat -f -c '%b %S' /); the
// rest is /etc/buildkit/buildkitd.toml. Each value is compared as the type
// TOML gives it.
//
//	go run scripts/smoke/buildkit-policy.go < printed
package main

import (
	"bufio"
	"fmt"
	"io"
	"os"

	"github.com/pelletier/go-toml/v2"
)

func main() {
	in := bufio.NewReader(os.Stdin)
	var blocks, blockSize int64
	if _, err := fmt.Fscanf(in, "%d %d\n", &blocks, &blockSize); err != nil {
		fail("root filesystem size: %v", err)
	}
	size := blocks * blockSize
	raw, err := io.ReadAll(in)
	if err != nil {
		fail("%v", err)
	}
	var cfg map[string]any
	if err := toml.Unmarshal(raw, &cfg); err != nil {
		fail("buildkitd.toml: %v", err)
	}
	worker, _ := cfg["worker"].(map[string]any)
	w, _ := worker["containerd"].(map[string]any)
	policies, _ := w["gcpolicy"].([]any)
	ok := w["gc"] == true && w["enabled"] == true && w["namespace"] == "default" && len(policies) == 1
	if ok {
		p, _ := policies[0].(map[string]any)
		ok = p["all"] == true && p["maxUsedSpace"] == min(4<<30, size/10) &&
			p["minFreeSpace"] == size/5 && p["reservedSpace"] == min(256<<20, size/10)
	}
	if !ok {
		fail("unexpected BuildKit policy for a %d-byte root", size)
	}
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
