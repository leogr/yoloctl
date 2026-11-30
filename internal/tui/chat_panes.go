package tui

import (
	"sync"

	"github.com/leogr/yoloctl/internal/tui/term"
)

// chatPanes tracks processes on the model loop. Closed panes stay here until
// their drafts finish so a replacement in the same space can wait for them.
type chatPanes struct {
	sessions map[*term.Session]string
	sync.WaitGroup
}

func (p *chatPanes) draining(space string) []<-chan struct{} {
	var waits []<-chan struct{}
	for session, target := range p.sessions {
		select {
		case <-session.Done():
			delete(p.sessions, session)
		default:
			if target == space && session.ChatClosing() {
				waits = append(waits, session.Done())
			}
		}
	}
	return waits
}

func (p *chatPanes) track(session *term.Session, space string) {
	if p.sessions == nil {
		p.sessions = make(map[*term.Session]string)
	}
	p.sessions[session] = space
	p.Go(func() { <-session.Done() })
}
