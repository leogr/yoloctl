package chatui

import (
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
)

// A linked picture gets a preview chip after the message's posted files.
// Its ordinal counts all references, keeping later admissions from moving
// a shown picture. Each Show is an explicit read of its own source.

// canShowPictures reports whether this pane can show previews at all: the
// host supports them, the profile is truecolor, and the pane is connected
// and may send to its channel.
func (m *Model) canShowPictures() bool {
	return m.canShowPicturesIn(m.channelView)
}

func (m *Model) canShowPicturesIn(v *channelView) bool {
	return m.opts.PreviewImage != nil && m.previewCap.Supported && m.trueColor && m.connected && m.canSendIn(v)
}

// imagePolicy classifies posted locators by the joined source, and local
// paths against the default navigation root. Web addresses stay links.
func (m *Model) imagePolicy(msg *Message, text string, show bool) markdownview.ImagePolicy {
	return m.imagePolicyWithLinks(msg, text, show, m.linkPolicy(messageKey(*msg), text))
}

func (m *Model) imagePolicyWithLinks(msg *Message, text string, show bool, links markdownview.LinkPolicy) markdownview.ImagePolicy {
	key := messageKey(*msg)
	if links == nil && m.opts.RoomID == "" && !strings.Contains(text, markdownview.ArtifactPrefix) {
		return nil
	}
	base := len(previewArtifacts(msg))
	return func(p markdownview.Picture) (markdownview.Action, bool) {
		dest := p.Destination
		if a, ok := markdownview.ParseArtifactLocator(dest); ok {
			if links != nil && links(dest).Value == "" {
				return markdownview.Action{}, true
			}
			return m.postedPictureAction(a, key, base, p.N, p.InTable, show), true
		}
		if links == nil || strings.Contains(dest, "://") {
			return markdownview.Action{}, false
		}
		if p.InTable {
			return markdownview.Action{}, true
		}
		a := links(dest)
		switch {
		case a.Kind == markdownview.IntentLocalFile && show:
			kind := markdownview.IntentLocalFile
			if pv := m.previewOf(key, base+p.N); pv != nil && pv.token != "" {
				kind = markdownview.IntentImage
			}
			return markdownview.Action{Kind: kind, Value: dest, Extra: strconv.Itoa(p.N)}, true
		case a.Kind == markdownview.IntentNone && a.Value != "":
			if m.opts.FileSearch == nil {
				a.Extra = "picture" // pending default-root admission
			}
			return a, true
		}
		return markdownview.Action{}, true
	}
}

// shownPictureMarks names msg's shown linked pictures, for the body cache:
// a shown one draws its caption without Show.
func (m *Model) shownPictureMarks(msg *Message) string {
	key, base := messageKey(*msg), len(previewArtifacts(msg))
	var b strings.Builder
	for _, p := range m.previews {
		if p.key == key && p.chip >= base && p.token != "" {
			b.WriteString(strconv.Itoa(p.chip) + ",")
		}
	}
	return b.String()
}

// linkedPictureChips gives each Show or shown caption a chip action and
// records its destination for click and keyboard dispatch.
func (m *Model) linkedPictureChips(lines []displayLine, msg *Message, key string) []displayLine {
	base := len(previewArtifacts(msg))
	dests := map[int]string{}
	for i := range lines {
		for j := range lines[i].Pieces {
			a := lines[i].Pieces[j].Act
			if a.Kind != markdownview.IntentImage {
				continue
			}
			if n, err := strconv.Atoi(a.Extra); err == nil && n >= 0 {
				lines[i].Pieces[j].Act = chipAction(msg.ID, base+n)
				dests[n] = a.Value
			}
		}
	}
	if len(dests) == 0 {
		delete(m.pictureLinks, key)
		return lines
	}
	if m.pictureLinks == nil {
		m.pictureLinks = map[string]map[int]string{}
	}
	m.pictureLinks[key] = dests
	return lines
}

func (m *Model) pictureDestination(msg *Message, k int) string {
	return m.pictureLinks[messageKey(*msg)][k-len(previewArtifacts(msg))]
}

// localPicture is the admitted file of msg's picture chip k, when k is one.
func (m *Model) localPicture(msg *Message, k int) (target filelink.Target, caption string, ok bool) {
	key := messageKey(*msg)
	dest := m.pictureDestination(msg, k)
	if dest == "" {
		return filelink.Target{}, "", false
	}
	t, admitted := m.fileLinks[linkCacheKey{m.name, key, msg.Text}][dest]
	if !admitted {
		return filelink.Target{}, "", false
	}
	return t, "▣ " + path.Base(dest), true
}

// previewChips are msg's chips that may show a picture, in order: its
// posted files, then the pictures it links to that offer Show.
func (m *Model) previewChips(msg *Message) []int {
	n := len(previewArtifacts(msg))
	out := make([]int, 0, n)
	for k := range n {
		out = append(out, k)
	}
	for _, j := range slices.Sorted(maps.Keys(m.pictureLinks[messageKey(*msg)])) {
		out = append(out, n+j)
	}
	return out
}
