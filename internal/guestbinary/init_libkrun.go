//go:build libkrun

package guestbinary

import (
	"debug/elf"
	"fmt"
)

// Only the trial bundle links a second static Linux PID 1.
var InitARM64SHA256 string

// ResolveInitFor verifies the init for the selected guest, even when the
// image is being assembled on a different architecture.
func ResolveInitFor(self, arch string) (Artifact, error) {
	var machine elf.Machine
	var sum string
	switch arch {
	case "amd64":
		machine, sum = elf.EM_X86_64, InitAMD64SHA256
	case "arm64":
		machine, sum = elf.EM_AARCH64, InitARM64SHA256
	default:
		return Artifact{}, fmt.Errorf("unsupported Linux VM init architecture %q", arch)
	}
	if sum == "" {
		return Artifact{}, fmt.Errorf("no linked Linux/%s VM init, run make build-libkrun", arch)
	}
	return resolveInit(self, arch, machine, sum)
}
