package chatui

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/markdownview"
)

const (
	pictureRoom    = "11000000000000000000000000000001"
	pictureHere    = "11000000000000000000000000000002"
	pictureThere   = "11000000000000000000000000000003"
	picturePost    = "00000000-0000-4000-8000-000000000011"
	pictureRef     = "00000000-0000-4000-8000-000000000012"
	pictureWrong   = "00000000-0000-4000-8000-000000000013"
	pictureFile    = "00000000-0000-4000-8000-000000000014"
	pictureChannel = "#build"
)

var pictureLocator = markdownview.ArtifactLocator{Room: pictureRoom, Channel: pictureThere, Message: picturePost, Artifact: pictureFile}

func postedPictureModel(t *testing.T) (*Model, *previewHost, *[]HistoryRequest) {
	t.Helper()
	m, host := previewModel(t)
	m.opts.PreviewLimit = 3
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
	m.Update(CatalogMsg{RoomID: pictureRoom, Generation: 1, Default: "#space", Channels: []ChannelInfo{
		{Name: "#space", ID: pictureHere}, {Name: pictureChannel, ID: pictureThere},
	}})
	m.Update(MembershipMsg{Channel: "#space", State: "joined"})
	m.Update(MembershipMsg{Channel: pictureChannel, State: "joined"})
	var lookups []HistoryRequest
	m.opts.LookupReference = func(r HistoryRequest) tea.Cmd {
		lookups = append(lookups, r)
		return nil
	}
	return m, host, &lookups
}

func picturePublication() Message {
	return Message{ID: picturePost, Channel: pictureChannel, ChannelID: pictureThere, RoomID: pictureRoom,
		Delivery: Confirmed, Nick: "sender", Text: "original publication",
		Attachments: []AttachmentRef{{ArtifactRef: ArtifactRef{ID: pictureFile, Name: "flow.png", Bytes: 101, SHA256: strings.Repeat("a", 64)}}}}
}

func addPictureReference(m *Model, text string) {
	m.Update(IncomingMsg{Message: Message{ID: pictureRef, Channel: "#space", RoomID: pictureRoom, ChannelID: pictureHere, Nick: "peer", Text: text}})
}

func clickPostedPicture(t *testing.T, m *Model, chip int) {
	t.Helper()
	m.View()
	for i, row := range m.lastTranscript {
		if isPreviewRow(row) {
			continue
		}
		x := m.layout.transcriptX
		for _, r := range row.runs {
			if r.Act == chipAction(pictureRef, chip) {
				clickCell(m, [2]int{x, i - m.scroll + m.layout.bodyTop})
				return
			}
			x += m.widthMethod.StringWidth(r.Text)
		}
	}
	t.Fatalf("no rendered picture action %d:\n%s", chip, view(m))
}

func TestPostedPictureCopiesVerifiedMarkdown(t *testing.T) {
	m, host, lookups := postedPictureModel(t)
	var copied []string
	m.opts.Copy = func(text string) tea.Cmd { copied = append(copied, text); return nil }
	m.opts.Clipboard = "on"
	m.switchTo(pictureChannel)
	m.Update(IncomingMsg{Message: picturePublication()})
	m.selected = len(m.messages) - 1
	id := "copy-markdown-image:" + pictureFile
	if !slices.Contains(previewActions(m), id+":Copy Markdown image") {
		t.Fatal(previewActions(m))
	}
	m.runAction(id)
	want := "![flow.png](" + pictureLocator.String() + ")"
	if !slices.Equal(copied, []string{want}) || len(host.requests) != 0 || len(*lookups) != 0 {
		t.Fatalf("clipboard %q, previews %v, lookups %v", copied, host.requests, *lookups)
	}
	m.opts.Clipboard = "off"
	m.runAction(id)
	m.opts.Clipboard = "on"
	msg := m.selectedMessage()
	msg.RoomID = pictureHere
	m.runAction(id) // an old publication retained across a room change
	msg.RoomID = pictureRoom
	msg.Delivery = Pending
	m.runAction(id)
	msg.Delivery, msg.Attachments, msg.Text = Confirmed, nil, want // forged text, no reserved tags
	m.runAction(id)
	if len(copied) != 1 || slices.Contains(previewActions(m), id+":Copy Markdown image") {
		t.Fatalf("copy accepted unverified metadata: %v", copied)
	}
}

func TestPostedPictureCopiesOwnImageAfterVerifiedEcho(t *testing.T) {
	m, sends, host := stagedModel(t)
	m.Update(CatalogMsg{RoomID: pictureRoom, Generation: 1, Default: "#space",
		Channels: []ChannelInfo{{Name: "#space", ID: pictureHere}}})
	m.Update(MembershipMsg{Channel: "#space", State: "joined"})
	m.opts.Clipboard = "on"
	var copied []string
	m.opts.Copy = func(text string) tea.Cmd {
		copied = append(copied, text)
		return nil
	}
	pasteImg(t, m, host, "data")
	press(m, tea.KeyEnter, 0)
	stagedOK(m, host, pictureFile)
	if len(*sends) != 1 {
		t.Fatal("expected one outgoing message")
	}
	out := (*sends)[0]
	m.selected = len(m.messages) - 1
	pub := *m.selectedMessage()
	pub.ID, pub.RoomID, pub.ChannelID = picturePost, pictureRoom, pictureHere
	pub.Account, pub.Delivery = m.opts.Account, Confirmed
	pub.Attachments = slices.Clone(pub.Attachments)
	pub.Attachments[0].Name = "published.png"
	id := "copy-markdown-image:" + pictureFile

	m.Update(DeliveryMsg{ID: out.ID, Channel: "#space", MessageID: picturePost, State: Confirmed})
	m.runAction(id)
	if len(copied) != 0 || slices.Contains(previewActions(m), id+":Copy Markdown image") {
		t.Fatal("a receipt alone exposed Copy Markdown image")
	}
	m.Update(IncomingMsg{Message: pub})
	if !slices.Contains(previewActions(m), id+":Copy Markdown image") {
		t.Fatalf("verified echo did not enable the copy action: %v", previewActions(m))
	}
	m.runAction(id)
	locator := pictureLocator
	locator.Channel = pictureHere
	want := "![published.png](" + locator.String() + ")"
	if !slices.Equal(copied, []string{want}) {
		t.Fatalf("clipboard = %q, want %q from the verified echo", copied, want)
	}
}

func TestPostedPictureShowAfterAttachmentFallback(t *testing.T) {
	for name, prefix := range map[string]string{
		"ordinary prose": "ordinary [Image #1]\n\n",
		"table cell":     "| evidence | result |\n|---|---|\n| [Image #1] | pass |\n\n",
		"HTML comment":   "<!-- [Image #1] -->\n\n",
	} {
		t.Run(name, func(t *testing.T) {
			m, host, lookups := postedPictureModel(t)
			m.Update(IncomingMsg{Message: picturePublication()})
			msg := attachmentMessage(pictureRef, prefix+"![reference]("+pictureLocator.String()+")", "one.png")
			msg.Channel = "#space"
			msg.Attachments[0].SHA256 = strings.Repeat("b", 64)
			noAutoPreviews(m, &msg)
			m.Update(IncomingMsg{Message: msg})
			m.View()
			for i, row := range m.lastTranscript {
				if row.key != messageKey(msg) {
					continue
				}
				x := m.layout.transcriptX
				for _, run := range row.runs {
					if at := strings.Index(run.Text, "[Show]"); at >= 0 {
						x += m.widthMethod.StringWidth(run.Text[:at]) + 1
						clickCell(m, [2]int{x, i - m.scroll + m.layout.bodyTop})
						if len(host.requests) != 1 || host.requests[0].Posted == nil ||
							*host.requests[0].Posted != pictureLocator || len(*lookups) != 0 {
							t.Fatalf("clicked painted Show: action %+v, reads %+v, lookups %v", run.Act, host.requests, *lookups)
						}
						return
					}
					x += m.widthMethod.StringWidth(run.Text)
				}
			}
			t.Fatal("Show missing from rendered message")
		})
	}
}

func TestPostedPictureCanRetryAfterRefusedHistory(t *testing.T) {
	m, host, lookups := postedPictureModel(t)
	addPictureReference(m, "![picture]("+pictureLocator.String()+")")
	clickPostedPicture(t, m, 0)
	if len(*lookups) != 1 {
		t.Fatal(*lookups)
	}
	m.Update(ReferenceLookupMsg{ID: (*lookups)[0].ID, Channel: pictureChannel,
		Err: errors.New("history request was not sent: membership, continuity or another page is pending")})
	m.Update(IncomingMsg{Message: picturePublication()})
	if len(host.requests) != 0 || len(*lookups) != 1 {
		t.Fatal("history refusal or later arrival caused an automatic read")
	}
	clickPostedPicture(t, m, 0)
	if len(host.requests) != 1 || host.requests[0].Posted == nil ||
		*host.requests[0].Posted != pictureLocator || len(*lookups) != 1 {
		t.Fatalf("explicit retry: reads %v, lookups %v", host.requests, *lookups)
	}
}

func TestPostedPictureRefitsOneAtATime(t *testing.T) {
	for _, count := range []int{1, 2} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			m, host, _ := postedPictureModel(t)
			m.Update(IncomingMsg{Message: picturePublication()})
			addPictureReference(m, "![first]("+pictureLocator.String()+")\n\n![second]("+pictureLocator.String()+")")
			key := messageKey(Message{ID: pictureRef})
			ready := func(req PreviewRequest) {
				m.Update(PreviewReadyMsg{Request: req.Request, Generation: req.Generation,
					Token: strconv.FormatUint(req.Request, 10), ID: uint32(req.Request), Cols: req.Cols, Rows: 1})
			}
			var oldTokens []string
			for chip := range count {
				clickPostedPicture(t, m, chip)
				if len(host.requests) != chip+1 {
					t.Fatalf("opening %d produced %d requests", chip, len(host.requests))
				}
				ready(host.requests[chip])
				p := m.previewOf(key, chip)
				if p == nil || p.token == "" {
					t.Fatalf("occurrence %d was not shown before resize", chip)
				}
				oldTokens = append(oldTokens, p.token)
			}

			m.Update(tea.WindowSizeMsg{Width: 35, Height: 30})
			for chip := range count {
				next := count + chip
				if len(host.requests) != next+1 {
					t.Fatalf("refitting %d: got %d requests, want %d; each reply must precede the next read", chip, len(host.requests), next+1)
				}
				ready(host.requests[next])
			}
			if len(host.requests) != 2*count || !slices.Equal(host.released, oldTokens) {
				t.Fatalf("got %d requests, released %v, want %d requests and releases %v", len(host.requests), host.released, 2*count, oldTokens)
			}
			for chip := range count {
				if p := m.previewOf(key, chip); p == nil || p.token == "" || p.cols != m.previewWidth() {
					t.Fatalf("occurrence %d did not refit: %+v, want %d columns", chip, p, m.previewWidth())
				}
			}
		})
	}
}

func TestPostedPictureRefitWaitsForHiddenRead(t *testing.T) {
	for _, outcome := range []string{"ready", "error"} {
		t.Run(outcome, func(t *testing.T) {
			m, host, _ := postedPictureModel(t)
			m.Update(IncomingMsg{Message: picturePublication()})
			addPictureReference(m, "![first]("+pictureLocator.String()+")\n\n![second]("+pictureLocator.String()+")")
			key := messageKey(Message{ID: pictureRef})
			ready := func(req PreviewRequest, token string) {
				m.Update(PreviewReadyMsg{Request: req.Request, Generation: req.Generation,
					Token: token, ID: uint32(req.Request), Cols: req.Cols, Rows: 1})
			}
			for chip := range 2 {
				clickPostedPicture(t, m, chip)
				if len(host.requests) != chip+1 {
					t.Fatalf("opening %d produced %d requests", chip, len(host.requests))
				}
				ready(host.requests[chip], strconv.Itoa(chip))
			}

			m.Update(tea.WindowSizeMsg{Width: 35, Height: 30})
			if len(host.requests) != 3 {
				t.Fatalf("resize produced %d refits, want one", len(host.requests)-2)
			}
			hidden := host.requests[2]
			clickPostedPicture(t, m, 0)
			m.Update(PreviewErrorMsg{Request: hidden.Request + 100, Code: "stale"})
			if m.previewOf(key, 0) != nil || len(host.requests) != 3 {
				t.Fatalf("hiding the picture left a placement or started the sibling refit: %v", host.requests)
			}

			if outcome == "ready" {
				ready(hidden, "hidden-late")
				if !slices.Contains(host.released, "hidden-late") {
					t.Fatal("late placement was not released")
				}
			} else {
				m.Update(PreviewErrorMsg{Request: hidden.Request, Code: "failed"})
			}
			if len(host.requests) != 4 {
				t.Fatalf("the hidden read's %s reply did not start exactly one sibling refit: %v", outcome, host.requests)
			}
			ready(host.requests[3], "sibling")
			if m.previewOf(key, 0) != nil {
				t.Fatal("the hidden occurrence reopened")
			}
			if p := m.previewOf(key, 1); p == nil || p.token != "sibling" || p.cols != m.previewWidth() {
				t.Fatalf("sibling refit = %+v, want a shown picture at %d columns", p, m.previewWidth())
			}
		})
	}
}

func TestPostedPictureLookupShowsInPlace(t *testing.T) {
	m, host, lookups := postedPictureModel(t)
	addPictureReference(m, "![]("+pictureLocator.String()+")")
	out := view(m)
	if !strings.Contains(out, "Posted image") || len(host.requests) != 0 || len(*lookups) != 0 {
		t.Fatalf("before click: %s; reads %v, lookups %v", out, host.requests, *lookups)
	}
	clickPostedPicture(t, m, 0)
	if len(*lookups) != 1 || (*lookups)[0].Lookup != picturePost || (*lookups)[0].Channel != pictureChannel || (*lookups)[0].Window || len(host.requests) != 0 {
		t.Fatalf("lookups %v, reads %v", *lookups, host.requests)
	}
	m.Update(ReferenceLookupMsg{ID: (*lookups)[0].ID, Channel: pictureChannel, Message: picturePublication()})
	if len(host.requests) != 1 || m.name != "#space" || m.win != nil {
		t.Fatalf("preview %v, view %q, window %v", host.requests, m.name, m.win)
	}
	req := host.requests[0]
	if req.Posted == nil || *req.Posted != pictureLocator || req.Channel != pictureChannel || req.MessageID != picturePost ||
		req.Artifact != picturePublication().Attachments[0].ArtifactRef || req.Auto {
		t.Fatalf("request %+v", req)
	}
	m.Update(PreviewReadyMsg{Request: req.Request, Generation: req.Generation, Token: "shown", ID: 9, Cols: 3, Rows: 2})
	if !strings.Contains(m.View().Content, "\U0010EEEE") {
		t.Fatal("placement never appeared in the referencing view")
	}
	m.Update(MembershipMsg{Channel: pictureChannel, State: "left"})
	if !slices.Contains(host.released, "shown") || !strings.Contains(view(m), "posted image unavailable") || len(m.previews) != 0 {
		t.Fatalf("source departure left placement; releases %v", host.released)
	}
}

func TestPostedPictureRefusesAnUnprovedPublication(t *testing.T) {
	t.Run("wrong message while valid fetch pending", func(t *testing.T) {
		m, host, lookups := postedPictureModel(t)
		m.Update(IncomingMsg{Message: picturePublication()})
		m.Update(IncomingMsg{Message: Message{ID: pictureWrong, Channel: pictureChannel, RoomID: pictureRoom, ChannelID: pictureThere, Nick: "peer", Text: "flow.png " + pictureFile}})
		wrong := pictureLocator
		wrong.Message = pictureWrong
		addPictureReference(m, "![right]("+pictureLocator.String()+")\n\n![wrong]("+wrong.String()+")")
		clickPostedPicture(t, m, 0)
		clickPostedPicture(t, m, 1)
		if len(host.requests) != 1 || len(*lookups) != 0 || !strings.Contains(view(m), "posted image unavailable") {
			t.Fatalf("forged publication borrowed a read: %v, %v", host.requests, *lookups)
		}
	})
	for _, tc := range []struct {
		name  string
		stale func(*Model)
		edit  func(*Message)
	}{
		{name: "miss", edit: func(m *Message) { *m = Message{} }},
		{name: "wrong channel", edit: func(m *Message) { m.Channel = "#other" }},
		{name: "wrong channel identity", edit: func(m *Message) { m.ChannelID = pictureHere }},
		{name: "left", stale: func(m *Model) { m.Update(MembershipMsg{Channel: pictureChannel, State: "kicked"}) }},
		{name: "replaced channel", stale: func(m *Model) {
			m.Update(CatalogMsg{RoomID: pictureRoom, Generation: 2, Default: "#space", Channels: []ChannelInfo{
				{Name: "#space", ID: pictureHere}, {Name: pictureChannel, ID: "11000000000000000000000000000004"},
			}})
		}},
		{name: "replaced stream", stale: func(m *Model) { m.Update(RefreshLinkMsg{Link: 15}) }},
		{name: "replaced room", stale: func(m *Model) { m.Update(SessionMsg{RoomID: pictureHere}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, host, lookups := postedPictureModel(t)
			addPictureReference(m, "![image]("+pictureLocator.String()+")")
			clickPostedPicture(t, m, 0)
			lookup := (*lookups)[0]
			if tc.stale != nil {
				tc.stale(m)
			}
			msg := picturePublication()
			if tc.edit != nil {
				tc.edit(&msg)
			}
			m.Update(ReferenceLookupMsg{ID: lookup.ID, Channel: pictureChannel, Message: msg})
			if len(host.requests) != 0 || !strings.Contains(view(m), "posted image unavailable") {
				t.Fatalf("unproved source requested %v; view %s", host.requests, view(m))
			}
		})
	}
}

func TestPostedPictureOtherRoomAndUnjoinedAreInert(t *testing.T) {
	m, host, lookups := postedPictureModel(t)
	m.Update(MembershipMsg{Channel: pictureChannel, State: "left"})
	other := pictureLocator
	other.Room = pictureHere
	addPictureReference(m, "![left]("+pictureLocator.String()+")\n\n![other room]("+other.String()+")")
	if got := strings.Count(view(m), "posted image unavailable"); got != 2 ||
		len(targetCells(m, actPreview, pictureRef)) != 0 || len(*lookups) != 0 || len(host.requests) != 0 {
		t.Fatalf("inert captions %d; view %s", got, view(m))
	}
}

func TestPostedPictureOccurrencesAndLateReady(t *testing.T) {
	m, host, lookups := postedPictureModel(t)
	m.Update(IncomingMsg{Message: picturePublication()})
	addPictureReference(m, "![first]("+pictureLocator.String()+")\n\n![second]("+pictureLocator.String()+")")
	for i, token := range []string{"first", "second"} {
		clickPostedPicture(t, m, i)
		if len(host.requests) != i+1 || len(*lookups) != 0 {
			t.Fatalf("requested %v, looked up %v", host.requests, *lookups)
		}
		req := host.requests[i]
		m.Update(PreviewReadyMsg{Request: req.Request, Generation: req.Generation, Token: token, ID: uint32(i + 1), Cols: 3, Rows: 2})
	}
	x, y := screenCell(t, m, "✕")
	click(m, x, y)
	if !slices.Equal(host.released, []string{"first"}) || len(m.previews) != 1 || m.previews[0].token != "second" {
		t.Fatalf("the other reference moved or was hidden; releases %v", host.released)
	}
	clickPostedPicture(t, m, 0)
	req := host.requests[len(host.requests)-1]
	m.Update(MembershipMsg{Channel: pictureChannel, State: "left"})
	m.Update(PreviewReadyMsg{Request: req.Request, Generation: req.Generation, Token: "late", ID: 9, Cols: 3, Rows: 2})
	if !slices.Equal(host.released, []string{"first", "second", "late"}) || len(m.previews) != 0 {
		t.Fatalf("releases %v, remaining previews %v", host.released, m.previews)
	}
}

func TestTallPostedPictureKeepsItsChip(t *testing.T) {
	for _, tc := range []struct {
		name, move string
		held       bool
	}{
		{name: "held publication", held: true},
		{name: "history lookup"},
		{name: "scroll during lookup", move: "scroll"},
		{name: "newer message during lookup", move: "newer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, h, lookups := postedPictureModel(t)
			prepareTallMarkdownPicture(m)
			if tc.held {
				m.Update(IncomingMsg{Message: picturePublication()})
			}
			addPictureReference(m, tallMarkdownPictureText(pictureLocator.String()))
			x, y := screenCell(t, m, "[Show]")
			click(m, x, y)
			view(m) // let any lookup notice render before it resolves
			anchor := moveDuringTallPicture(t, m, tc.move)
			if tc.held {
				if len(*lookups) != 0 {
					t.Fatalf("asked for already held publication: %+v", *lookups)
				}
			} else {
				if len(*lookups) != 1 || len(h.requests) != 0 {
					t.Fatalf("expected one lookup before the read: %+v, %+v", *lookups, h.requests)
				}
				m.Update(ReferenceLookupMsg{ID: (*lookups)[0].ID, Channel: pictureChannel, Message: picturePublication()})
			}
			if len(h.requests) != 1 || h.requests[0].Artifact.ID != pictureFile {
				t.Fatalf("verified publication read: %+v", h.requests)
			}
			assertTallMarkdownPicture(t, m, h.requests[0], tc.move, anchor)
		})
	}
}
