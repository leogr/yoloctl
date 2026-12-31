//go:build libkrun

package guestbinary

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestTrialInitCompanions(t *testing.T) {
	amd, arm := InitAMD64SHA256, InitARM64SHA256
	t.Cleanup(func() { InitAMD64SHA256, InitARM64SHA256 = amd, arm })
	dir := t.TempDir()
	self := filepath.Join(dir, "host")
	if err := os.WriteFile(self, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		arch    string
		machine elf.Machine
		pin     *string
	}{{"amd64", elf.EM_X86_64, &InitAMD64SHA256}, {"arm64", elf.EM_AARCH64, &InitARM64SHA256}} {
		path := filepath.Join(dir, "yoloctl-vm-init-linux-"+tc.arch)
		h := elf.Header64{Type: uint16(elf.ET_EXEC), Machine: uint16(tc.machine), Version: 1, Ehsize: 64, Phentsize: 56, Shentsize: 64}
		copy(h.Ident[:], "\x7fELF\x02\x01\x01")
		var b bytes.Buffer
		if err := binary.Write(&b, binary.LittleEndian, h); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b.Bytes(), 0755); err != nil {
			t.Fatal(err)
		}
		*tc.pin = ""
		if _, err := ResolveInitFor(self, tc.arch); err == nil {
			t.Fatal("accepted missing pin")
		}
		sum, err := SHA256File(path)
		if err != nil {
			t.Fatal(err)
		}
		*tc.pin = sum
		a, err := ResolveInitFor(self, tc.arch)
		if err != nil || a.Sum != sum || a.Dynamic {
			t.Fatalf("%s: %+v %v", tc.arch, a, err)
		}
	}
	InitARM64SHA256 = InitAMD64SHA256
	if _, err := ResolveInitFor(self, "arm64"); err == nil {
		t.Fatal("accepted other architecture's pin")
	}
	b, err := os.ReadFile(filepath.Join(dir, "yoloctl-vm-init-linux-amd64"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "yoloctl-vm-init-linux-arm64"), b, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveInitFor(self, "arm64"); err == nil {
		t.Fatal("accepted AMD64 in Arm slot")
	}
	if _, err := ResolveInitFor(self, "riscv64"); err == nil {
		t.Fatal("accepted unsupported guest")
	}
	if _, err := ResolveInit(self); err != nil {
		t.Fatal(err)
	}
}
