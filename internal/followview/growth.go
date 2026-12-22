package followview

import "bytes"

// A pane opens reading at the top. It follows the end only after sustained
// appends, and never against the person's reading choice.

// growth is one pane's evidence that its file grows by appends.
type growth struct {
	// held records a reading choice (scroll, Home, selection, a focused
	// control); only f or End clears it.
	held bool
	// auto marks following that detection started, not f or End.
	auto bool
	// polls counts the scheduled refreshes since the pane opened or
	// detection restarted; streak counts the latest consecutive appends.
	polls, streak int
	// endSeen records whether the last line was visible before the
	// streak's first append.
	endSeen bool
	// gap marks a failed read since the last good one: the next success
	// is compared with that read for rewrite evidence only.
	gap bool
	// fresh makes the next successful read the baseline of a restarted
	// opening: it counts nothing, as the first read does.
	fresh bool
}

type jump int

const (
	noJump jump = iota
	jumpEnd
	jumpTop
)

// pinned reports whether the view keeps the last line: following, with no
// jump on its way.
func (m *Model) pinned() bool { return m.following && m.jump == noJump }

// hold starts a jump to a window not loaded yet: the current page stays,
// placed by its anchor, until the destination's read arrives.
func (m *Model) hold(j jump) {
	m.captureAnchor()
	m.jump = j
}

// land shows the jump's destination, whose read has arrived.
func (m *Model) land() {
	if m.jump == jumpTop {
		m.anchor, m.top = 0, 0
	}
	m.jump = noJump
	if m.following {
		m.top = m.maxTop()
	}
}

type change int

const (
	unchanged change = iota
	appended
	// grownUnseen grew, but the two reads share no bytes to compare.
	grownUnseen
	rewritten
)

// classify compares two reads of the pinned name. An append is the same
// file, larger, whose earlier bytes still match where the two reads
// overlap: the whole old file through WholeBytes, else the 1 MiB windows.
// Reads with the same key hold the same bytes: only the file's identity and
// size are compared, never the window with itself.
func classify(prev Snapshot, prevData []byte, next Snapshot, nextData []byte) change {
	if prev.Device != next.Device || prev.Inode != next.Inode || next.Size < prev.Size {
		return rewritten
	}
	lo, hi := max(prev.Start, next.Start), min(prev.End, next.End)
	overlap := hi > lo
	if overlap && prev.Key != next.Key && !bytes.Equal(prevData[lo-prev.Start:hi-prev.Start], nextData[lo-next.Start:hi-next.Start]) {
		return rewritten
	}
	switch {
	case next.Size == prev.Size:
		return unchanged
	case overlap || prev.Size == 0:
		return appended
	}
	return grownUnseen
}

// endVisible reports whether the view shows the file's last line.
func (m *Model) endVisible() bool {
	if m.snapshot.Large && m.snapshot.End < m.snapshot.Size {
		return false
	}
	return m.view == nil || m.top >= m.maxTop()
}

// detectGrowth updates the evidence from one read before it is shown, and
// starts or restarts automatic following. reread asks for the window the
// new mode shows on a large file; withhold keeps this read unseen meanwhile.
func (m *Model) detectGrowth(msg resultMsg) (reread, withhold bool) {
	g := &m.growth
	if m.snapshot.Key == "" || g.fresh && msg.err != nil {
		return false, false // no baseline yet
	}
	if g.fresh {
		g.fresh = false
		return false, false // the restarted opening's baseline
	}
	if msg.scheduled {
		g.polls++
	}
	if msg.err != nil {
		g.streak, g.gap = 0, true
		return false, false
	}
	gap := g.gap
	g.gap = false
	c := classify(m.snapshot, m.raw, msg.snapshot, msg.raw)
	if c == rewritten {
		g.streak = 0
		if !g.auto {
			return false, false // a reader keeps the nearest position; f/End keeps the end
		}
		// Automatic following restarts detection at the top.
		*g = growth{}
		m.following = false
		m.query = Query{}
		if msg.snapshot.Large && msg.snapshot.Start > 0 {
			g.fresh = true
			m.hold(jumpTop)
			return true, true
		}
		m.jump = noJump
		m.anchor, m.top = 0, 0
		return false, false
	}
	if gap || !msg.scheduled {
		return false, false // never across a failure; a manual or navigation read never counts
	}
	if c != appended {
		g.streak = 0
		return false, false
	}
	if g.streak == 0 {
		g.endSeen = m.endVisible()
	}
	g.streak++
	opening := g.polls == g.streak // every scheduled refresh so far appended
	if g.streak < 2 || m.following || g.held || !opening && !g.endSeen {
		return false, false
	}
	g.auto = true
	m.following = true
	m.query.Tail = true
	if msg.snapshot.Large && msg.snapshot.End < msg.snapshot.Size {
		m.hold(jumpEnd)
		return true, false
	}
	return false, false
}
