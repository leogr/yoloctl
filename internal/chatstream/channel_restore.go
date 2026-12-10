package chatstream

import (
	"fmt"
	"slices"

	"github.com/leogr/yoloctl/internal/managedchat"
)

func (d *channelDriver) selectRestore(h Header) {
	if d.joinedPreference == nil {
		return // export and other transient clients
	}
	ids, err := d.joinedPreference(h)
	if err != nil {
		d.emit(Event{Kind: "restore-error", Err: err})
		return
	}
	if ids == nil {
		d.restoreIDs, d.restoreSeed = []string{h.Channels[0].ID}, true
	} else {
		d.restoreIDs = slices.Clone(ids)
	}
}

func (d *channelDriver) joinNext() error {
	if len(d.restoreIDs) == 0 || d.control != nil || d.setupPending() || d.pendingSend() {
		return nil
	}
	for len(d.restoreIDs) > 0 {
		id := d.restoreIDs[0]
		d.restoreIDs = d.restoreIDs[1:]
		i := slices.IndexFunc(d.catalog.Channels, func(entry managedchat.Channel) bool {
			return entry.ID == id
		})
		if i < 0 {
			continue
		}
		name := d.catalog.Channels[i].Name
		channel := d.channels[name]
		if channel == nil || channel.id != id || channel.membership != "left" || channel.deleted || channel.archived {
			continue
		}
		d.restoreSerial++
		return d.action(Action{Kind: "join", Channel: name, ID: fmt.Sprintf("restore-%d", d.restoreSerial), startup: true, seed: d.restoreSeed})
	}
	return nil
}
