package markdownview

import tea "charm.land/bubbletea/v2"

// DiagramPan owns a drag from its press until release, even when the pointer
// leaves the canvas. A wheel nudge is consumed even at the image edge.
type DiagramPan struct {
	ID       string
	Dragging bool
	x, y     int
}

// Mouse takes the card and canvas under the pointer, if any. A click outside
// the focused card exits focus and remains available to the containing view.
func (p *DiagramPan) Mouse(message tea.MouseMsg, card string, canvas bool) (dx, dy int, handled bool) {
	if p.ID == "" {
		return 0, 0, false
	}
	mouse := message.Mouse()
	onCanvas := card == p.ID && canvas
	switch message.(type) {
	case tea.MouseClickMsg:
		if card != p.ID {
			*p = DiagramPan{}
		}
		if onCanvas && mouse.Button == tea.MouseLeft {
			p.Dragging, p.x, p.y = true, mouse.X, mouse.Y
			return 0, 0, true
		}
	case tea.MouseMotionMsg, tea.MouseReleaseMsg:
		if p.Dragging {
			dx, dy = p.x-mouse.X, p.y-mouse.Y
			p.x, p.y = mouse.X, mouse.Y
			if _, release := message.(tea.MouseReleaseMsg); release {
				p.Dragging = false
			}
			return dx, dy, true
		}
	case tea.MouseWheelMsg:
		if onCanvas {
			switch mouse.Button {
			case tea.MouseWheelUp:
				dy = -1
			case tea.MouseWheelDown:
				dy = 1
			case tea.MouseWheelLeft:
				dx = -1
			case tea.MouseWheelRight:
				dx = 1
			}
			if mouse.Mod&tea.ModShift != 0 && dy != 0 {
				dx, dy = dy, 0
			}
			return dx, dy, true
		}
	}
	return 0, 0, false
}

func DiagramNudge(key string) (dx, dy int, ok bool) {
	switch key {
	case "up":
		return 0, -1, true
	case "down":
		return 0, 1, true
	case "left":
		return -1, 0, true
	case "right":
		return 1, 0, true
	}
	return 0, 0, false
}
