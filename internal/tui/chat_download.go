package tui

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatdownload"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/term"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

// WriteChatArtifact is the host's read from the exact publication in the
// request. Only native chat panes receive a channel that can ask for Save.
var WriteChatArtifact chatdownload.Read

type downloadPrompt struct {
	request chatdownload.Request
	visible bool
}

type downloadJob struct {
	cancel  context.CancelFunc
	surface *term.Session
}

type downloadFinished struct {
	job  *downloadJob
	text string
	err  error
}

func (m *model) downloadsEnabled() bool {
	return !m.spaceBound && WriteChatArtifact != nil && m.cfg.DownloadPolicy() != "off"
}

func (m *model) approveDownload(msg imageMsg) tea.Cmd {
	if msg.follow || !m.downloadsEnabled() || !m.paneShown(msg.session) {
		return nil
	}
	request, err := chatdownload.NewRequest(msg.space, msg.frame)
	if err != nil {
		m.postNotice(prettylog.KindError, err.Error())
		return nil
	}
	if m.cfg.DownloadPolicy() == "on" {
		return m.startDownload(msg.session, request)
	}
	if m.browserDialog != nil {
		m.postNotice(prettylog.KindWarn, "Close the open prompt, then choose Save again.")
		return nil
	}
	m.cancelConfirm()
	m.closeSpacePicker()
	m.closePicker()
	m.disarmPrefix()
	m.browserDialog = &browserDialog{surface: msg.session, returnPalette: m.focusPalette,
		download: &downloadPrompt{request: request}}
	m.focusPalette = true
	return nil
}

func (m *model) closeDownloadPrompt() {
	dialog := m.browserDialog
	m.focusPalette = dialog.returnPalette
	m.browserDialog = nil
	m.showBrowserDialog()
}

func (m *model) downloadKey(k tea.Key) tea.Cmd {
	if k.IsRepeat || k.Mod & ^(tea.ModCapsLock|tea.ModNumLock) != 0 {
		return nil
	}
	d := m.browserDialog
	switch k.Code {
	case 'y', 'Y':
		if !d.download.visible {
			return nil
		}
		m.closeDownloadPrompt()
		_, pane := m.tabs.Owner(func(p *panes.Pane) bool { return p.Session == d.surface && !p.Exited })
		if pane != nil && m.downloadsEnabled() && m.paneShown(d.surface) {
			return m.startDownload(d.surface, d.download.request)
		}
	case 'n', 'N', tea.KeyEscape, tea.KeyEnter:
		m.closeDownloadPrompt()
	}
	return nil
}

func (m *model) downloadPopup(rows int) []string {
	d := m.browserDialog.download
	p := popup{}
	inner, _, capacity := p.layout(m.width, rows)
	text := d.request.Prompt()
	d.visible = inner > 0 && len(strings.Split(ansi.Hardwrap(text, max(inner, 1), true), "\n")) <= capacity
	if !d.visible {
		text = "Make the window larger to decide. Esc cancels."
	}
	p.Lines = []string{text}
	return m.renderPopup(p, m.width, rows)
}

func (m *model) startDownload(surface *term.Session, req chatdownload.Request) tea.Cmd {
	parent := m.images.downloadContext
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	job := &downloadJob{surface: surface, cancel: cancel}
	if m.images.downloads == nil {
		m.images.downloads = make(map[*downloadJob]struct{})
	}
	m.images.downloads[job] = struct{}{}
	read := WriteChatArtifact
	return func() tea.Msg {
		defer cancel()
		text, err := req.Save(ctx, read)
		return downloadFinished{job: job, text: text, err: err}
	}
}

func (m *model) finishDownload(msg downloadFinished) {
	if _, ok := m.images.downloads[msg.job]; !ok {
		return
	}
	delete(m.images.downloads, msg.job)
	if msg.err != nil {
		m.postNotice(prettylog.KindError, msg.err.Error())
	} else {
		m.postNotice(prettylog.KindInfo, msg.text)
	}
}

func (m *model) cancelDownloads(surface *term.Session) {
	if d := m.browserDialog; d != nil && d.download != nil && d.surface == surface {
		m.closeDownloadPrompt()
	}
	for job := range m.images.downloads {
		if job.surface == surface {
			job.cancel()
			delete(m.images.downloads, job)
		}
	}
}
