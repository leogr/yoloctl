package controller

import (
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/modelcatalog"
)

type agyCapture struct {
	install modelcatalog.AgyInstall
	run     container.Run
}

// firstAgyReport is true once per run and installation. Every view of a box
// without a list asks, and a failed listing must not start again each time.
func (s *Server) firstAgyReport(capture agyCapture) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.agyAsked[capture.install.Box] == capture {
		return false
	}
	if s.agyAsked == nil {
		s.agyAsked = map[string]agyCapture{}
	}
	s.agyAsked[capture.install.Box] = capture
	return true
}
