package chatstream

import "strings"

func (d *driver) beginListenerRoster() {
	d.invalidateListeners()
	if d.listener {
		d.listenerBootstrap = make(map[string]Member)
	}
}

func (d *driver) invalidateListeners() {
	d.listenerNames, d.listenerComplete, d.listenerBootstrap = false, false, nil
	for key, m := range d.roster {
		m.Listener = ""
		d.roster[key] = m
	}
}

func (d *driver) resetRoster() {
	d.roster, d.names = make(map[string]Member), nil
	d.invalidateListeners()
}

func (d *driver) removeListenerCandidate(key, account string) {
	if report, ok := d.listenerBootstrap[key]; ok && report.Account == account {
		delete(d.listenerBootstrap, key)
	}
}

// AIRC sends the same authenticated, channel-less frame for a live transition
// and for a positive JOIN snapshot. WHO binds a buffered report to the
// member's account without making NAMES look like availability evidence.
func (d *driver) listenerEvent(r record, nick, account string) bool {
	if !d.listener || len(r.Params) != 1 || r.Tags["batch"] != "" ||
		!validReference(nick, 64) || !validReference(account, 64) ||
		r.Prefix != nick+"!"+account+"@airc" ||
		(r.Params[0] != "on" && r.Params[0] != "off") {
		return false
	}
	key := strings.ToLower(nick)
	value := r.Params[0]
	if m, ok := d.roster[key]; ok && m.Account != "" {
		if m.Account != account {
			return false
		}
		d.removeListenerCandidate(key, account)
		if m.Listener == value {
			return false
		}
		m.Listener = value
		d.roster[key] = m
		return true
	}
	if _, exists := d.listenerBootstrap[key]; exists || d.listenerBootstrap != nil && len(d.listenerBootstrap) < maxRoster {
		d.listenerBootstrap[key] = Member{Account: account, Listener: value}
	}
	return false
}
