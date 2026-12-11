package main

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatdownload"
	"github.com/leogr/yoloctl/internal/chatui"
)

type standaloneChatDownloads struct {
	tea.Model
	ctx           context.Context
	policy        string
	read          chatdownload.Read
	prompt        *chatdownload.Request
	width, height int
	visible       bool
}

type standaloneDownloadRequest struct {
	request chatdownload.Request
	err     error
}

func configureStandaloneDownloads(s *chatSession, opts *chatui.Options) {
	opts.StandaloneSave = true
	opts.SaveArtifact = func(req chatui.SaveRequest) tea.Cmd {
		s.mu.Lock()
		header := s.header
		s.mu.Unlock()
		return func() tea.Msg {
			frame, err := chatSaveFrame(header, req)
			if err != nil {
				return standaloneDownloadRequest{err: err}
			}
			request, err := chatdownload.NewRequest(s.target.Space, frame)
			return standaloneDownloadRequest{request: request, err: err}
		}
	}
}

func (m *standaloneChatDownloads) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case standaloneDownloadRequest:
		if msg.err != nil {
			return m, func() tea.Msg { return chatui.DownloadResultMsg{Err: msg.err} }
		}
		if m.policy == "on" {
			return m, m.save(msg.request)
		}
		if m.policy == "ask" && m.prompt == nil {
			m.prompt, m.visible = &msg.request, false
		}
		return m, nil
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.visible = false
	case tea.KeyPressMsg:
		if m.prompt != nil {
			return m, m.answer(msg.Key())
		}
	case tea.MouseMsg, tea.PasteMsg:
		if m.prompt != nil {
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.Model, cmd = m.Model.Update(msg)
	return m, cmd
}

func (m *standaloneChatDownloads) answer(k tea.Key) tea.Cmd {
	if k.IsRepeat {
		return nil
	}
	if k.Code == 'c' && k.Mod & ^(tea.ModCapsLock|tea.ModNumLock) == tea.ModCtrl {
		m.prompt = nil
		return tea.Quit
	}
	if k.Mod & ^(tea.ModCapsLock|tea.ModNumLock) != 0 {
		return nil
	}
	switch k.Code {
	case 'y', 'Y':
		if m.visible {
			req := *m.prompt
			m.prompt = nil
			return m.save(req)
		}
	case 'n', 'N', tea.KeyEscape, tea.KeyEnter:
		m.prompt = nil
	}
	return nil
}

func (m *standaloneChatDownloads) save(req chatdownload.Request) tea.Cmd {
	return func() tea.Msg {
		text, err := req.Save(m.ctx, m.read)
		return chatui.DownloadResultMsg{Text: text, Err: err}
	}
}

func (m *standaloneChatDownloads) View() tea.View {
	v := m.Model.View()
	if m.prompt == nil || m.width < 1 || m.height < 1 {
		return v
	}
	prompt := strings.Split(ansi.Hardwrap(m.prompt.Prompt(), m.width, true), "\n")
	m.visible = len(prompt) <= m.height
	if !m.visible {
		prompt = []string{ansi.Truncate("Make the window larger to decide. Esc cancels.", m.width, "…")}
	}
	lines := strings.Split(v.Content, "\n")
	for len(lines) < m.height {
		lines = append(lines, "")
	}
	v.Content = strings.Join(append(lines[:m.height-len(prompt)], prompt...), "\n")
	v.Cursor = nil
	return v
}
