package tui

// smokeOpenerBuild is true only in a binary built with the smokeopener tag
// (opener_smoke.go), whose host opener never runs a desktop program. Normal
// and release builds never set it.
var smokeOpenerBuild bool
