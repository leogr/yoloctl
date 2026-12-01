package controller

import "github.com/leogr/yoloctl/internal/layout"

// boxTargetMethods take one box as their first argument: box exec as
// BOX -- COMMAND, the others as their only argument.
var boxTargetMethods = map[string]bool{
	"box.start": true, "box.stop": true, "box.restart": true,
	"box.recreate": true, "box.destroy": true, "box.exec": true,
}

// RequestTarget is the box a request names, recorded at admission so the
// activity view can say what an operation was about before any scope exists.
// It is only that one validated name: never a further argument, a flag,
// payload text or a command.
func RequestTarget(req Request) string {
	if !boxTargetMethods[req.Method] || len(req.Args) == 0 {
		return ""
	}
	if req.Method != "box.exec" && len(req.Args) != 1 {
		return ""
	}
	if layout.ValidateName("agentbox", req.Args[0]) != nil {
		return ""
	}
	return req.Args[0]
}
