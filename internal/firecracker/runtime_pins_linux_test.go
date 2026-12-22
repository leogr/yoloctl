//go:build linux && amd64

package firecracker

import (
	"encoding/json"
	"testing"

	"github.com/leogr/yoloctl/assets"
)

// Ubuntu's archive removes superseded security updates. Launchpad retains
// these exact package versions, whose contents remain pinned by SHA-256.
func TestRecipePinsUpdatedUbuntuPackages(t *testing.T) {
	raw, err := assets.VMImageRecipe.ReadFile("vm/firecracker/runtime-pins.json")
	if err != nil {
		t.Fatal(err)
	}
	var pins map[string]imagePin
	if err := json.Unmarshal(raw, &pins); err != nil {
		t.Fatal(err)
	}
	const launchpad = "https://launchpad.net/ubuntu/+archive/primary/+files/"
	for name, want := range map[string]imagePin{
		"sudo.deb": {
			URL:    launchpad + "sudo_1.9.15p5-3ubuntu5.24.04.4_amd64.deb",
			SHA256: "deaf622cdfa623d3efca7b797e38ceae461769b2ec427e8ecd8e6c0fcb745f3c",
		},
		"libglib2.0-0t64.deb": {
			URL:    launchpad + "libglib2.0-0t64_2.80.0-6ubuntu3.9_amd64.deb",
			SHA256: "a66ef54888a18e20b55dd3988177f6029caa81dc16198c043a715500b62cf06f",
		},
		"socat.deb": {
			URL:    launchpad + "socat_1.8.0.0-4ubuntu0.1_amd64.deb",
			SHA256: "46e854289b6b1c97e28be5d9293bea61e8633d00d6a65d9513f019c7232696fe",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := pins[name]; got != want {
				t.Fatalf("pin = %+v, want %+v", got, want)
			}
		})
	}
}
