package nativerelease

import "testing"

func TestReleaseArchitectures(t *testing.T) {
	r, err := Lookup("antigravity")
	if err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		if _, err := r.ManifestURL(arch); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.ManifestURL("386"); err == nil {
		t.Fatal("unsupported architecture accepted")
	}
	if _, err := Lookup("arbitrary-command"); err == nil {
		t.Fatal("unknown native updater accepted")
	}
}
