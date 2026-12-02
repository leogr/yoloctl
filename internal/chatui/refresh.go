package chatui

// CatalogRead identifies a local host read and its originating stream link.
// Sequence orders equal-generation reads too; neither field grants authority.
type CatalogRead struct{ Link, Sequence uint64 }

// CatalogHint asks this link to refresh after a newer desired generation was
// observed. Only a driver-validated catalog changes the view.
type CatalogHint struct {
	RoomID           string
	Link, Generation uint64
}

type RefreshLinkMsg struct{ Link uint64 }
type RefreshResultMsg struct {
	Read    CatalogRead
	Err     error
	Refused bool // driver validation has a separate once-per-run diagnostic
	// Expired: the read's own wait ran out on a live link. The view warns
	// that its details may be stale; the periodic read retries.
	Expired bool
}

// refreshExpiredText is the notice for an expired read; its cause goes to
// the host log, not the footer.
const refreshExpiredText = "Channel and identity details may be out of date. Will retry."

type noticeOwner uint8

const (
	noticeGeneric noticeOwner = iota
	noticeRefresh
	noticeJoin
	noticeStopped
)

type refreshState struct {
	link, outcome, accepted uint64
	failing, refused        bool
	// warned: the failure run has shown only the expiry warning, which a
	// real failure still replaces.
	warned bool
}

func (m *Model) clearNotice() {
	m.notice = ""
	m.noticeOwner, m.noticeRead = noticeGeneric, CatalogRead{}
	m.quitArmed = false // a dismissed quit warning no longer stands
	m.noticeSeq++
}

func (m *Model) refreshLink(link uint64) bool {
	if link == 0 || link < m.refresh.link {
		return false
	}
	if link > m.refresh.link {
		m.refresh = refreshState{link: link}
	}
	return true
}

func (m *Model) refreshResult(msg RefreshResultMsg) {
	r := msg.Read
	if msg.Err == nil || !m.refreshLink(r.Link) || r.Sequence == 0 || r.Sequence < m.refresh.outcome || r.Sequence <= m.refresh.accepted {
		return
	}
	m.refresh.outcome = r.Sequence
	level, text := levelError, msg.Err.Error()
	if msg.Refused {
		if m.refresh.refused {
			return
		}
		m.refresh.refused = true
	} else {
		// One notice per failure run; a real failure after the warning
		// replaces it, the warning never replaces an error or a refusal.
		if m.refresh.failing && (msg.Expired || !m.refresh.warned) || msg.Expired && m.refresh.refused {
			return
		}
		m.refresh.failing, m.refresh.warned = true, msg.Expired
		if msg.Expired {
			level, text = levelWarn, refreshExpiredText
		}
	}
	m.say(level, text)
	m.noticeOwner, m.noticeRead = noticeRefresh, r
}

// Called only after the view's catalog-generation check, not on RPC success
// or queue admission. An unrelated accepted catalog has no read identity.
func (m *Model) refreshAccepted(r CatalogRead) {
	if !m.refreshLink(r.Link) || r.Sequence == 0 || r.Sequence < m.refresh.outcome {
		return
	}
	m.refresh.outcome, m.refresh.accepted = r.Sequence, r.Sequence
	m.refresh.failing, m.refresh.refused, m.refresh.warned = false, false, false
	if m.noticeOwner == noticeRefresh && (m.noticeRead.Link < r.Link || m.noticeRead.Link == r.Link && m.noticeRead.Sequence <= r.Sequence) {
		m.clearNotice()
	}
}
