package chatui

import (
	"fmt"
	"slices"
	"strings"
)

// ChannelModePreview describes the same verified access in CLI and Manage.
func ChannelModePreview(name string, closing bool, grants, joined, joinedNames, remaining []string) []string {
	names := func(list []string) string {
		if len(list) == 0 {
			return "none"
		}
		return strings.Join(list, ", ")
	}
	lines := []string{fmt.Sprintf("Current grants · %s. Joined without a grant · %s. Other unlisted readers · %s.",
		names(grants), names(joined), names(remaining))}
	if closing {
		return append(lines, fmt.Sprintf("Plain +i would evict %s. Closing this way gives %s lasting access. Other unlisted readers lose access, including those offline. Who joins or leaves before the close takes effect can change these lists.",
			names(joinedNames), names(joinedNames)))
	}
	return append(lines, fmt.Sprintf("Every room account will be able to read %s, including its retained history. Existing grants stay in place.", name))
}

func (m *Model) confirmChannelAccessMode(closing bool) {
	ms := m.overlay.manage
	s := ms.snap
	c := s.channel(ms.channel)
	if c == nil || c.Access == nil || c.Access.Unavailable != "" || c.AIRCID == "" {
		return
	}
	var granted, joined, joinedNames, remaining []string
	for id, name := range s.Readers {
		if c.Access.Grants[id] {
			granted = append(granted, name)
		} else if sessions := c.Access.Joined[id]; sessions != 0 {
			joinedNames = append(joinedNames, name)
			joined = append(joined, fmt.Sprintf("%s (%d sessions)", name, sessions))
		} else if c.Access.Mode == "open" {
			remaining = append(remaining, name)
		}
	}
	for _, names := range [][]string{granted, joined, joinedNames, remaining} {
		slices.Sort(names)
	}
	kind, title, action := ManageOpen, "Open "+c.Name+" to the room?", "Open to room"
	if closing {
		kind, title, action = ManageClose, "Close "+c.Name+" and keep joined accounts?", "Close and keep joined accounts"
	}
	m.confirmFixed(title, action, ChannelModePreview(c.Name, closing, granted, joined, joinedNames, remaining),
		ManageStep{Kind: kind, Channel: c.Name, ChannelID: c.ID, Room: s.Room, Generation: s.Generation})
}
