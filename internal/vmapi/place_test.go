package vmapi

import (
	"strings"
	"testing"
)

func TestGuestPath(t *testing.T) {
	const code = "/mnt/host/3004ce93f7e4ecfceb48cfb03b184545" // the first 32 digits of /code's SHA-256
	shares := []string{"/code/lib", "/code", "/code/lib/deep", "/other", "/codex/"}
	for name, want := range map[string]string{
		"/code":              code,
		"/code/":             code,
		"/code/app/../b":     code + "/b",
		"/code/lib/x":        code + "/lib/x",
		"/code/lib/deep/x":   code + "/lib/deep/x",
		"/codex/y":           SharePlace("/codex") + "/y",
		"/other":             SharePlace("/other"),
		"/cod":               "",
		"/code/../elsewhere": "",
		"/":                  "",
	} {
		if got := GuestPath(shares, name); got != want {
			t.Errorf("%s lies at %q, want %q", name, got, want)
		}
	}
	// A share added around another one takes it along: the VM is then restarted.
	alone := GuestPath([]string{"/code/lib"}, "/code/lib/x")
	if alone != SharePlace("/code/lib")+"/x" || strings.HasPrefix(alone, code) {
		t.Errorf("alone it lies at %q", alone)
	}
	if got := GuestPath([]string{"/"}, "/etc/hosts"); got != SharePlace("/")+"/etc/hosts" {
		t.Errorf("in the whole computer: %q", got)
	}
}
