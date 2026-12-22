package termio

import (
	"testing"

	"github.com/charmbracelet/colorprofile"
)

func TestHostColorsRoundTrip(t *testing.T) {
	for _, p := range []colorprofile.Profile{colorprofile.NoTTY, colorprofile.ASCII, colorprofile.ANSI, colorprofile.ANSI256, colorprofile.TrueColor} {
		value := HostColors(p)
		got, ok := HostColorProfile(func(string) string { return value })
		reduced := p == colorprofile.ANSI || p == colorprofile.ASCII
		if ok != reduced || reduced && got != p {
			t.Fatalf("%v: value %q read back as %v, %v", p, value, got, ok)
		}
	}
}
