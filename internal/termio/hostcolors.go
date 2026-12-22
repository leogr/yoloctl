package termio

import "github.com/charmbracelet/colorprofile"

// HostColorsEnv carries the host terminal's color depth to a TUI tab when
// the host draws fewer colors than the tab's embedded terminal advertises
// (xterm-256color). A tab that reads it draws for the host: a shade the host
// cannot show then takes a basic color instead of turning into black.
const HostColorsEnv = "YOLOCTL_TUI_HOST_COLORS"

// HostColors is the HostColorsEnv value for a host profile: "16" for the 16
// basic colors, "none" for a terminal without colors, and empty when the
// host shows 256 colors or more, or is not a terminal at all, so the tab's
// own detection stands.
func HostColors(p colorprofile.Profile) string {
	switch p {
	case colorprofile.ANSI:
		return "16"
	case colorprofile.ASCII:
		return "none"
	}
	return ""
}

// HostColorProfile reads HostColorsEnv: the host's profile and true when the
// TUI reported a reduced one.
func HostColorProfile(getenv func(string) string) (colorprofile.Profile, bool) {
	switch getenv(HostColorsEnv) {
	case "16":
		return colorprofile.ANSI, true
	case "none":
		return colorprofile.ASCII, true
	}
	return colorprofile.Unknown, false
}
