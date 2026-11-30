package chatui

import (
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/leogr/yoloctl/internal/markdownview"
)

// Pictures a message links to, ![alt](docs/img/flow.png), in the space's
// workdir as chat links are: an admitted one reads "▣ alt [Show]" and its
// Show is one more preview chip of the message, after its posted files, so
// it is placed, limited, resized and released as a posted image is. A
// picture's chip is its reference's place among the message's picture
// references (markdownview.Picture.N), whatever is admitted, so a later
// admission never renumbers a shown one. While shown, the caption stays
// (it hides the picture) and Show goes, as a posted image's chip does. The
// host reads it inside this pane's navigation context, afresh at each Show.
// It is never shown by itself.

// canShowPictures reports whether this pane can show previews at all: the
// host supports them, the profile is truecolor, and the pane is connected
// and may send to its channel.
func (m *Model) canShowPictures() bool {
	return m.opts.PreviewImage != nil && m.previewCap.Supported && m.trueColor && m.connected && m.canSend()
}

// imagePolicy classifies msg's picture references: a web address stays a
// link, a shown picture keeps its caption, an admitted local file offers
// Show where previews apply (show), one not yet checked is admitted as a
// link would be, and any other is the caption alone. Without local
// navigation pictures stay links.
func (m *Model) imagePolicy(msg *Message, text string, show bool) markdownview.ImagePolicy {
	key := messageKey(*msg)
	links := m.linkPolicy(key, text)
	if links == nil {
		return nil
	}
	base := len(previewArtifacts(msg))
	return func(p markdownview.Picture) (markdownview.Action, bool) {
		dest := p.Destination
		if strings.Contains(dest, "://") {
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

// localPictureChips makes each picture action of msg (its Show, or the
// caption of a shown one) its preview chip after the posted files, numbered
// by its reference, and records the admitted destinations.
func (m *Model) localPictureChips(lines []displayLine, msg *Message, key string) []displayLine {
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
		delete(m.localPictures, key)
		return lines
	}
	if m.localPictures == nil {
		m.localPictures = map[string]map[int]string{}
	}
	m.localPictures[key] = dests
	return lines
}

// localPicture is the admitted file of msg's picture chip k, when k is one.
func (m *Model) localPicture(msg *Message, k int) (file, caption string, ok bool) {
	key := messageKey(*msg)
	dest, ok := m.localPictures[key][k-len(previewArtifacts(msg))]
	if !ok {
		return "", "", false
	}
	t, admitted := m.fileLinks[linkCacheKey{m.name, key, msg.Text}][dest]
	if !admitted {
		return "", "", false
	}
	return t.Path, "▣ " + path.Base(dest), true
}

// previewChips are msg's chips that may show a picture, in order: its
// posted files, then the pictures it links to that offer Show.
func (m *Model) previewChips(msg *Message) []int {
	n := len(previewArtifacts(msg))
	out := make([]int, 0, n)
	for k := range n {
		out = append(out, k)
	}
	for _, j := range slices.Sorted(maps.Keys(m.localPictures[messageKey(*msg)])) {
		out = append(out, n+j)
	}
	return out
}
