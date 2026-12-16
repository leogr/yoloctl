package chatui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// Create box from template: pick a template, name the box and its existing
// account, read the host's preview, then declare it (no container), enroll
// it and add it to the channel. Starting it stays its own step in Box
// details.

// templateForm is the page's input.
type templateForm struct {
	templates []string
	problem   string
	name      *editor
	account   *editor
	pick      int    // the selected template (-1 none)
	channel   string // the channel the form is for
	id        int    // this form's token (manageForms)
	asked     *TemplateRequest
	preview   *TemplatePreview
}

// manageForms numbers template forms across the dialog's life.
var manageForms int

func (m *Model) templatesAvailable() bool {
	return m.opts.Manage.Templates != nil && m.opts.Manage.Preview != nil
}

func (m *Model) openTemplateForm() tea.Cmd {
	ms := m.overlay.manage
	manageForms++
	ms.form = &templateForm{name: &editor{limit: 64}, account: &editor{limit: 64}, pick: -1, channel: ms.channel, id: manageForms}
	ms.push(manageTemplate)
	m.overlay.index = 0
	return m.opts.Manage.Templates()
}

func (m *Model) manageTemplates(msg TemplatesMsg) {
	if f := m.templateForm(); f != nil {
		f.templates, f.problem = msg.Templates, ""
		if msg.Err != nil {
			f.problem = "Templates could not be read: " + msg.Err.Error()
		}
	}
}

func (m *Model) templateForm() *templateForm {
	if o := m.overlay; o != nil && o.kind == overlayManage && o.manage.form != nil {
		return o.manage.form
	}
	return nil
}

// templateKey types into the selected field (rows 0 and 1).
func (m *Model) templateKey(k tea.KeyPressMsg, key string) bool {
	f := m.templateForm()
	o := m.overlay
	if f == nil || o.manage.focus >= 0 || o.index > 1 {
		return false
	}
	e := f.name
	if o.index == 1 {
		e = f.account
	}
	switch {
	case k.Text != "" && k.Mod&(tea.ModCtrl|tea.ModAlt) == 0 && key != "space":
		_ = e.insert(k.Text)
	case key == "backspace":
		_ = e.replace(e.previous(), e.cursor, "")
	default:
		return false
	}
	f.preview, f.asked = nil, nil
	return true
}

// templatePreviewAsk asks the host for the preview of what the form says.
func (m *Model) templatePreviewAsk() tea.Cmd {
	f := m.templateForm()
	ms := m.overlay.manage
	switch {
	case f.name.text == "" || f.account.text == "" || f.pick < 0 || f.pick >= len(f.templates):
		f.problem = "Name the box, its existing account and a template first."
		return nil
	case ms.snap.box(f.name.text) != nil:
		f.problem = "A box named " + f.name.text + " already exists; use Add box for it."
		return nil
	}
	req := TemplateRequest{Box: f.name.text, Template: f.templates[f.pick], Account: f.account.text, Channel: f.channel, Form: f.id}
	f.asked, f.preview, f.problem = &req, nil, "Previewing…"
	return m.opts.Manage.Preview(req)
}

func (m *Model) managePreview(msg TemplatePreviewMsg) {
	f := m.templateForm()
	if f == nil || f.asked == nil || *f.asked != msg.Request || m.overlay.manage.page != manageTemplate || m.overlay.manage.channel != f.channel {
		return // its form was left, or its inputs changed since
	}
	if msg.Err != nil || msg.Preview == nil {
		f.problem = "No preview"
		if msg.Err != nil {
			f.problem += ": " + msg.Err.Error()
		}
		return
	}
	if m.overlay.manage.snap.LiveAccess && !msg.Preview.ChatEligible {
		f.problem = "Choose a template that declares yolo.chat.skill."
		f.preview = nil
		return
	}
	f.preview, f.problem = msg.Preview, ""
	m.confirmCreateBox(msg.Request, msg.Preview)
}

func (m *Model) confirmCreateBox(req TemplateRequest, p *TemplatePreview) {
	ms := m.overlay.manage
	s := ms.snap
	c := s.channel(ms.channel)
	if c == nil {
		return
	}
	var lines []string
	for _, l := range p.Lines {
		line := l.Label + ": " + l.Value
		if l.Origin != "" {
			line += "  (" + l.Origin + ")"
		}
		lines = append(lines, line)
	}
	if s.LiveAccess {
		lines = append(lines, "Enroll "+req.Box+", then invite it to "+c.Name+". This grants access to retained history. All room accounts can read open channels.")
	} else {
		lines = append(lines, "Channel access: "+req.Box+" is enrolled in the room, which gives it #space, then added to "+c.Name+".")
	}
	lines = append(lines, "Only its declaration is created; it gets a container when you start it from its Box details.")
	created, name, channel := false, req.Box, c.Name
	bound := manageBinding{room: s.Room, channel: c.ID}
	serverChannel := c.AIRCID
	live := s.LiveAccess
	ms.run = &manageRun{title: "Create " + name + " from " + req.Template + "?", action: "Create " + name, lines: lines,
		next: func(s *ManageSnapshot) (ManageStep, bool) {
			b := s.box(name)
			switch {
			case !created && b != nil, created && b == nil:
				return ManageStep{}, false
			case !created:
				created = true
				return s.bindAccess(ManageStep{Kind: ManageCreateBox, Box: name, Template: req.Template, Account: req.Account, Preview: p.Digest, Room: s.Room, Generation: s.Generation}), true
			case bound.box == "":
				if live {
					bound.box = ms.run.createdBoxID
					if bound.box == "" || bound.box != b.ID {
						return ManageStep{}, false
					}
				} else {
					bound.box = b.ID
				}
			}
			if bound.moved(s, name, channel) != "" {
				return ManageStep{}, false
			}
			if live {
				current := s.channel(channel)
				if b.Member != "" || current == nil || current.AIRCID != serverChannel {
					return ManageStep{}, false
				}
			}
			return s.nextAddStep(name, channel)
		},
		finish: func(s *ManageSnapshot) string {
			switch {
			case !created:
				return "A box named " + name + " appeared meanwhile; nothing was run."
			case s.box(name) == nil:
				return name + " was not found after it was created; nothing more was run."
			}
			if why := bound.moved(s, name, channel); why != "" {
				return why + " Nothing more was run."
			}
			if live {
				return "Start it from its Box details when you want it running."
			}
			return addWords(s, name, channel) + " Start it from its Box details when you want it running."
		}}
	ms.push(manageConfirm)
	ms.focus = 0
}

// templateRows draws the form.
func (m *Model) templateRows(field func(label, value string), option func(string), say func(string, spaceview.Style)) {
	f := m.overlay.manage.form
	t := m.theme
	value := func(e *editor) string {
		return spaceview.StyleText(" "+e.text+" ", spaceview.Style{FG: t.Bright, BG: t.Raised, Bold: true})
	}
	field("Box name", value(f.name))
	field("Account", value(f.account))
	if len(f.templates) == 0 && f.problem == "" {
		say("Reading templates…", spaceview.Style{FG: t.Dim})
	}
	for i, name := range f.templates {
		mark := "( ) "
		if i == f.pick {
			mark = "(•) "
		}
		option(mark + name)
	}
	if f.problem != "" {
		say(f.problem, spaceview.Style{FG: t.Capability})
	}
}
