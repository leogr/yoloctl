package chatui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/filelink"
)

func TestChatLocalPictureShowAfterOwnReceipt(t *testing.T) {
	for _, tc := range []struct {
		name       string
		state      Delivery
		admitFirst bool
		echo       bool
	}{
		{name: "admission-before-receipt", state: Pending, admitFirst: true},
		{name: "admission-before-receipt-and-echo", state: Pending, admitFirst: true, echo: true},
		{name: "receipt-before-admission", state: Pending},
		{name: "uncertain-then-confirmed", state: Uncertain, admitFirst: true},
		{name: "rejected", state: Rejected, admitFirst: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, host := previewModel(t)
			t.Cleanup(m.CloseLinks)
			m.opts.Navigation = &filelink.Navigator{Context: filelink.Context{
				Mode: "vm", Space: "trial", Base: "/p", Root: "/p",
			}}
			m.opts.Send = func(Outgoing) tea.Cmd { return nil }
			m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 120, MaxRows: 20})
			m.Update(tea.WindowSizeMsg{Width: 144, Height: 40})
			const text = "Diagram: ![Flow chart](img/flow.png)"
			if err := m.SetDraft(text); err != nil {
				t.Fatal(err)
			}
			press(m, tea.KeyEnter, 0)
			pending := m.messages[len(m.messages)-1]
			if pending.Text != text || pending.ClientID == "" || pending.ID != "" || pending.Delivery != Pending {
				t.Fatalf("expected an optimistic message, got %+v", pending)
			}
			key := messageKey(pending)
			admit := func() {
				m.Update(linkAdmissionMsg{key: linkCacheKey{m.name, key, text}, view: m.channelView, epoch: m.linkEpoch,
					destinations: []string{"img/flow.png"}, admissions: filelink.Admissions{
						"img/flow.png": {Mode: "vm", Space: "trial", Root: "/p", Path: "/p/img/flow.png"},
					}})
			}
			if tc.admitFirst {
				admit()
				m.Update(DeliveryMsg{ID: pending.ClientID, Channel: m.name, State: tc.state})
				m.View()
				var caption strings.Builder
				for _, row := range m.lastTranscript {
					if row.key != key {
						continue
					}
					for _, run := range row.runs {
						caption.WriteString(run.Text)
					}
				}
				if !strings.Contains(caption.String(), "▣ Flow chart") || strings.Contains(caption.String(), "[Show]") {
					t.Errorf("row without a server ID should show the caption alone: %q", caption.String())
				}
				m.selected = len(m.messages) - 1
				for _, a := range m.messageActions() {
					if a.id == "image" {
						t.Errorf("row without a server ID offered %q in message actions", a.label)
					}
				}
			}
			if tc.state == Rejected {
				return
			}
			const publishedID = "4f0e1b2a-3c4d-4e5f-8a9b-0c1d2e3f4a5b"
			m.Update(DeliveryMsg{ID: pending.ClientID, Channel: m.name, MessageID: publishedID, State: Confirmed})
			if tc.echo {
				pending.ID, pending.Delivery, pending.Account = publishedID, Confirmed, m.opts.Account
				m.Update(IncomingMsg{Message: pending})
			}
			if !tc.admitFirst {
				admit()
			}
			if m.Draft() != "" {
				t.Fatal("confirmed send left the draft in the editor")
			}
			m.View()
			for y, row := range m.lastTranscript {
				if row.key != key {
					continue
				}
				x := m.layout.transcriptX
				for _, run := range row.runs {
					if at := strings.Index(run.Text, "[Show]"); at >= 0 {
						x += m.widthMethod.StringWidth(run.Text[:at]) + 1
						clickCell(m, [2]int{x, y - m.scroll + m.layout.bodyTop})
						if len(host.requests) != 1 || host.requests[0].Path != "/p/img/flow.png" {
							t.Fatalf("painted Show had action %+v for confirmed message %s and requested %+v", run.Act, publishedID, host.requests)
						}
						return
					}
					x += m.widthMethod.StringWidth(run.Text)
				}
			}
			t.Fatal("no painted Show in the confirmed message")
		})
	}
}
