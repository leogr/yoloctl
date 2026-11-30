package term

import (
	"os"

	"github.com/leogr/yoloctl/internal/termio"
)

// ChatClosing reports whether Close has asked a native chat to drain.
func (s *Session) ChatClosing() bool {
	select {
	case <-s.chatClosing:
		return true
	default:
		return false
	}
}

func (s *Session) startChatView(view *os.File, predecessors []<-chan struct{}) {
	defer func() { _ = view.Close() }()
	for _, done := range predecessors {
		select {
		case <-done:
		case <-s.chatClosing:
			return
		case <-s.exited:
			return
		}
	}
	select {
	case <-s.chatClosing:
		return
	default:
	}
	if err := termio.AllowChatStart(view); err != nil {
		return
	}
	// Keep the close observable even if the child has yet to subscribe to SIGUSR1.
	select {
	case <-s.chatClosing:
	case <-s.exited:
	}
}
